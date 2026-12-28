//! Everything that the screen says, as text. The drawing in `page` decides
//! where each part goes.
//!
//! The state is always a word, so nobody has to know what a color means.

use crate::contract::{Header, Last, LastState, Line, PageName};
use crate::elapsed;
use crate::studio::{Doubt, Status, Studio};

/// The text of one picture. Two equal values draw the same, apart from the
/// clock and the rows.
#[derive(Debug, Clone, PartialEq)]
pub struct Words {
    pub status: Status,
    /// Nobody plays, so the header has room for the last session.
    pub quiet: bool,
    /// The page says Not ready.
    pub blocked: bool,
    /// `control` wrote the header, for a page of the songs.
    pub named: bool,
    /// The room is saved, and nobody plays a take. The frame is thin then.
    pub between: bool,
    pub state: String,
    /// What the state means, beside it.
    pub fact: Option<Sentence>,
    /// What is wrong with the whole room, the most important first.
    pub tiles: Vec<Tile>,
    /// What the space bar does.
    pub action: Option<String>,
    /// Everything else, the most important first.
    pub sentences: Vec<Sentence>,
}

/// A fault of the whole room, in a few words for the header.
#[derive(Debug, Clone, PartialEq)]
pub struct Tile {
    pub text: String,
    /// It is over, so nobody has to act now.
    pub over: bool,
    /// A sentence says it too, and says more.
    pub said: bool,
}

impl Tile {
    /// The same words for the foot, when the header has no room.
    pub fn sentence(&self) -> Option<Sentence> {
        let mut letters = self.text.chars();
        let first = letters.next().filter(|_| !self.said)?;
        let text: String = first.to_uppercase().chain(letters).collect();
        Some(Tone::Warning.say(text))
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Sentence {
    pub text: String,
    pub tone: Tone,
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
        }
    }
}

impl Words {
    pub fn of(studio: &Studio, at: f64) -> Self {
        let status = studio.status(at);
        let line = studio.line();
        let quiet = status == Status::Ready && (blocked(line) || !studio.history.flowing(at));
        let words = Self {
            status,
            quiet,
            blocked: status == Status::Ready && blocked(line),
            named: false,
            between: false,
            state: state(status, line).into(),
            fact: fact(status, studio, quiet, at),
            tiles: tiles(status, studio),
            action: action(status, line).map(Into::into),
            sentences: sentences(status, studio, quiet, at),
        };
        match header(status, line) {
            Some(header) => words.of_a_song(header, line),
            None => words,
        }
    }

    /// The same for the pages of the songs, whose header `control` writes. What
    /// is wrong with a session is a tile there, and the main page says more. The
    /// foot has the keys then.
    fn of_a_song(self, header: &Header, line: &Line) -> Self {
        let tone = if header.quiet {
            Tone::Quiet
        } else {
            Tone::Plain
        };
        let taking = line.page.as_ref().is_some_and(|page| page.taking);
        Self {
            quiet: false,
            blocked: false,
            named: true,
            between: self.status == Status::Recording && !taking,
            state: header.state.clone(),
            fact: header.fact.as_ref().map(|fact| tone.say(fact)),
            action: header.action.clone(),
            sentences: line
                .message
                .iter()
                .map(|text| Tone::Warning.say(text))
                .collect(),
            ..self
        }
    }
}

/// The header that `control` writes for the page that is open. A session that is
/// interrupted, one that stops, and a doubt have the one of the main page.
fn header(status: Status, line: &Line) -> Option<&Header> {
    let page = line.page.as_ref().filter(|page| {
        page.name != PageName::Main
            && matches!(status, Status::Ready | Status::Starting | Status::Recording)
    })?;
    page.header.as_ref()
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
        Status::Recording => "Recording",
        Status::Interrupted => "Interrupted",
        Status::Stopping => "Stopping",
        Status::Unknown(_) => "Unknown",
    }
}

/// The space bar ends any active session. A second press does nothing while
/// a session stops, and nobody knows what a press does in Unknown.
fn action(status: Status, line: &Line) -> Option<&'static str> {
    match status {
        Status::Ready if blocked(line) => None,
        Status::Ready => Some("record"),
        Status::Starting | Status::Recording | Status::Interrupted => Some("stop"),
        Status::Stopping | Status::Unknown(_) => None,
    }
}

fn sentences(status: Status, studio: &Studio, quiet: bool, at: f64) -> Vec<Sentence> {
    let line = studio.line();
    let warning = line.message.as_ref().map(|text| Tone::Warning.say(text));
    let mut sentences: Vec<Sentence> = match status {
        Status::Unknown(doubt) => {
            let stood_at = studio.elapsed(at).map(elapsed::text);
            return unknown(doubt, line, stood_at.as_deref());
        }
        Status::Ready => {
            // The header of a quiet page has room for the last session.
            let last = last(line).filter(|_| !quiet);
            let over = over(line).into_iter().flatten();
            warning.into_iter().chain(over).chain(last).collect()
        }
        Status::Starting => warning.into_iter().collect(),
        Status::Recording => {
            let live = unsaved_notes(line);
            let notes = (!live.is_empty()).then(|| {
                let names = live.join(", ");
                Tone::Warning.say(format!("Notes from {names} are not being saved"))
            });
            // The message is about the whole session.
            warning.into_iter().chain(notes).collect()
        }
        Status::Interrupted => {
            let ends = Tone::Quiet.say("Recording continues when the audio returns");
            warning.into_iter().chain([ends]).collect()
        }
        Status::Stopping => {
            let ends =
                Tone::Quiet.say("This room may still be recorded until this screen says Ready");
            warning.into_iter().chain([ends]).collect()
        }
    };
    // A session doesn't depend on the tuner, so this is never a warning.
    let tuner = line.tuner.as_ref().filter(|tuner| tuner.state == "failed");
    let why = tuner.and_then(|tuner| tuner.message.as_ref());
    sentences.extend(why.map(|text| Tone::Quiet.say(text)));
    sentences
}

fn unsaved_notes(line: &Line) -> Vec<&str> {
    let live = line.instruments.iter().filter(|i| !i.saving);
    live.map(|i| i.name.as_str()).collect()
}

/// What is wrong with the whole room. Something that can still be helped is
/// before something that is over.
fn tiles(status: Status, studio: &Studio) -> Vec<Tile> {
    let line = studio.line();
    let tile = |text: String, said| Tile {
        text,
        over: false,
        said,
    };
    let mut tiles = Vec::new();
    if matches!(status, Status::Unknown(_)) {
        return tiles;
    }
    // A studio that isn't ready has the message as its largest sentence.
    if !(status == Status::Ready && blocked(line)) {
        let faults = [
            (line.muted, "muted, only silence is saved"),
            (line.no_keyboard, "no keyboard"),
        ];
        let present = faults.into_iter().filter(|(is, _)| *is);
        tiles.extend(present.map(|(_, text)| tile(text.into(), false)));
    }
    match status {
        Status::Ready => {
            let trouble = [&line.last, &line.unsaved].into_iter().flatten();
            if trouble.into_iter().any(Last::in_trouble) {
                tiles.push(tile("session not saved".into(), true));
            }
        }
        Status::Recording | Status::Interrupted | Status::Stopping => {
            let session = line.session.as_ref();
            if let Some(free) = session.and_then(|s| s.free_seconds)
                && free < 3600.0
            {
                let minutes = (free / 60.0).max(0.0) as u64;
                tiles.push(tile(format!("{minutes} min of disk left"), false));
            }
            if status == Status::Recording && !unsaved_notes(line).is_empty() {
                tiles.push(tile("notes not saved".into(), true));
            }
            tiles.extend(lost(studio).map(|text| Tile {
                over: true,
                ..tile(text, false)
            }));
        }
        Status::Starting | Status::Unknown(_) => {}
    }
    tiles
}

/// How much audio the session lost, and when it last lost some.
fn lost(studio: &Studio) -> Option<String> {
    let count = studio.line().session.as_ref()?.gaps;
    let gaps = &studio.history.gaps;
    let known = gaps.last().filter(|_| gaps.len() as u64 >= count);
    let Some((at, _)) = known else {
        // The recorder counts a loss before it says when it was.
        return match count {
            0 => None,
            1 => Some("audio lost once".into()),
            _ => Some(format!("audio lost {count} times")),
        };
    };
    let seconds: f64 = gaps.iter().map(|(_, length)| length).sum();
    let last = if gaps.len() > 1 { ", last at" } else { " at" };
    Some(format!("{seconds:.1} s lost{last} {}", elapsed::text(*at)))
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

/// What the state means for somebody who plays. A quiet Ready page says what
/// became of the last session instead.
fn fact(status: Status, studio: &Studio, quiet: bool, at: f64) -> Option<Sentence> {
    match status {
        Status::Ready if quiet => last(studio.line()),
        Status::Ready => Some(Tone::Plain.say("nothing is saved")),
        Status::Starting => Some(Tone::Plain.say("nothing is saved yet")),
        Status::Interrupted => {
            let (since, _) = studio.history.interrupted?;
            let seconds = (studio.history.now(at) - since).max(0.0);
            let time = match seconds {
                ..60.0 => format!("{} s", seconds as u64),
                _ => elapsed::text(seconds),
            };
            Some(Tone::Plain.say(format!("nothing is saved for {time}")))
        }
        Status::Stopping => Some(Tone::Plain.say("wait, it may still be recording")),
        Status::Recording | Status::Unknown(_) => None,
    }
}

/// What became of the last session, when no sentence says it.
fn last(line: &Line) -> Option<Sentence> {
    let last = line.last.as_ref()?;
    let named = |what: &str| match &last.directory {
        Some(directory) => format!("{what}: {directory}"),
        None => what.into(),
    };
    match last.state {
        // The sentence about it has the directory already.
        _ if last.in_trouble() => None,
        LastState::Saved => Some(Tone::Quiet.say(named("Last session saved"))),
        // The sentence is about the older session, so this is all that the
        // page says about this one.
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

    /// The facts and the tiles of a line, two seconds after it arrived.
    fn header(line: &str) -> (Option<String>, Vec<String>) {
        let words = after(line);
        let tiles = words.tiles.into_iter().map(|tile| tile.text).collect();
        (words.fact.map(|fact| fact.text), tiles)
    }

    #[test]
    fn a_state_says_what_it_means_for_a_player() {
        for (state, want) in [
            ("ready", None),
            ("starting", Some("nothing is saved yet")),
            ("recording", None),
            ("interrupted", Some("nothing is saved for 2 s")),
            ("stopping", Some("wait, it may still be recording")),
            ("unknown", None),
        ] {
            assert_eq!(header(&in_state(state, "")).0.as_deref(), want, "{state}");
        }
    }

    #[test]
    fn a_long_interruption_counts_minutes() {
        let mut studio = Studio::default();
        for at in 0..75 {
            studio.hear(
                &Heard::Line(r#"{"state":"interrupted"}"#.into()),
                f64::from(at),
            );
        }
        let fact = Words::of(&studio, 74.5).fact.unwrap().text;
        assert_eq!(fact, "nothing is saved for 1:14");
    }

    #[test]
    fn a_healthy_session_has_no_tiles() {
        let healthy = r#"{"state":"recording","session":{"name":"a","free_seconds":3600}}"#;
        assert_eq!(header(healthy), (None, vec![]));
    }

    #[test]
    fn what_can_still_be_helped_is_before_what_is_over() {
        let line = r#"{"state":"recording","session":{"name":"a","gaps":2,"free_seconds":1230},
            "instruments":[{"name":"organ","saving":true},{"name":"piano","saving":false}]}"#;
        assert_eq!(
            header(line).1,
            [
                "20 min of disk left",
                "notes not saved",
                "audio lost 2 times"
            ]
        );
        assert_eq!(
            texts(&after(line)),
            ["Notes from piano are not being saved"]
        );
    }

    #[test]
    fn a_loss_says_how_much_and_when() {
        let lost = |gaps: &str| {
            let mut studio = Studio::default();
            let line = r#"{"state":"recording","session":{"name":"a","seconds":2600,"gaps":1}}"#;
            studio.hear(&Heard::Line(line.into()), 0.0);
            let past = format!(r#"{{"session":"a","gaps":{gaps}}}"#);
            let past = serde_json::from_str(&past).unwrap();
            studio.hear(&Heard::Overview(Box::new(past)), 0.0);
            Words::of(&studio, 0.0).tiles
        };
        let over = |text: &str| Tile {
            text: text.into(),
            over: true,
            said: false,
        };
        assert_eq!(lost("[]"), [over("audio lost once")]);
        assert_eq!(lost("[[2526.2,0.4]]"), [over("0.4 s lost at 42:06")]);
        assert_eq!(
            lost("[[1063,1.8],[2526.2,0.4]]"),
            [over("2.2 s lost, last at 42:06")]
        );
    }

    /// The overview can be late or never come, and the count is there at once.
    #[test]
    fn a_later_loss_is_not_hidden_by_an_earlier_one() {
        let mut studio = Studio::default();
        let line = |gaps: u32| {
            let session = format!(r#"{{"name":"a","seconds":2600,"gaps":{gaps}}}"#);
            Heard::Line(format!(r#"{{"state":"recording","session":{session}}}"#))
        };
        studio.hear(&line(1), 0.0);
        let past = serde_json::from_str(r#"{"session":"a","gaps":[[1063,0.4]]}"#).unwrap();
        studio.hear(&Heard::Overview(Box::new(past)), 0.0);
        assert_eq!(Words::of(&studio, 0.0).tiles[0].text, "0.4 s lost at 17:43");
        studio.hear(&line(3), 1.0);
        assert_eq!(Words::of(&studio, 1.0).tiles[0].text, "audio lost 3 times");
    }

    #[test]
    fn a_fault_of_the_whole_room_is_before_one_of_the_notes() {
        let (muted, lost) = (r#""muted":true"#, r#""no_keyboard":true"#);
        for (state, fault, want) in [
            (
                "recording",
                muted,
                vec!["muted, only silence is saved", "notes not saved"],
            ),
            ("recording", lost, vec!["no keyboard", "notes not saved"]),
            ("interrupted", lost, vec!["no keyboard"]),
            ("ready", lost, vec!["no keyboard"]),
            ("recording", r#""muted":false"#, vec!["notes not saved"]),
        ] {
            let session = match state {
                "ready" => "",
                _ => r#""session":{"name":"a"},"#,
            };
            let words = after(&format!(
                r#"{{"state":"{state}","message":"Something else",{fault},{session}"tracks":[{{"name":"voice"}}],
                "instruments":[{{"name":"organ","saving":false}}]}}"#
            ));
            let tiles: Vec<_> = words.tiles.iter().map(|tile| &tile.text).collect();
            assert_eq!(tiles, want, "{state}: {fault}");
            assert_eq!(texts(&words)[0], "Something else");
        }
    }

    #[test]
    fn a_session_with_a_fault_has_a_tile_on_ready() {
        for (last, want) in [
            (r#"{"state":"saved"}"#, vec![]),
            (r#"{"state":"saving"}"#, vec![]),
            (r#"{"state":"failed"}"#, vec!["session not saved"]),
            (
                r#"{"state":"saving","message":"No"}"#,
                vec!["session not saved"],
            ),
        ] {
            let tiles = |field: &str| header(&format!(r#"{{"state":"ready","{field}":{last}}}"#)).1;
            assert_eq!(tiles("last"), want, "{last}");
            assert_eq!(tiles("unsaved"), want, "{last}");
        }
    }

    /// The page says what became of the newest session, also when somebody
    /// plays already.
    #[test]
    fn a_page_with_music_keeps_the_last_session_and_says_that_nothing_is_saved() {
        let words = after(
            r#"{"state":"ready","live":true,"tracks":[{"name":"kick","peak":-9}],
                "last":{"state":"saved","directory":"a/b"}}"#,
        );
        assert!(!words.quiet);
        assert_eq!(words.fact, Some(Tone::Plain.say("nothing is saved")));
        assert_eq!(texts(&words), ["Last session saved: a/b"]);
    }

    #[test]
    fn a_tuner_that_failed_says_why_and_is_no_warning() {
        let tuner = |state: &str| {
            let line = format!(
                r#"{{"state":"ready","tuner":{{"state":"{state}","message":"No access"}}}}"#
            );
            after(&line).sentences
        };
        assert_eq!(tuner("failed"), [Tone::Quiet.say("No access")]);
        assert_eq!(tuner("starting"), []);
    }

    #[test]
    fn every_state_is_named() {
        let cases = [
            ("ready", "Ready", Some("record")),
            ("starting", "Starting", Some("stop")),
            ("recording", "Recording", Some("stop")),
            ("interrupted", "Interrupted", Some("stop")),
            ("stopping", "Stopping", None),
            ("unknown", "Unknown", None),
            ("rehearsing", "Unknown", None),
        ];
        for (state, name, action) in cases {
            let words = after(&in_state(state, ""));
            let got = (words.state.as_str(), words.action.as_deref());
            assert_eq!(got, (name, action), "{state}");
        }
    }

    #[test]
    fn a_studio_that_cannot_record_does_not_look_ready() {
        let words = |rest: &str| {
            let words = after(&format!(r#"{{"state":"ready"{rest}}}"#));
            assert_eq!(words.blocked, words.action.is_none());
            words.state
        };
        let ready = "Ready";
        let tracks = r#","tracks":[{"name":"kick"}]"#;
        let message = r#","message":"The mixer is off""#;
        assert_eq!(words(message), "Not ready");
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
                "The session's length was 1:23 at the last report"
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
}
