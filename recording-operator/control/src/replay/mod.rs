//! Reads the reference cases (`testdata/README.md`): what the facts were, what somebody pressed,
//! and what the pages did. Each line is done again here, and has to give the same picture, the
//! same keys, and the same effects.

mod every_key;
mod functions;

use std::borrow::Cow;
use std::collections::{BTreeMap, BTreeSet};
use std::io::Read;
use std::num::NonZero;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread::available_parallelism;

use flate2::read::GzDecoder;
use recording::{Song, SongSpec};
use serde::de::DeserializeOwned;
use serde::{Deserialize, Deserializer};
use serde_json::{Map, Value, json};

use crate::effects::{Effect, SongAnswer, SongChange, WriteSong};
use crate::encoding::as_sent;
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::pages::Pages;
use crate::time::{Span, Time};

type Object = Map<String, Value>;

/// Reads a level, which can be infinite.
pub(crate) fn decibels<'de, D: Deserializer<'de>>(reader: D) -> Result<f64, D::Error> {
    #[derive(Deserialize)]
    #[serde(untagged)]
    enum Level {
        Number(f64),
        Infinite(String),
    }
    Ok(match Level::deserialize(reader)? {
        Level::Number(level) => level,
        Level::Infinite(sign) if sign == "+Inf" => f64::INFINITY,
        Level::Infinite(_) => f64::NEG_INFINITY,
    })
}

/// Reads the names that are true.
pub(crate) fn names<'de, D: Deserializer<'de>>(reader: D) -> Result<BTreeSet<String>, D::Error> {
    let all = BTreeMap::<String, bool>::deserialize(reader)?;
    Ok(all
        .into_iter()
        .filter(|(_, held)| *held)
        .map(|(name, _)| name)
        .collect())
}

/// Takes every field without a value away, because the types have their own word for nothing.
fn without_nulls(value: &mut Value) {
    match value {
        Value::Object(fields) => {
            fields.retain(|_, value| !value.is_null());
            fields.values_mut().for_each(without_nulls);
        }
        Value::Array(values) => {
            for value in values {
                if value.is_null() {
                    *value = json!([]);
                }
                without_nulls(value);
            }
        }
        _ => {}
    }
}

fn read<T: DeserializeOwned>(mut value: Value) -> T {
    without_nulls(&mut value);
    serde_json::from_value(value.clone()).unwrap_or_else(|error| panic!("{error}: {value}"))
}

/// Whether a part of the view isn't there. The lists of the keys can be empty or missing, and
/// that means the same.
fn is_nothing(name: &str, value: &Value) -> bool {
    value.is_null()
        || matches!(name, "keys" | "digits" | "actions")
            && value.as_array().is_some_and(Vec::is_empty)
}

fn nanoseconds(time: Time) -> Value {
    if time.is_never() {
        Value::Null
    } else {
        json!((time - Time::from_nanoseconds(0)).as_nanoseconds())
    }
}

fn span(span: Option<Span>) -> Value {
    span.map_or(Value::Null, |span| json!(span.as_nanoseconds()))
}

/// Is somebody who changes a Song with kubectl.
fn meddle(spec: &mut SongSpec) {
    spec.title = "Somebody else's".into();
    if spec.layers.len() > 1 {
        spec.layers.remove(0);
    }
    if !spec.sections.is_empty() {
        spec.sections.remove(0);
    }
    if let Some(last) = spec.takes.last_mut() {
        last.thrown_away = true;
    }
}

#[derive(Clone)]
struct Replay {
    pages: Pages,
    facts: Facts,
    /// The facts as the file has them, and what the pages have to show.
    known: Object,
    view: Object,
}

impl Replay {
    fn new() -> Self {
        Self {
            pages: Pages::default(),
            facts: Facts::default(),
            known: Object::new(),
            view: Object::new(),
        }
    }

    fn learn(&mut self, changes: Object) {
        for (name, value) in changes {
            macro_rules! fields {
                ($($field:ident: $key:literal),* $(,)?) => {
                    match &*name {
                        $($key => {
                            let mut one = Object::new();
                            one.insert(name.clone(), value.clone());
                            self.facts.$field = read::<Facts>(Value::Object(one)).$field;
                        })*
                        _ => panic!("no fact has the name {name}"),
                    }
                };
            }
            fields!(
                now: "now", began: "began", recorder: "recorder", inputs: "inputs", songs: "songs", no_songs: "noSongs",
                sessions: "sessions", sounds: "sounds", no_sounds: "noSounds", sound_delay: "soundDelay",
                chord_tracks: "chordTracks", hearing: "hearing", room: "room", sample_rate: "sampleRate", mounted: "mounted",
                levels: "levels", levels_at: "levelsAt", pitches: "pitches", player: "player", player_at: "playerAt",
                no_player: "noPlayer", unwritten: "unwritten", parts: "parts", song: "song", splits: "splits",
                layers_at: "layersAt", clock: "clock", played: "played", chords: "chords", keyboard_lost: "keyboardLost",
                keyboard: "keyboard", pads_lost: "padsLost", dark: "dark", pressing: "pressing",
            );
            self.known.insert(name, value);
        }
    }

    fn call(&mut self, name: &str, args: Value) -> Vec<Effect> {
        let (pages, f) = (&mut self.pages, &self.facts);
        let words =
            |args: &Value, index: usize| args[index].as_str().unwrap_or_default().to_owned();
        match name {
            "press" => return pages.press(f, &read::<KeyPress>(args)),
            "tick" => return pages.tick(f),
            "answer" => {
                let song = Some(args["Song"].clone())
                    .filter(|song| !song.is_null())
                    .map(|song| Box::new(read::<Song>(song)));
                let answer = SongAnswer {
                    id: args["ID"].as_i64().unwrap_or_default(),
                    song,
                    gone: args["Gone"] == json!(true),
                    complaint: args["Complaint"].as_str().unwrap_or_default().to_owned(),
                };
                return pages.answer(f, &answer);
            }
            "refused" => return pages.refused(f, &words(&args, 0), &words(&args, 1)),
            "stopFailed" => pages.stop_failed(args.as_str().unwrap_or_default()),
            "recordingFailed" => pages.recording_failed(f, args.as_str().unwrap_or_default()),
            "stoppingFailed" => pages.stopping_failed(f, &words(&args, 0), &words(&args, 1)),
            "complain" => pages.complain(f, args.as_str().unwrap_or_default()),
            "clockUnwritten" => {
                let fields = args[1].as_object().cloned().unwrap_or_default();
                pages.clock_unwritten(f, &words(&args, 0), &fields);
            }
            "clockWritten" => pages.clock_written(),
            "openSong" => pages.open_song(f, Arc::new(read(args))),
            "draw" => {}
            _ => panic!("no case can call {name}"),
        }
        Vec::new()
    }

    /// Everything that can be seen of the pages now.
    fn seen(&mut self) -> Object {
        let (pages, f) = (&mut self.pages, &self.facts);
        let mut view = Object::new();
        let (page, message) = pages.draw(f);
        if let Some(page) = page {
            let Ok(Value::Object(fields)) = serde_json::to_value(page) else {
                panic!("a page is an object")
            };
            view.extend(
                fields
                    .into_iter()
                    .map(|(name, value)| (format!("page.{name}"), value)),
            );
        }
        view.extend(
            [
                ("message", json!(message)),
                ("keys", json!(pages.keys(f))),
                ("digits", json!(pages.digits(f))),
                ("actions", json!(pages.action_names(f))),
                ("id", json!(pages.id())),
                ("due", span(pages.due(f))),
                ("clockDue", span(pages.clock.due(f.now))),
                ("savingDue", span(pages.saving.due(f.now))),
                ("nextBeat", span(f.clock.heard().next_beat(f.now))),
                ("busy", json!(pages.is_busy())),
                ("unwanted", json!(pages.unwanted)),
                ("silence", json!(pages.silence(f))),
                ("goes", json!(pages.clock_goes(f))),
                ("waves", json!(pages.layers_of_waves())),
            ]
            .map(|(name, value)| (name.to_owned(), value)),
        );
        view.retain(|name, value| !is_nothing(name, value));
        view
    }

    fn written(&self, write: &WriteSong, asked: &Value) -> Value {
        let mut out = json!({"do": "writeSong", "ID": write.id, "Until": write.until.map_or(Value::Null, nanoseconds)});
        let fields = out.as_object_mut().unwrap();
        match &write.change {
            SongChange::Create(song) => {
                fields.insert("Create".into(), serde_json::to_value(song).unwrap());
            }
            SongChange::Edit { name, uid, edits } => {
                fields.insert("Name".into(), json!(name));
                fields.insert("UID".into(), json!(uid));
                let base = match asked.get("base") {
                    Some(base) => {
                        fields.insert("base".into(), base.clone());
                        read(base.clone())
                    }
                    None => self
                        .facts
                        .songs
                        .iter()
                        .find(|song| song.metadata.uid == *uid)
                        .map(|song| song.spec.clone())
                        .unwrap_or_default(),
                };
                let mut meddled = base.clone();
                meddle(&mut meddled);
                for (name, mut spec) in [("applied", base), ("meddled", meddled)] {
                    edits.iter().for_each(|edit| edit.apply(&mut spec));
                    // An edit whose answer got lost goes out again.
                    let mut twice = spec.clone();
                    edits.iter().for_each(|edit| edit.apply(&mut twice));
                    assert_eq!(twice, spec, "the edits {edits:?} can't run twice");
                    fields.insert(name.into(), serde_json::to_value(spec).unwrap());
                }
            }
        }
        out
    }

    fn drawn(&self, effect: &Effect, asked: &Value) -> Value {
        match effect {
            Effect::PressRoom => json!({"do": "pressRoom"}),
            Effect::FlipPart { name } => json!({"do": "flipPart", "Name": name}),
            Effect::MuteInputs {
                mixer,
                inputs,
                muted,
            } => json!({"do": "muteInputs", "Mixer": mixer, "Inputs": inputs, "Muted": muted}),
            Effect::WriteClock { fields, quiet } => {
                let mut fields = fields.clone();
                // The program in Go knew no `listen`, so it never took one away.
                if let Some(Value::Object(chords)) = fields.get_mut("loop")
                    && chords.get("listen").is_some_and(Value::is_null)
                {
                    chords.remove("listen");
                }
                json!({"do": "writeClock", "Fields": fields, "Quiet": quiet.as_nanoseconds()})
            }
            Effect::WriteSequencer { name, uid, fields } => {
                json!({"do": "writeSequencer", "Name": name, "UID": uid, "Fields": fields})
            }
            Effect::StartRecording { name, song, until } => {
                json!({"do": "startRecording", "Name": name, "Song": song, "Until": nanoseconds(*until)})
            }
            Effect::StopRecording { name, uid } => {
                json!({"do": "stopRecording", "Name": name, "UID": uid})
            }
            Effect::UnloadPlayer => json!({"do": "unloadPlayer"}),
            Effect::WriteSong(write) => self.written(write, asked),
            Effect::Load(load) => json!({"do": "playerLoad", "body": load}),
            Effect::Mix(mix) => json!({"do": "playerMix", "body": mix}),
            Effect::Command(command) => json!({"do": "playerCommand", "body": command}),
        }
    }

    /// Does a line again. The answer says what isn't the same.
    fn follow(&mut self, mut line: Object) -> Result<(), String> {
        if let Some(Value::Object(facts)) = line.remove("facts") {
            self.learn(facts);
        }
        let name = line["call"].as_str().unwrap().to_owned();
        let args = line.remove("args").unwrap_or_default();
        let effects = self.call(&name, args.clone());
        let asked = match line.remove("effects") {
            Some(Value::Array(asked)) => asked,
            _ => Vec::new(),
        };
        let done: Vec<_> = effects
            .iter()
            .enumerate()
            .map(|(at, each)| self.drawn(each, asked.get(at).unwrap_or(&Value::Null)))
            .collect();
        let (asked, done) = (Value::Array(asked), as_sent(done));
        let mut wrong = String::new();
        if asked != done {
            wrong += &format!("\n  effects\n    want {asked}\n    have {done}");
        }
        if let Some(Value::Object(view)) = line.remove("view") {
            for (name, value) in view {
                if is_nothing(&name, &value) {
                    self.view.remove(&name)
                } else {
                    self.view.insert(name, value)
                };
            }
        }
        if matches!(&*name, "clockWritten" | "stopFailed") {
            // These have no facts, so nobody looked at the page after them.
            return if wrong.is_empty() {
                Ok(())
            } else {
                Err(format!("{name} {args}{wrong}"))
            };
        }
        let Value::Object(mut seen) = as_sent(self.seen()) else {
            unreachable!("the parts of the view have names");
        };
        // The pages of Go had no picture of the pads.
        seen.remove("page.pads");
        let names: BTreeSet<_> = seen.keys().chain(self.view.keys()).collect();
        for name in names {
            let (want, have) = (self.view.get(name), seen.get(name));
            if want.is_none() || want != have {
                let show = |value: Option<&Value>| value.map_or("nothing".into(), Value::to_string);
                wrong += &format!(
                    "\n  {name}\n    want {}\n    have {}",
                    show(want),
                    show(have)
                );
            }
        }
        if wrong.is_empty() {
            Ok(())
        } else {
            Err(format!("{name} {args}{wrong}"))
        }
    }
}

/// Follows the lines of a case, and returns how many there were.
fn replay(lines: &str) -> Result<usize, String> {
    played(lines).map(|(count, _)| count)
}

/// Follows the lines of a case, and returns also the pages as they are after it.
fn played(lines: &str) -> Result<(usize, Replay), String> {
    let mut replay = Replay::new();
    let mut count = 0;
    for (index, line) in lines.lines().enumerate() {
        let line: Object = serde_json::from_str(line).unwrap();
        if line.contains_key("changed") {
            // The test in Go reached into the state itself.
            break;
        }
        replay
            .follow(line)
            .map_err(|wrong| format!("line {}: {wrong}", index + 1))?;
        count += 1;
    }
    Ok((count, replay))
}

fn unpacked(bytes: &[u8]) -> String {
    let mut text = String::new();
    GzDecoder::new(bytes).read_to_string(&mut text).unwrap();
    text
}

/// Follows some cases on all processors, and returns the number of lines in the ones that agree
/// and what is wrong with the others. `text` gives the lines of a case.
fn replay_all<C: Sync>(
    cases: &[C],
    text: impl Fn(&C) -> (String, Cow<'_, str>) + Sync,
) -> (usize, Vec<String>) {
    let (next, lines) = (AtomicUsize::new(0), AtomicUsize::new(0));
    let work = || {
        let mut wrong = Vec::new();
        while let Some(case) = cases.get(next.fetch_add(1, Ordering::Relaxed)) {
            let (name, text) = text(case);
            match replay(&text) {
                Ok(count) => {
                    lines.fetch_add(count, Ordering::Relaxed);
                }
                Err(why) => wrong.push(format!("{name}: {why}")),
            }
        }
        wrong
    };
    let threads = available_parallelism().map_or(1, NonZero::get);
    let mut wrong: Vec<String> = std::thread::scope(|scope| {
        let all: Vec<_> = (0..threads).map(|_| scope.spawn(work)).collect();
        all.into_iter()
            .flat_map(|thread| thread.join().unwrap())
            .collect()
    });
    wrong.sort();
    (lines.into_inner(), wrong)
}

/// Returns the cases of the repository as one text.
fn kept() -> String {
    let files = [
        &include_bytes!("../../testdata/pages-1.jsonl.gz")[..],
        include_bytes!("../../testdata/pages-2.jsonl.gz"),
    ];
    files.map(unpacked).concat()
}

/// Returns the packed cases, each with its name. A case begins with a line that has it.
fn packed(text: &str) -> Vec<(&str, &str)> {
    text.split("{\"case\":\"")
        .skip(1)
        .filter_map(|case| case.split_once("\"}\n"))
        .collect()
}

#[test]
fn the_pages_do_what_they_did() {
    let text = kept();
    let cases = packed(&text);
    let (lines, wrong) = replay_all(&cases, |(name, lines)| {
        ((*name).to_owned(), Cow::Borrowed(*lines))
    });
    assert!(
        wrong.is_empty(),
        "{} of {} cases aren't the same. The first one is {}",
        wrong.len(),
        cases.len(),
        wrong[0]
    );
    assert!(lines > 10_000, "only {lines} lines were there");
}

/// Goes through the files of a folder outside of the repository. `CASES` has its name, `CASE` a
/// part of the names of the files, and `REPORT` the file for everything that isn't the same.
#[test]
#[ignore = "the folder isn't in the repository"]
fn every_case_of_a_folder() {
    let folder = std::env::var("CASES").expect("CASES has the folder");
    let part = std::env::var("CASE").unwrap_or_default();
    let mut files: Vec<PathBuf> = Path::new(&folder)
        .read_dir()
        .unwrap()
        .map(|entry| entry.unwrap().path())
        .collect();
    files.retain(|file| file.to_string_lossy().contains(&part));
    files.sort();
    let (lines, wrong) = replay_all(&files, |file| {
        (
            file.file_name().unwrap().to_string_lossy().into_owned(),
            Cow::Owned(std::fs::read_to_string(file).unwrap()),
        )
    });
    println!(
        "{} files, {lines} lines in the ones that agree, {} files differ",
        files.len(),
        wrong.len()
    );
    if let Ok(report) = std::env::var("REPORT") {
        std::fs::write(report, wrong.join("\n")).unwrap();
    }
    assert!(wrong.is_empty(), "{}", wrong[0]);
}
