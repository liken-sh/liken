//! The choice of the subtitle track of each file, by the rule in
//! `media_screen::tracks::choice`.
//!
//! The sidecar chooses each time mpv sends `file-loaded`. mpv sends that after it added
//! the files beside the video and selected the audio track, so its list is complete. It
//! doesn't choose again when the selected track changes, because a person who selects a
//! track by hand changes it too, and that choice stays until the next file.
//!
//! mpv can load the first file before the sidecar connects. So the sidecar also chooses
//! once when it connects.

use std::collections::VecDeque;
use std::time::Duration;

use media_screen::tracks::choice::{Choice, explain};
use media_screen::tracks::preferences::Preferences;
use media_screen::tracks::subtitle::{Classified, Track, classify};
use mpv_ipc::{Command, SUCCESS};
use serde::Deserialize;
use serde_json::{Value, json};

use super::languages;
use super::settings::Block;

/// mpv answers at once, so a longer wait means that it reads its socket no more.
const ANSWER: Duration = Duration::from_secs(5);

/// What causes a choice, in the words of the log.
pub const CONNECTED: &str = "the sidecar connected to mpv's socket";
pub const LOADED: &str = "mpv loaded a file";

/// The choices that wait, and the one that reads from mpv now. Each reads the place in
/// the playlist and then the list of the tracks.
pub struct Choices {
    preferences: Preferences,
    /// How many events each track of each item has, from its presentation block.
    counts: Vec<Vec<Count>>,
    waiting: VecDeque<&'static str>,
    reading: Option<Reading>,
}

struct Reading {
    cause: &'static str,
    /// The request whose answer comes next.
    id: u64,
    until: Duration,
    /// The place in the playlist, once mpv answered with it.
    position: Option<usize>,
}

/// What to do after a step.
#[derive(Debug, PartialEq)]
pub enum Next {
    /// Ask mpv for a property, and give the id to [`Choices::asked`].
    Ask(&'static str),
    /// Write a line to the log, and then call [`Choices::start`].
    Say(String),
    /// Send a command that the line describes, and then call [`Choices::start`].
    Set(String, Command),
    Nothing,
}

const POSITION: &str = "playlist-pos";
const TRACKS: &str = "track-list";

impl Choices {
    pub fn new(mut preferences: Preferences, presentations: &[Block]) -> Self {
        let lists = [
            &mut preferences.audio_languages,
            &mut preferences.subtitle_languages,
        ];
        for tag in lists.into_iter().flatten() {
            *tag = languages::settled(tag);
        }
        let counts = |block: &Block| {
            let block: Option<Counts> = serde_json::from_str(block.get()).ok();
            block.unwrap_or_default().subtitles
        };
        Self {
            preferences,
            counts: presentations.iter().map(counts).collect(),
            waiting: VecDeque::new(),
            reading: None,
        }
    }

    pub fn add(&mut self, cause: &'static str) {
        self.waiting.push_back(cause);
    }

    /// Starts the next choice that waits, when none reads from mpv.
    pub fn start(&mut self) -> Next {
        if self.reading.is_some() || self.waiting.is_empty() {
            return Next::Nothing;
        }
        Next::Ask(POSITION)
    }

    /// The id of the request that [`Next::Ask`] asked for.
    pub fn asked(&mut self, id: u64, now: Duration) {
        let until = now + ANSWER;
        match &mut self.reading {
            Some(reading) => {
                reading.id = id;
                reading.until = until;
            }
            None => {
                self.reading = self.waiting.pop_front().map(|cause| Reading {
                    cause,
                    id,
                    until,
                    position: None,
                });
            }
        }
    }

    pub fn deadline(&self) -> Option<Duration> {
        self.reading.as_ref().map(|reading| reading.until)
    }

    /// An answer of mpv. It is `None` when the answer is for another request.
    pub fn answered(&mut self, id: u64, data: Value, error: &str) -> Option<Next> {
        let reading = self.reading.as_mut().filter(|reading| reading.id == id)?;
        if error != SUCCESS {
            return Some(self.fail(&format!("mpv answered {error}")));
        }
        let Some(position) = reading.position else {
            return Some(match serde_json::from_value::<i64>(data) {
                Ok(position) => match usize::try_from(position) {
                    Ok(position) => {
                        reading.position = Some(position);
                        Next::Ask(TRACKS)
                    }
                    // mpv plays no item.
                    Err(_) => self.end(Next::Nothing),
                },
                Err(error) => self.fail(&error.to_string()),
            });
        };
        let tracks = match serde_json::from_value::<Vec<Entry>>(data) {
            Ok(tracks) => tracks,
            Err(error) => return Some(self.fail(&error.to_string())),
        };
        let cause = reading.cause;
        let next = self.choose(cause, position, &tracks);
        Some(self.end(next))
    }

    /// Ends a read that mpv didn't answer in time.
    pub fn tick(&mut self, now: Duration) -> Next {
        match &self.reading {
            Some(reading) if reading.until <= now => {
                self.fail(&format!("mpv did not answer in {}s", ANSWER.as_secs()))
            }
            _ => Next::Nothing,
        }
    }

    /// Ends the read and drops what waits, because mpv closed its socket.
    pub fn close(&mut self) -> Next {
        self.waiting.clear();
        match self.reading {
            Some(_) => self.fail("mpv closed its socket before it answered"),
            None => Next::Nothing,
        }
    }

    fn end(&mut self, next: Next) -> Next {
        self.reading = None;
        next
    }

    // mpv keeps the track that the flags of the tracks made it select.
    fn fail(&mut self, reason: &str) -> Next {
        let Some(reading) = self.reading.take() else {
            return Next::Nothing;
        };
        let property = reading.position.map_or(POSITION, |_| TRACKS);
        Next::Say(format!(
            "command: {}, but the subtitle track stays mpv's own choice, because reading {property} from mpv returned: {reason}",
            reading.cause
        ))
    }

    fn choose(&self, cause: &str, position: usize, tracks: &[Entry]) -> Next {
        let counts = self.counts.get(position).map_or(&[][..], Vec::as_slice);
        let item = position + 1;
        let (entries, classified) = subtitles(tracks, counts);
        if entries.is_empty() {
            return Next::Nothing;
        }
        let audio = tracks
            .iter()
            .find(|one| one.kind == "audio" && one.selected);
        let audio = languages::settled(audio.map_or("", |one| &one.lang));
        let (choice, reason) = explain(&classified, &audio, &self.preferences);
        let (sid, chosen) = match choice {
            Choice::Keep => {
                return Next::Say(format!(
                    "command: {cause}, but the subtitle track of item {item} stays mpv's own choice, because {reason}"
                ));
            }
            Choice::None => (json!("no"), "no subtitle track".to_string()),
            Choice::Track(at) => (
                json!(entries[at].id),
                describe(entries[at], &classified[at]),
            ),
        };
        Next::Set(
            format!(
                "command: {cause}, so the sidecar chose {chosen} for item {item}, because {reason}"
            ),
            vec![json!("set_property"), json!("sid"), sid],
        )
    }
}

/// One entry of mpv's `track-list`.
#[derive(Debug, Default, Deserialize)]
#[serde(default, rename_all = "kebab-case")]
struct Entry {
    id: i64,
    #[serde(rename = "type")]
    kind: String,
    lang: String,
    title: String,
    codec: String,
    default: bool,
    forced: bool,
    hearing_impaired: bool,
    external: bool,
    external_filename: String,
    /// The index of the stream in its container, as ffprobe counts.
    ff_index: Option<i64>,
    selected: bool,
}

/// The part of a presentation block that the choice reads.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct Counts {
    subtitles: Vec<Count>,
}

/// How many events a track of the file has. `stream` is the index of a track in the
/// video's container, and `file` is the name of a file beside the video.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct Count {
    stream: Option<i64>,
    file: String,
    events: Option<i64>,
}

impl Entry {
    fn file_name(&self) -> &str {
        let path = self.external_filename.as_str();
        path.rsplit_once('/').map_or(path, |(_, name)| name)
    }

    // The display adds a copy of a track to mpv, in the directory of mpv's socket, and
    // shows it in place of the track. So a copy is never a track to choose.
    fn is_copy_of_the_display(&self) -> bool {
        let name = self.file_name();
        self.external && name.starts_with("media-display-copy.") && name.ends_with(".ass")
    }

    // The path of a file is another one in the pod than in the library, and its name is
    // the same.
    fn events(&self, counts: &[Count]) -> Option<i64> {
        let of_this = |count: &&Count| match self.external {
            true => !count.file.is_empty() && count.file == self.file_name(),
            false => count.stream.is_some() && count.stream == self.ff_index,
        };
        counts.iter().find(of_this)?.events
    }

    fn for_the_rule(&self, counts: &[Count]) -> Track {
        Track {
            lang: languages::settled(&self.lang),
            title: self.title.clone(),
            codec: self.codec.clone(),
            default: self.default,
            forced: self.forced,
            hearing_impaired: self.hearing_impaired,
            file: self.external.then(|| self.file_name().to_string()),
            events: self.events(counts),
        }
    }
}

// The subtitle tracks, each with its role.
fn subtitles<'a>(tracks: &'a [Entry], counts: &[Count]) -> (Vec<&'a Entry>, Vec<Classified>) {
    let entries: Vec<&Entry> = tracks
        .iter()
        .filter(|one| one.kind == "sub" && !one.is_copy_of_the_display())
        .collect();
    let tracks: Vec<Track> = entries.iter().map(|one| one.for_the_rule(counts)).collect();
    let mut classified = classify(&tracks);
    for one in &mut classified {
        one.language = languages::base(&one.language);
    }
    (entries, classified)
}

// The track with what a person compares in mpv's list of tracks.
fn describe(entry: &Entry, track: &Classified) -> String {
    let language = match entry.lang.as_str() {
        "" => "no language",
        language => language,
    };
    let events = match track.track.events {
        Some(events) => format!("{events} events"),
        None => "no count".to_string(),
    };
    let role = track.role.word();
    format!("subtitle track {} ({language}, {role}, {events})", entry.id)
}

#[cfg(test)]
mod tests {
    use super::*;

    const RUNS: &str = include_str!("../../testdata/subtitles.json");

    // Runs one choice of the first item to its end.
    fn chosen(case: &Value) -> Next {
        let block = json!({ "subtitles": case["counts"] }).to_string();
        let block = serde_json::from_str(&block).unwrap();
        let preferences = Preferences::parse(&case["preferences"].to_string());
        let mut choices = Choices::new(preferences, &[block]);
        choices.add(LOADED);
        choices.asked(1, Duration::ZERO);
        choices.answered(1, json!(0), SUCCESS);
        choices.asked(2, Duration::ZERO);
        // The tracks of a case name their audio apart.
        let mut tracks = case["tracks"].as_array().unwrap().clone();
        tracks.push(json!({"id": 1, "type": "audio", "lang": case["audio"], "selected": true}));
        choices.answered(2, tracks.into(), SUCCESS).unwrap()
    }

    #[test]
    fn each_file_gets_the_track_that_the_rule_gives_it() {
        let cases: Vec<Value> = serde_json::from_str(RUNS).unwrap();
        for case in cases {
            let reason = case["reason"].as_str().unwrap();
            let want = match &case["sid"] {
                Value::Null => Next::Say(format!(
                    "command: {LOADED}, but the subtitle track of item 1 stays mpv's own choice, because {reason}"
                )),
                sid => Next::Set(
                    format!(
                        "command: {LOADED}, so the sidecar chose {} for item 1, because {reason}",
                        case["chosen"].as_str().unwrap()
                    ),
                    vec![json!("set_property"), json!("sid"), sid.clone()],
                ),
            };
            assert_eq!(chosen(&case), want, "{}", case["name"]);
        }
    }

    #[test]
    fn a_word_in_a_file_name_is_no_language() {
        let case = json!({
            "preferences": {"subtitles": "on", "subtitleLanguages": ["en"]},
            "tracks": [{"id": 4, "type": "sub", "external": true, "external-filename": "/media/Movie.web.srt"}],
            "audio": "jpn",
        });
        assert!(matches!(chosen(&case), Next::Set(_, command) if command[2] == json!(4)));
    }
}
