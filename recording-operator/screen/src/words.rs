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
    /// Why there is no pitch. A session doesn't depend on it, so it is
    /// never a warning.
    pub tuner: Option<String>,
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
            state: state(status, line),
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
            tuner: line
                .tuner
                .as_ref()
                .filter(|tuner| tuner.state == "failed")
                .and_then(|tuner| tuner.message.clone()),
        }
    }
}

/// Whether the space bar can't start a session. The studio then has no
/// tracks to record, and the message says why. Without a message, an older
/// `control` left the tracks out.
fn blocked(line: &Line) -> bool {
    line.tracks.is_empty() && line.message.is_some()
}

/// People read the large word from across the room and start to play, so a
/// studio that can't record isn't called ready.
fn state(status: Status, line: &Line) -> &'static str {
    match status {
        Status::Ready if blocked(line) => "Not ready",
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
fn action(status: Status, line: &Line) -> Option<&'static str> {
    match status {
        Status::Ready if blocked(line) => None,
        Status::Ready => Some("start recording"),
        Status::Starting | Status::Recording | Status::Interrupted => Some("stop"),
        Status::Stopping | Status::Unknown(_) => None,
    }
}

fn sentences(status: Status, line: &Line, stood_at: Option<&str>) -> Vec<Sentence> {
    let warning = line.message.as_ref().map(|text| Tone::Warning.say(text));
    match status {
        Status::Ready => [warning, tracks(line)]
            .into_iter()
            .chain(over(line))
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
        Status::Recording => {
            let live: Vec<_> = line
                .instruments
                .iter()
                .filter(|i| !i.saving)
                .map(|i| i.name.as_str())
                .collect();
            let notes = (!live.is_empty()).then(|| {
                Tone::Warning.say(format!(
                    "Recording audio. Notes from {} are not being saved.",
                    live.join(", ")
                ))
            });
            notes.into_iter().chain(warning).collect()
        }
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

/// What a person has to know about the sessions that are over.
///
/// The audio of a session with a fault is only in the outbox, so an older
/// one is on the page too. It gets the full sentence, unless the last session
/// has a fault of its own to explain. The corner then has the result of the
/// last session.
fn over(line: &Line) -> [Option<Sentence>; 2] {
    let last = line.last.as_ref();
    match older(line) {
        None => [last.and_then(open), None],
        Some(unsaved) if last.is_some_and(Last::in_trouble) => {
            let either = match &unsaved.directory {
                Some(directory) => format!("An older session isn't saved either: {directory}"),
                None => "An older session isn't saved either".into(),
            };
            [last.and_then(open), Some(Tone::Warning.say(either))]
        }
        Some(unsaved) => [open(unsaved), None],
    }
}

fn older(line: &Line) -> Option<&Last> {
    line.unsaved.as_ref().filter(|unsaved| unsaved.in_trouble())
}

/// The sentence about one session. One that is saved needs none, only the
/// fact in the corner.
///
/// The sentence about a fault can be about an older session, so it names the
/// session by its directory, which has the date and the time.
fn open(last: &Last) -> Option<Sentence> {
    let session = match &last.directory {
        Some(directory) => format!("The session {directory}"),
        None => "A session".into(),
    };
    match (last.state, &last.message) {
        (LastState::Saving, None) => {
            Some(Tone::Quiet.say("Saving the last session to the archive"))
        }
        (LastState::Saving, Some(message)) => {
            Some(Tone::Warning.say(format!("{session} isn't saved yet. {message}")))
        }
        (LastState::Failed, message) => {
            let why = message
                .as_deref()
                .unwrap_or("The conditions of its Recording say why");
            Some(Tone::Warning.say(format!("{session} needs help. {why}")))
        }
        (LastState::Empty, _) => {
            Some(Tone::Plain.say("The last session has no audio, so nothing was saved"))
        }
        (LastState::Saved | LastState::Other, _) => None,
    }
}

fn fact(status: Status, line: &Line) -> Option<Sentence> {
    match status {
        Status::Ready => {
            let last = line.last.as_ref()?;
            let named = |what: &str| match &last.directory {
                Some(directory) => format!("{what}: {directory}"),
                None => what.into(),
            };
            match last.state {
                // The sentence about it has the directory already.
                _ if last.in_trouble() => None,
                LastState::Saved => Some(Tone::Quiet.say(named("Last session saved"))),
                // The sentence is about the older session, so the corner has
                // all that the page says about this one.
                LastState::Saving if older(line).is_some() => {
                    Some(Tone::Quiet.say(named("Saving the last session")))
                }
                LastState::Empty if older(line).is_some() => {
                    Some(Tone::Warning.say("The last session has no audio"))
                }
                LastState::Saving => last.directory.as_ref().map(|name| Tone::Quiet.say(name)),
                LastState::Failed | LastState::Empty | LastState::Other => None,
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
    fn recording_names_only_the_instruments_whose_notes_are_not_saved() {
        let words = after(&in_state(
            "recording",
            r#","instruments":[
            {"name":"organ","saving":true},{"name":"piano","saving":false}]"#,
        ));
        assert_eq!(
            texts(&words),
            ["Recording audio. Notes from piano are not being saved."]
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
    fn a_studio_that_cannot_record_does_not_look_ready() {
        let words = |rest: &str| {
            let words = after(&format!(r#"{{"state":"ready"{rest}}}"#));
            (words.state, words.action)
        };
        let ready = ("Ready", Some("start recording"));
        let tracks = r#","tracks":[{"name":"kick"}]"#;
        let message = r#","message":"The mixer is off""#;
        assert_eq!(words(message), ("Not ready", None));
        assert_eq!(words(&format!("{message}{tracks}")), ready);
        assert_eq!(words(tracks), ready);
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
                "The session a/b needs help. The conditions of its Recording say why",
                "",
            ),
            (
                r#"{"state":"failed","directory":"a/b","message":"The archive is full"}"#,
                "The session a/b needs help. The archive is full",
                "",
            ),
            (
                r#"{"state":"failed","message":"The archive is full"}"#,
                "A session needs help. The archive is full",
                "",
            ),
            (
                r#"{"state":"saving","directory":"a/b","message":"The next try is at 19:35. The archive is full"}"#,
                "The session a/b isn't saved yet. The next try is at 19:35. The archive is full",
                "",
            ),
            (
                r#"{"state":"empty"}"#,
                "The last session has no audio, so nothing was saved",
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

    /// The person who just played looks for that take, and the one who has to
    /// save an older one looks for the fault.
    #[test]
    fn an_older_session_with_a_fault_hides_nothing_about_the_last_one() {
        const FULL: &str = "The next try is at 19:35. The archive is full";
        let failed = format!(r#"{{"state":"failed","directory":"a/old","message":"{FULL}"}}"#);
        let retrying = format!(r#"{{"state":"saving","directory":"a/old","message":"{FULL}"}}"#);
        let needs_help = format!("The session a/old needs help. {FULL}");
        let not_yet = format!("The session a/old isn't saved yet. {FULL}");
        let either = "An older session isn't saved either: a/old";
        let saved = r#"{"state":"saved","directory":"a/new"}"#;
        let new_failed = r#"{"state":"failed","directory":"a/new","message":"No"}"#;
        let new_retrying = r#"{"state":"saving","directory":"a/new","message":"No"}"#;
        let cases = [
            (
                saved,
                &failed,
                vec![&*needs_help],
                "Last session saved: a/new",
            ),
            (
                saved,
                &retrying,
                vec![&*not_yet],
                "Last session saved: a/new",
            ),
            (
                r#"{"state":"saving","directory":"a/new"}"#,
                &failed,
                vec![&*needs_help],
                "Saving the last session: a/new",
            ),
            (
                r#"{"state":"saving"}"#,
                &retrying,
                vec![&*not_yet],
                "Saving the last session",
            ),
            (
                r#"{"state":"empty"}"#,
                &failed,
                vec![&*needs_help],
                "The last session has no audio",
            ),
            (
                new_failed,
                &retrying,
                vec!["The session a/new needs help. No", either],
                "",
            ),
            (
                new_retrying,
                &failed,
                vec!["The session a/new isn't saved yet. No", either],
                "",
            ),
            (r#"{"state":"mixing"}"#, &failed, vec![&*needs_help], ""),
        ];
        for (last, unsaved, sentences, fact) in cases {
            let line = format!(r#"{{"state":"ready","last":{last},"unsaved":{unsaved}}}"#);
            let words = after(&line);
            assert_eq!(texts(&words), sentences, "{line}");
            let corner = words.fact.map(|fact| fact.text).unwrap_or_default();
            assert_eq!(corner, fact, "{line}");
        }
    }

    /// A state that a newer `control` gives an older session isn't a fault
    /// that this screen can explain.
    #[test]
    fn an_older_session_without_a_known_fault_says_nothing() {
        let last = r#""last":{"state":"saved","directory":"a/new"}"#;
        let alone = after(&format!(r#"{{"state":"ready",{last}}}"#));
        for state in ["mixing", "saved", "saving", "empty"] {
            let unsaved = format!(r#""unsaved":{{"state":"{state}","directory":"a/old"}}"#);
            let words = after(&format!(r#"{{"state":"ready",{last},{unsaved}}}"#));
            assert_eq!(
                (words.sentences, words.fact),
                (alone.sentences.clone(), alone.fact.clone()),
                "{state}"
            );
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
