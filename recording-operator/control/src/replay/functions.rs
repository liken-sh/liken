//! The cases of the functions that the pages don't call: what the mixers and the Studio make of
//! the inputs, which sessions somebody can open, and what the lines of the conductor say.

use std::path::Path;
use std::sync::Arc;

use recording::{
    Clock, Mixer, PlayAlong, Plays, Recorder, Recording, Sequencer, SequencerSpec, Song, Studio,
    Track,
};
use serde::de::DeserializeOwned;
use serde_json::{Value, json};

use super::{Object, read, unpacked};
use crate::chords::{Beside, PlayedKey, SongChords, TunersPlace, chord_in, chords_of_keys};
use crate::clock::drums::{LastBeat, RoomSound, for_nobody, synthesizer_sounds};
use crate::clock::{
    ClockHearing, ClockLine, Performer, SpecRequest, SpecWrites, followers_of, in_order,
};
use crate::effects::Fields;
use crate::inputs::{InputRow, Playback, SongSwitch, input_rows, mark_split, playback_at};
use crate::session::name_of;
use crate::songs::open_sessions;
use crate::time::{Span, Time};

#[derive(Default)]
struct Held {
    switch: SongSwitch,
    place: TunersPlace,
    clock: ClockHearing,
    writes: SpecWrites,
    beat: LastBeat,
}

struct Case(Object);

impl Case {
    fn get<T: DeserializeOwned>(&self, name: &str) -> T {
        read(
            self.0
                .get(name)
                .unwrap_or_else(|| panic!("the case has no {name}"))
                .clone(),
        )
    }

    fn maybe<T: DeserializeOwned>(&self, name: &str) -> Option<T> {
        let value = self.0.get(name).filter(|value| !value.is_null())?;
        Some(read(value.clone()))
    }

    fn list<T: DeserializeOwned>(&self, name: &str) -> Vec<T> {
        self.maybe(name).unwrap_or_default()
    }

    /// Returns the fields of a write, in which `null` takes one away.
    fn fields(&self, name: &str) -> Option<Fields> {
        self.0.get(name)?.as_object().cloned()
    }

    fn time(&self, name: &str) -> Time {
        self.maybe(name).unwrap_or(Time::NEVER)
    }

    fn does_begin(&self) -> bool {
        self.0.get("new") == Some(&json!(true))
    }
}

fn agree<T: PartialEq + std::fmt::Debug>(what: &str, want: &T, have: &T) -> Result<(), String> {
    if want == have {
        Ok(())
    } else {
        Err(format!("{what}\n  want {want:?}\n  have {have:?}"))
    }
}

fn follow(held: &mut Held, case: &Case) -> Result<(), String> {
    if case.does_begin() {
        *held = Held::default();
    }
    let studio: Option<Studio> = case.maybe("studio");
    let mixers: Vec<Mixer> = case.list("mixers");
    let play: Option<PlayAlong> = case.maybe("play");
    match &*case.get::<String>("call") {
        "inputs" => {
            let mut rows = input_rows(&case.list::<Track>("tracks"), studio.as_ref(), &mixers);
            mark_split(&mut rows, studio.as_ref(), play.as_ref());
            agree("rows", &case.list::<InputRow>("rows"), &rows)?;
            agree(
                "playback",
                &case.get::<Playback>("playback"),
                &playback_at(studio.as_ref(), "computer", &mixers),
            )
        }
        "look" => {
            held.switch.look(play.as_ref(), studio.as_ref(), &mixers);
            agree("switch", &case.get::<SongSwitch>("switch"), &held.switch)
        }
        "openSessions" => {
            let sessions: Vec<Arc<Recording>> = case.list("sessions");
            let open = open_sessions(&sessions, &case.list::<Arc<Song>>("songs"));
            agree(
                "open",
                &case.list::<String>("open"),
                &open.iter().map(|each| each.metadata.name.clone()).collect(),
            )
        }
        "chordsOfKeys" => {
            let keys: Vec<PlayedKey> = case.list("keys");
            let named = chord_in(&keys, case.time("from"), case.time("to"));
            agree(
                "name",
                &(case.get::<String>("name"), case.get::<Span>("lasted")),
                &named,
            )?;
            let heard = chords_of_keys("synth", keys, case.time("now"));
            agree(
                "heard",
                &format!("{:?}", case.get::<SongChords>("heard")),
                &format!("{heard:?}"),
            )
        }
        "place" => {
            let beside = held.place.look(
                case.time("now"),
                &case.get("heard"),
                case.get("note"),
                case.get("several"),
            );
            let have = match beside {
                Beside::Chord(chord) => (chord.name, chord.over, false),
                Beside::Note => (String::new(), false, true),
                Beside::Nothing => (String::new(), false, false),
            };
            agree(
                "place",
                &(case.get("name"), case.get("over"), case.get("isNote")),
                &have,
            )
        }
        "clock" => {
            match case.maybe::<ClockLine>("line") {
                Some(line) => held.clock.hear(line, case.time("now")),
                None => held.clock.lose(case.time("now")),
            }
            agree("clock", &case.get("held"), &held.clock)
        }
        "clockAt" => {
            let (at, since) = (case.time("at"), case.time("since"));
            agree("at", &case.get("held"), &held.clock.clone().at(at))?;
            agree("beat", &case.get("beat"), &held.clock.beat(at))?;
            agree(
                "unwanted",
                &case.get("unwanted"),
                &held.clock.clone().unwanted(since, at),
            )
        }
        "writes" => written(&mut held.writes, case),
        "drums" => drums_of(&mut held.beat, case),
        "inOrder" => {
            let order = in_order(case.list("all"), &case.list::<String>("names"));
            agree(
                "order",
                &case.list::<String>("order"),
                &order.iter().map(|each| each.name().to_owned()).collect(),
            )
        }
        "sessionName" => agree(
            "name",
            &case.get("name"),
            &name_of(&case.get::<Recorder>("recorder"), case.time("now")),
        ),
        call => panic!("nothing has the name {call}"),
    }
}

const PATHS: [&str; 2] = [
    "/apis/recording.liken.sh/v1alpha1/namespaces/music/recorders/desk",
    "/apis/midi.liken.sh/v1alpha1/namespaces/music/sequencers/drums",
];

fn written(writes: &mut SpecWrites, case: &Case) -> Result<(), String> {
    let (path, uid): (String, String) = (case.get("path"), case.get("uid"));
    let now = case.time("now");
    match &*case.get::<String>("does") {
        "add" => {
            let section = if path == PATHS[0] { "clock" } else { "" };
            writes.add(
                &path,
                &uid,
                section,
                case.fields("fields").unwrap_or_default(),
                case.time("goes"),
            );
        }
        "send" => {
            let text = |sent: SpecRequest| {
                let fields = Value::Object(sent.fields);
                format!("{} {} {} {fields}", sent.path, sent.uid, sent.section)
            };
            let mut sent: Vec<_> = writes.take_due(now).into_iter().map(text).collect();
            // The Recorder comes first in the case.
            sent.sort_by_key(|text| !text.starts_with(PATHS[0]));
            agree("sent", &case.list::<String>("sent"), &sent)?;
        }
        "fail" => agree("lost", &case.fields("lost"), &writes.failed(&path))?,
        "written" => assert!(writes.written(&path, case.get("generation"), now)),
        "seen" => writes.seen(&path, &uid, case.get("generation"), now),
        what => panic!("nothing does {what}"),
    }
    agree("due", &case.maybe::<Span>("due"), &writes.due(now))?;
    agree(
        "held",
        &case.list("held"),
        &PATHS.map(|path| writes.has(path)).to_vec(),
    )?;
    let clock = Clock {
        name: "desk".into(),
        playback: "computer".into(),
        start_at: "2026-12-21T20:00:00Z".into(),
        ..Clock::default()
    };
    agree(
        "clock",
        &case.get("clock"),
        &writes.with_keys(PATHS[0], "uid-1", &clock),
    )?;
    let drums = SequencerSpec {
        clock: "desk".into(),
        plays: Plays {
            synthesizer: "sound-module".into(),
            channel: 10,
            ..Plays::default()
        },
        ..SequencerSpec::default()
    };
    agree(
        "sequencer",
        &case.get("sequencer"),
        &writes.with_keys(PATHS[1], "uid-1", &drums),
    )
}

fn drums_of(beat: &mut LastBeat, case: &Case) -> Result<(), String> {
    let studio: Option<Studio> = case.maybe("studio");
    let sequencers: Vec<Arc<Sequencer>> = case.list("sequencers");
    let untouched: Vec<String> = case.list("untouched");
    let certain = RoomSound {
        studio: studio.as_ref(),
        sequencers: &sequencers,
        clock: "desk",
        plays: beat.sounds(&case.get("heard"), case.time("now")),
        clocks: &[],
        is_untouched: &|name| untouched.iter().any(|each| each == name),
    }
    .by_sequencers();
    agree("certain", &case.list("certain"), &certain)?;
    let followers = followers_of("desk", "music", &sequencers);
    let nobody = for_nobody(studio.as_ref(), &followers, &certain);
    agree("nobody", &case.list("nobody"), &nobody)?;
    agree(
        "sounds",
        &case.list("sounds"),
        &synthesizer_sounds(studio.as_ref()),
    )
}

/// Does the cases of a text again. The answer has what isn't the same.
fn check(lines: &str) -> Result<(), String> {
    let mut held = Held::default();
    for (index, line) in lines.lines().enumerate() {
        let Ok(Value::Object(case)) = serde_json::from_str(line) else {
            panic!("line {} is no object", index + 1)
        };
        follow(&mut held, &Case(case))
            .map_err(|wrong| format!("line {}: {wrong}\n{line}", index + 1))?;
    }
    Ok(())
}

#[test]
fn the_functions_that_the_pages_do_not_call() {
    check(&unpacked(include_bytes!(
        "../../testdata/functions.jsonl.gz"
    )))
    .unwrap();
}

/// Goes through a file outside of the repository, whose name `FUNCTIONS` has.
#[test]
#[ignore = "the file isn't in the repository"]
fn every_case_of_a_file() {
    let file = std::env::var("FUNCTIONS").expect("FUNCTIONS has the file");
    check(&std::fs::read_to_string(Path::new(&file)).unwrap()).unwrap();
}
