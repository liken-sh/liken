//! One line of `GET /screen`, the full picture of a studio.
//!
//! `control` and this program are in one pod but can be of different
//! versions during an update. So a field that this program doesn't know is
//! ignored, a missing field means that there is nothing to say, and a state
//! that it doesn't know is [`State::Unknown`]. No line that is hard to read
//! can look like Ready.

use serde::{Deserialize, Deserializer};

/// What the studio is doing.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum State {
    Ready,
    Starting,
    Recording,
    Interrupted,
    Stopping,
    #[default]
    Unknown,
}

impl<'de> Deserialize<'de> for State {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "ready" => Self::Ready,
            "starting" => Self::Starting,
            "recording" => Self::Recording,
            "interrupted" => Self::Interrupted,
            "stopping" => Self::Stopping,
            _ => Self::Unknown,
        })
    }
}

/// One line of the stream.
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Line {
    pub state: State,
    /// Milliseconds on the monotonic clock that also dates the notes.
    pub now: Option<f64>,
    pub live: bool,
    pub instruments: Vec<Instrument>,
    pub studio: String,
    /// Why the state is what it is, or a warning. It can come with any
    /// state.
    pub message: Option<String>,
    /// Asks for a black screen. An older `control` never sends it, and the
    /// screen then stays lit.
    pub dark: bool,
    /// The active session.
    pub session: Option<Session>,
    pub tracks: Vec<Track>,
    /// The newest session that is over.
    pub last: Option<Last>,
    /// An older session that isn't in the archive because of a fault. An
    /// older `control` never sends it.
    pub unsaved: Option<Last>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Session {
    /// The name of the `Recording`.
    pub name: String,
    /// The length of the session so far.
    pub seconds: f64,
    /// How many times audio was lost.
    pub gaps: u64,
    pub markers: u64,
    pub free_seconds: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Track {
    pub name: String,
    /// The highest level since the line before, in dBFS. A track has none
    /// when nothing is being measured.
    #[serde(default, deserialize_with = "peak")]
    pub peak: Option<f64>,
    pub rms: Option<f64>,
    pub number: Option<u32>,
}

// An explicit null is digital silence. Only a missing field
// means nobody measured the input.
fn peak<'de, D: Deserializer<'de>>(from: D) -> Result<Option<f64>, D::Error> {
    Ok(Some(
        Option::<f64>::deserialize(from)?.unwrap_or(f64::NEG_INFINITY),
    ))
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Instrument {
    pub name: String,
    pub tracks: Vec<String>,
    pub selection: Option<String>,
    pub bank: Option<String>,
    pub played_from: Vec<String>,
    pub connected: Option<bool>,
    /// The recorder is saving this instrument's notes now. Older versions
    /// of control give no assurance, so a missing field means false.
    pub saving: bool,
    pub parts: Vec<Part>,
    pub channels: Vec<Channel>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Part {
    pub number: u8,
    pub channel: u8,
    pub patch: String,
    pub bank: String,
    pub level: u8,
    pub pan: i8,
    pub drums: bool,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Channel {
    pub channel: u8,
    /// Key, velocity, press and release in milliseconds. A held key has no release.
    pub notes: Vec<(u8, u8, f64, Option<f64>)>,
    pub controllers: std::collections::BTreeMap<u8, u8>,
    pub bend: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Last {
    pub state: LastState,
    /// The session's directory in the archive.
    pub directory: Option<String>,
    /// Why the session isn't in the archive.
    pub message: Option<String>,
}

impl Last {
    /// Whether a fault keeps the session out of the archive. One that is
    /// being saved without a fault has no message.
    pub fn in_trouble(&self) -> bool {
        match self.state {
            LastState::Failed => true,
            LastState::Saving => self.message.is_some(),
            LastState::Saved | LastState::Empty | LastState::Other => false,
        }
    }
}

/// What happened to the audio of a session that is over.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum LastState {
    Saving,
    Saved,
    /// Only a person can save it.
    Failed,
    /// The session has no audio.
    Empty,
    /// A state that this program doesn't know. The screen then says
    /// nothing about the session.
    #[default]
    Other,
}

impl<'de> Deserialize<'de> for LastState {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "saving" => Self::Saving,
            "saved" => Self::Saved,
            "failed" => Self::Failed,
            "empty" => Self::Empty,
            _ => Self::Other,
        })
    }
}

/// Reads one line. A line that isn't a JSON object of this shape, or that
/// contradicts itself, is an error, and the caller shows Unknown.
pub fn read(line: &str) -> Result<Line, String> {
    // serde also reads an array as a struct, by the order of the fields.
    if !line.trim_start().starts_with('{') {
        return Err("the line isn't a JSON object".into());
    }
    let line: Line = serde_json::from_str(line).map_err(|error| error.to_string())?;
    match (line.state, &line.session) {
        (State::Ready, Some(_)) => Err("a ready line has a session".into()),
        (State::Recording, None) => Err("a recording line has no session".into()),
        _ => Ok(line),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn line(text: &str) -> Line {
        read(text).expect("the line parses")
    }

    #[test]
    fn every_state_has_its_word() {
        let cases = [
            ("ready", State::Ready),
            ("starting", State::Starting),
            ("interrupted", State::Interrupted),
            ("stopping", State::Stopping),
            ("unknown", State::Unknown),
            ("rehearsing", State::Unknown),
        ];
        for (word, state) in cases {
            assert_eq!(line(&format!(r#"{{"state":"{word}"}}"#)).state, state);
        }
    }

    #[test]
    fn a_line_without_a_state_is_unknown() {
        assert_eq!(line("{}").state, State::Unknown);
    }

    #[test]
    fn a_recording_line_has_the_session_and_the_levels() {
        let read = line(
            r#"{"state":"recording","studio":"practice-room",
                "session":{"name":"practice-1","seconds":83.4,"gaps":2},
                "tracks":[{"name":"kick","peak":-12.5},{"name":"vocal"}]}"#,
        );

        assert_eq!(read.studio, "practice-room");
        assert_eq!(
            read.session,
            Some(Session {
                name: "practice-1".into(),
                seconds: 83.4,
                gaps: 2,
                ..Session::default()
            })
        );
        assert_eq!(read.tracks[0].peak, Some(-12.5));
        assert_eq!(read.tracks[1].peak, None);
    }

    #[test]
    fn a_line_has_the_mixer_and_the_instrument() {
        let read = line(
            r#"{"state":"recording","now":1000,"session":{"markers":2,"free_seconds":135},
            "tracks":[{"name":"synth","number":8,"rms":-20}],
            "instruments":[{"name":"synth","playedFrom":["keys"],"parts":[{"channel":1,"pan":-15}],
            "channels":[{"channel":1,"notes":[[60,88,950,null]],"controllers":{"1":40}}]}]}"#,
        );
        assert_eq!(read.session.unwrap().free_seconds, Some(135.0));
        assert_eq!(read.tracks[0].number, Some(8));
        let synth = &read.instruments[0];
        assert_eq!(synth.played_from, ["keys"]);
        assert_eq!(synth.parts[0].pan, -15);
        assert_eq!(synth.channels[0].notes[0], (60, 88, 950.0, None));
        assert_eq!(synth.channels[0].controllers[&1], 40);
    }

    #[test]
    fn fields_of_a_newer_control_are_ignored() {
        let read = line(
            r#"{"state":"stopping","tempo":120,
                "session":{"name":"a","seconds":7,"new_markers":[1]},
                "tracks":[{"name":"kick","color":"blue"}],
                "last":{"state":"saved","files":4}}"#,
        );

        assert_eq!(read.state, State::Stopping);
        assert_eq!(read.session.unwrap().seconds, 7.0);
        assert_eq!(read.last.unwrap().state, LastState::Saved);
    }

    #[test]
    fn a_null_is_the_same_as_an_absent_field() {
        let read = line(r#"{"state":"ready","message":null,"session":null,"last":null}"#);
        assert_eq!((read.message, read.session, read.last), (None, None, None));
    }

    #[test]
    fn a_state_of_the_last_session_that_is_not_known_is_other() {
        let read = line(r#"{"state":"ready","last":{"state":"mixing"}}"#);
        assert_eq!(read.last.unwrap().state, LastState::Other);
    }

    #[test]
    fn a_line_that_is_not_an_object_is_an_error() {
        assert!(read("ready").is_err());
        assert!(read(r#"["ready","practice-room",null,null,[],null]"#).is_err());
        assert!(read(r#"{"state":"recording","tracks":"#).is_err());
    }

    #[test]
    fn a_line_that_contradicts_itself_is_an_error() {
        assert!(read(r#"{"state":"ready","session":{"name":"a","seconds":83}}"#).is_err());
        assert!(read(r#"{"state":"recording"}"#).is_err());
    }
}
