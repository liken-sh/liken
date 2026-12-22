//! Everything that the screen says, as text. The drawing in `page` decides
//! where each part goes.
//!
//! The state is always a word, so nobody has to know what a color means.

use crate::contract::{Last, LastState, Line};
use crate::elapsed;
use crate::meter::Mark;
use crate::studio::{Doubt, Status, Studio};

/// The text of one picture. Two equal values draw the same, apart from the
/// time and the meters of a session that is being recorded.
#[derive(Debug, Clone, PartialEq)]
pub struct Words {
    pub status: Status,
    pub studio: String,
    /// The state, in the brand's symbols and a word or two.
    pub state: &'static str,
    /// The length of a session that isn't being recorded now. During
    /// Recording the time moves, so it isn't part of the words.
    pub stood_at: Option<String>,
    /// What the state means, the most important sentence first.
    pub sentences: Vec<Sentence>,
    /// What the space bar does.
    pub action: Option<&'static str>,
    /// The fact in the corner of the page.
    pub fact: Option<Sentence>,
    pub tracks: Vec<Track>,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Sentence {
    pub text: String,
    pub tone: Tone,
    /// The names in a sentence that lists the tracks. The page shortens it
    /// with [`records`] when it is long.
    pub names: Vec<String>,
}

/// How much a sentence matters to a person in the room.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Tone {
    /// It has to be read from across the room.
    Loud,
    Plain,
    Quiet,
    /// Something is wrong.
    Warning,
}

impl Tone {
    fn say(self, text: impl Into<String>) -> Sentence {
        Sentence {
            text: text.into(),
            tone: self,
            names: Vec::new(),
        }
    }
}

/// The name of a track beside its meter.
#[derive(Debug, Clone, PartialEq)]
pub struct Track {
    pub name: String,
    /// Only noise has come from the track for a while.
    pub silent: bool,
}

impl Words {
    pub fn of(studio: &Studio, at: f64) -> Self {
        let status = studio.status(at);
        let line = studio.line();
        let stood_at = studio.elapsed(at).map(elapsed::text);
        Self {
            status,
            studio: line.studio.clone(),
            state: state(status),
            sentences: sentences(status, line, stood_at.as_deref()),
            stood_at: stood_at.filter(|_| matches!(status, Status::Interrupted | Status::Stopping)),
            action: action(status, line),
            fact: fact(status, line),
            tracks: line
                .tracks
                .iter()
                .zip(studio.readings(at))
                .map(|(track, reading)| Track {
                    name: track.name.clone(),
                    silent: reading.mark == Mark::NoSignal,
                })
                .collect(),
        }
    }
}

fn state(status: Status) -> &'static str {
    match status {
        Status::Ready => "Ready",
        Status::Starting => "Starting",
        Status::Recording => "● Recording",
        Status::Interrupted => "▲ Recording interrupted",
        Status::Stopping => "■ Stopping",
        Status::Unknown(_) => "? Unknown",
    }
}

/// The space bar ends any active session. A second press does nothing while
/// a session stops, and nobody knows what a press does in Unknown.
///
/// A studio that has no tracks to record can't start a session, and the
/// message says why. Without a message, an older `control` left the tracks
/// out.
fn action(status: Status, line: &Line) -> Option<&'static str> {
    match status {
        Status::Ready if line.tracks.is_empty() && line.message.is_some() => None,
        Status::Ready => Some("start recording"),
        Status::Starting | Status::Recording | Status::Interrupted => Some("stop"),
        Status::Stopping | Status::Unknown(_) => None,
    }
}

fn sentences(status: Status, line: &Line, stood_at: Option<&str>) -> Vec<Sentence> {
    let warning = line.message.as_ref().map(|text| Tone::Warning.say(text));
    match status {
        Status::Ready => [warning, tracks(line), line.last.as_ref().and_then(open)]
            .into_iter()
            .flatten()
            .collect(),
        Status::Starting => [
            warning,
            Some(Tone::Plain.say("No audio has been saved yet. Wait for the red border")),
            tracks(line),
        ]
        .into_iter()
        .flatten()
        .collect(),
        Status::Recording => warning.into_iter().collect(),
        Status::Interrupted => [
            line.message.as_ref().map(|text| Tone::Plain.say(text)),
            // The message can be about something else, such as a key press, so
            // this doesn't point at it.
            Some(
                Tone::Quiet
                    .say("No audio is being saved now. Recording continues when the audio returns"),
            ),
        ]
        .into_iter()
        .flatten()
        .collect(),
        Status::Stopping => [
            Some(Tone::Plain.say("This room may still be recorded until this screen says Ready")),
            warning,
        ]
        .into_iter()
        .flatten()
        .collect(),
        Status::Unknown(doubt) => unknown(doubt, line, stood_at),
    }
}

/// An old message can't explain a doubt that the screen has by itself, so
/// only the doubt that `control` told comes with its message.
fn unknown(doubt: Doubt, line: &Line, stood_at: Option<&str>) -> Vec<Sentence> {
    let risk = match stood_at {
        Some(_) => "A session may be running",
        None => "This screen can't tell whether a session is running",
    };
    let reason = match doubt {
        Doubt::Told => line.message.as_deref(),
        Doubt::NothingYet => Some("Waiting for the control container of this pod to answer"),
        Doubt::Lost => Some("The control container of this pod closed the connection"),
        Doubt::Silent => Some("The control container of this pod has sent nothing for 5 seconds"),
        Doubt::Unreadable => {
            Some("The control container of this pod sent a line that this screen can't read")
        }
    };
    let known = stood_at.map(|time| format!("The session's length was {time} at the last report"));
    [
        Some(Tone::Loud.say(risk)),
        reason.map(|text| Tone::Plain.say(text)),
        known.map(|text| Tone::Quiet.say(text)),
    ]
    .into_iter()
    .flatten()
    .collect()
}

/// The names of the tracks that a session records.
fn tracks(line: &Line) -> Option<Sentence> {
    let names: Vec<String> = line.tracks.iter().map(|track| track.name.clone()).collect();
    (!names.is_empty()).then(|| Sentence {
        text: records(&names, names.len()),
        tone: Tone::Quiet,
        names,
    })
}

/// The sentence with the first `shown` names, and the number of the others.
pub fn records(names: &[String], shown: usize) -> String {
    let mut parts = names[..shown].to_vec();
    if shown < names.len() {
        parts.push(format!("{} more", names.len() - shown));
    }
    let list = match parts.as_slice() {
        [one, two] => format!("{one} and {two}"),
        [most @ .., last] if !most.is_empty() => format!("{}, and {last}", most.join(", ")),
        _ => parts.concat(),
    };
    format!("Records {list}")
}

/// What is still open about the last session. One that is saved needs no
/// sentence, only the fact in the corner.
fn open(last: &Last) -> Option<Sentence> {
    match (last.state, &last.message) {
        (LastState::Saving, _) => Some(Tone::Quiet.say("Saving the last session to the archive")),
        (LastState::Failed, Some(message)) => {
            Some(Tone::Warning.say(format!("The last session needs help: {message}")))
        }
        (LastState::Failed, None) => Some(
            Tone::Warning
                .say("The last session needs help. The conditions of its Recording say why"),
        ),
        (LastState::Saved | LastState::Other, _) => None,
    }
}

fn fact(status: Status, line: &Line) -> Option<Sentence> {
    match status {
        Status::Ready => {
            let last = line.last.as_ref()?;
            match (last.state, &last.directory) {
                (LastState::Saved, Some(directory)) => {
                    Some(Tone::Quiet.say(format!("Last session saved: {directory}")))
                }
                (LastState::Saved, None) => Some(Tone::Quiet.say("Last session saved")),
                (LastState::Saving | LastState::Failed, Some(directory)) => {
                    Some(Tone::Quiet.say(directory))
                }
                _ => None,
            }
        }
        // Nothing is recorded yet, and the line's count is from before the
        // doubt.
        Status::Starting | Status::Unknown(_) => None,
        Status::Recording | Status::Interrupted | Status::Stopping => {
            Some(match line.session.as_ref()?.gaps {
                0 => Tone::Quiet.say("No gaps"),
                1 => Tone::Warning.say("1 gap"),
                gaps => Tone::Warning.say(format!("{gaps} gaps")),
            })
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::stream::Heard;

    /// The words two seconds after this line arrived.
    fn after(line: &str) -> Words {
        let mut studio = Studio::default();
        studio.hear(&Heard::Line(line.into()), 0.0);
        Words::of(&studio, 2.0)
    }

    fn texts(words: &Words) -> Vec<&str> {
        words
            .sentences
            .iter()
            .map(|sentence| sentence.text.as_str())
            .collect()
    }

    const SESSION: &str = r#""session":{"name":"practice-1","seconds":83.4,"gaps":2}"#;

    /// A line in this state, with the session that Recording has to have.
    fn in_state(state: &str, rest: &str) -> String {
        let session = if state == "recording" {
            format!(",{SESSION}")
        } else {
            String::new()
        };
        format!(r#"{{"state":"{state}"{session}{rest}}}"#)
    }

    #[test]
    fn an_interruption_says_what_ends_it_without_the_message() {
        let words = after(&in_state("interrupted", ""));
        assert_eq!(
            texts(&words),
            ["No audio is being saved now. Recording continues when the audio returns"]
        );
    }

    #[test]
    fn every_state_is_named() {
        let cases = [
            ("ready", "Ready", Some("start recording")),
            ("starting", "Starting", Some("stop")),
            ("recording", "● Recording", Some("stop")),
            ("interrupted", "▲ Recording interrupted", Some("stop")),
            ("stopping", "■ Stopping", None),
            ("unknown", "? Unknown", None),
            ("rehearsing", "? Unknown", None),
        ];
        for (state, name, action) in cases {
            let words = after(&in_state(state, ""));
            assert_eq!((words.state, words.action), (name, action), "{state}");
        }
    }

    #[test]
    fn a_studio_that_cannot_record_has_no_hint_about_the_key() {
        let action = |rest: &str| after(&format!(r#"{{"state":"ready"{rest}}}"#)).action;
        let tracks = r#","tracks":[{"name":"kick"}]"#;
        let message = r#","message":"The mixer is off""#;
        assert_eq!(action(message), None);
        assert_eq!(
            action(&format!("{message}{tracks}")),
            Some("start recording")
        );
        assert_eq!(action(tracks), Some("start recording"));
    }

    #[test]
    fn an_unknown_state_says_when_a_session_may_be_running() {
        let during = after(&format!(r#"{{"state":"unknown",{SESSION}}}"#));
        assert_eq!(
            texts(&during),
            [
                "A session may be running",
                "The session's length was 0:01:23 at the last report"
            ]
        );

        let idle = after(r#"{"state":"unknown","message":"The API server doesn't answer"}"#);
        assert_eq!(
            texts(&idle),
            [
                "This screen can't tell whether a session is running",
                "The API server doesn't answer"
            ]
        );
    }

    #[test]
    fn a_stream_that_ends_during_a_session_says_so_without_the_old_message() {
        let mut studio = Studio::default();
        let line = format!(r#"{{"state":"recording","message":"An old warning",{SESSION}}}"#);
        studio.hear(&Heard::Line(line), 0.0);
        studio.hear(&Heard::End, 1.0);

        assert_eq!(
            texts(&Words::of(&studio, 1.0))[..2],
            [
                "A session may be running",
                "The control container of this pod closed the connection"
            ]
        );
    }

    #[test]
    fn each_doubt_has_its_own_reason() {
        let doubts = [
            Doubt::NothingYet,
            Doubt::Lost,
            Doubt::Silent,
            Doubt::Unreadable,
        ];
        let reasons: std::collections::HashSet<String> = doubts
            .iter()
            .map(|doubt| unknown(*doubt, &Line::default(), None)[1].text.clone())
            .collect();
        assert_eq!(reasons.len(), doubts.len());
    }

    #[test]
    fn the_message_of_the_line_is_shown_with_any_state() {
        for state in [
            "ready",
            "starting",
            "recording",
            "interrupted",
            "stopping",
            "unknown",
        ] {
            let words = after(&in_state(state, r#","message":"Hello""#));
            assert!(texts(&words).contains(&"Hello"), "{state}: {words:?}");
        }
    }

    #[test]
    fn only_a_session_that_stands_still_has_its_length_in_the_words() {
        let length = |state: &str| after(&format!(r#"{{"state":"{state}",{SESSION}}}"#)).stood_at;
        assert_eq!(length("interrupted").as_deref(), Some("0:01:23"));
        assert_eq!(length("stopping").as_deref(), Some("0:01:23"));
        assert_eq!(length("starting"), None);
        assert_eq!(length("recording"), None);
    }

    #[test]
    fn the_gaps_of_a_session_are_in_the_corner() {
        let gaps = |gaps: u64| {
            after(&format!(
                r#"{{"state":"recording","session":{{"name":"a","gaps":{gaps}}}}}"#
            ))
            .fact
        };
        assert_eq!(gaps(0), Some(Tone::Quiet.say("No gaps")));
        assert_eq!(gaps(1), Some(Tone::Warning.say("1 gap")));
        assert_eq!(gaps(3), Some(Tone::Warning.say("3 gaps")));
    }

    #[test]
    fn the_tracks_of_the_next_session_are_a_sentence() {
        let sentence = |names: &[&str]| {
            let tracks: Vec<String> = names
                .iter()
                .map(|name| format!(r#"{{"name":"{name}"}}"#))
                .collect();
            let words = after(&format!(
                r#"{{"state":"ready","tracks":[{}]}}"#,
                tracks.join(",")
            ));
            texts(&words).join("")
        };
        assert_eq!(sentence(&[]), "");
        assert_eq!(sentence(&["kick"]), "Records kick");
        assert_eq!(sentence(&["kick", "vocal"]), "Records kick and vocal");
        assert_eq!(
            sentence(&["kick", "bass", "vocal"]),
            "Records kick, bass, and vocal"
        );
    }

    #[test]
    fn a_shortened_list_counts_the_names_that_it_leaves_out() {
        let names = ["kick", "bass", "vocal"].map(String::from);
        assert_eq!(records(&names, 2), "Records kick, bass, and 1 more");
        assert_eq!(records(&names, 1), "Records kick and 2 more");
    }

    #[test]
    fn the_ready_screen_says_what_became_of_the_last_session() {
        let cases = [
            (
                r#"{"state":"saved","directory":"a/b"}"#,
                "",
                "Last session saved: a/b",
            ),
            (r#"{"state":"saved"}"#, "", "Last session saved"),
            (
                r#"{"state":"saving","directory":"a/b"}"#,
                "Saving the last session to the archive",
                "a/b",
            ),
            (
                r#"{"state":"failed","directory":"a/b"}"#,
                "The last session needs help. The conditions of its Recording say why",
                "a/b",
            ),
            (
                r#"{"state":"failed","message":"The archive is full"}"#,
                "The last session needs help: The archive is full",
                "",
            ),
            (r#"{"state":"mixing","directory":"a/b"}"#, "", ""),
        ];
        for (last, sentence, fact) in cases {
            let words = after(&format!(r#"{{"state":"ready","last":{last}}}"#));
            assert_eq!(texts(&words).join(""), sentence, "{last}");
            let corner = words.fact.map(|fact| fact.text).unwrap_or_default();
            assert_eq!(corner, fact, "{last}");
        }
    }

    #[test]
    fn a_track_with_only_noise_is_marked() {
        let mut studio = Studio::default();
        let line = r#"{"state":"recording","session":{"name":"a"},
            "tracks":[{"name":"kick","peak":-9},{"name":"vocal","peak":-144.5}]}"#;
        for at in [0.0, 4.0, 8.0, 12.0] {
            studio.hear(&Heard::Line(line.into()), at);
        }
        let silent: Vec<bool> = Words::of(&studio, 12.0)
            .tracks
            .iter()
            .map(|track| track.silent)
            .collect();
        assert_eq!(silent, [false, true]);
    }
}
