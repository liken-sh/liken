//! The session file, which the operator writes and both commands read.

use std::collections::BTreeSet;
use std::fmt;
use std::path::{Component, Path};

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::samples::SAMPLE_BYTES;

/// What to record, and what to write about it. README.md describes each
/// field, and testdata/session.json is a complete example.
#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Session {
    pub uid: String,
    pub name: String,
    pub studio: String,
    pub directory: String,
    pub tracks: Vec<Track>,
    pub wiring: Wiring,
    #[serde(default)]
    pub groups: Vec<Group>,
    #[serde(default)]
    pub markers: Vec<Marker>,
    /// Whose notes to save.
    #[serde(default)]
    pub instruments: Vec<Instrument>,
    /// Whether the gap log says where the first frame is on PipeWire's clock.
    /// Another session with `align_to` needs that.
    #[serde(default)]
    pub log_clock: bool,
    /// The PipeWire node to record, in place of the one in `PIPEWIRE_NODE`.
    /// A program makes this one, so it can come and go.
    #[serde(default)]
    pub node: Option<String>,
    /// The uid of a session in the same outbox whose first frame is the first
    /// frame of these files too.
    #[serde(default)]
    pub align_to: Option<String>,
    /// The space in the outbox that is for that session. The recorder writes
    /// nothing while less is free.
    #[serde(default)]
    pub keep_free: Option<KeepFree>,
    /// The name of the model that split the song into these tracks.
    #[serde(default)]
    pub model: Option<String>,
    /// Which parts of the song nobody heard, from each time on.
    #[serde(default)]
    pub without: Vec<Without>,
}

/// The space for some audio at the sample rate of the session.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct KeepFree {
    pub tracks: u32,
    pub seconds: u32,
}

impl KeepFree {
    pub fn bytes(self, sample_rate: u32) -> u64 {
        u64::from(self.tracks) * u64::from(self.seconds) * u64::from(sample_rate) * SAMPLE_BYTES
    }
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Without {
    pub time: Timestamp,
    pub parts: Vec<String>,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Track {
    pub name: String,
    /// Counts from 1, in the order of the interface's capture stream.
    pub channel: u32,
}

impl Track {
    pub fn file_name(&self) -> String {
        format!("{}.wav", self.name)
    }
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Wiring {
    pub source: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mixer: Option<String>,
    pub channels: Vec<Channel>,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Channel {
    pub number: u32,
    pub name: String,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Group {
    pub name: String,
    pub members: Vec<String>,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Marker {
    pub time: Timestamp,
    pub label: String,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Instrument {
    pub name: String,
    /// The tracks that have its sound.
    pub returns: Vec<String>,
    pub ports: Vec<Port>,
    /// What each channel played at the start of the session. Absent when
    /// nobody knows.
    #[serde(default)]
    pub parts: Vec<Part>,
}

impl Instrument {
    pub fn file_name(&self) -> String {
        format!("{}.mid", self.name)
    }

    /// The name of one of its ports in the log of the notes.
    pub fn port_id(&self, port: &Port) -> String {
        format!("{}/{}", self.name, port.name)
    }
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Port {
    pub name: String,
    pub role: Role,
    /// The environment variable with the path of the port's device.
    pub device: String,
}

#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Role {
    /// Somebody plays the instrument from here.
    PlayedFrom,
    /// The instrument sends its own changes here.
    Out,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Part {
    pub number: u32,
    /// The MIDI channel, from 1. Absent when the part receives nothing.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub channel: Option<u8>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub patch: Option<String>,
}

/// Why a session file can't be used. No retry can fix it.
#[derive(Debug, PartialEq)]
pub struct Invalid(String);

impl std::error::Error for Invalid {}

impl fmt::Display for Invalid {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl Session {
    pub fn parse(json: &[u8]) -> Result<Self, Invalid> {
        let session: Self =
            serde_json::from_slice(json).map_err(|error| Invalid(error.to_string()))?;
        session.validate()?;
        Ok(session)
    }

    /// The operator checks these values too. They become paths, so the
    /// recorder doesn't rely on that.
    fn validate(&self) -> Result<(), Invalid> {
        if !is_label(&self.uid.to_ascii_lowercase()) {
            return Err(Invalid(format!("uid: got {:?}, want a UID", self.uid)));
        }
        if self.node.as_ref().is_some_and(String::is_empty) {
            return Err(Invalid("node: got \"\", want the name of a node".into()));
        }
        if let Some(other) = &self.align_to
            && (!is_label(&other.to_ascii_lowercase()) || *other == self.uid)
        {
            return Err(Invalid(format!(
                "alignTo: got {other:?}, want the UID of another session"
            )));
        }
        let directory = Path::new(&self.directory);
        let plain = directory.components().all(|part| match part {
            Component::Normal(name) => !name.as_encoded_bytes().starts_with(b"."),
            _ => false,
        });
        if self.directory.is_empty() || !plain {
            return Err(Invalid(format!(
                "directory: got {:?}, want a relative path in which no part starts with a dot",
                self.directory
            )));
        }
        if self.tracks.is_empty() {
            return Err(Invalid("tracks: got none, want at least one".into()));
        }
        let mut names = BTreeSet::new();
        for (index, track) in self.tracks.iter().enumerate() {
            if !is_label(&track.name) {
                return Err(Invalid(format!(
                    "tracks[{index}].name: got {:?}, want at most 63 lowercase letters, digits, and hyphens, with a letter or digit at each end",
                    track.name
                )));
            }
            if !names.insert(&track.name) {
                return Err(Invalid(format!(
                    "tracks[{index}].name: {:?} is already the name of another track",
                    track.name
                )));
            }
            if track.channel == 0 {
                return Err(Invalid(format!(
                    "tracks[{index}].channel: got 0, want 1 or more, because channels count from 1"
                )));
            }
        }
        self.validate_instruments()
    }

    fn validate_instruments(&self) -> Result<(), Invalid> {
        let mut names = BTreeSet::new();
        for (index, instrument) in self.instruments.iter().enumerate() {
            let field = format!("instruments[{index}]");
            if !is_label(&instrument.name) || !names.insert(&instrument.name) {
                return Err(Invalid(format!(
                    "{field}.name: got {:?}, want a DNS label that no other instrument has",
                    instrument.name
                )));
            }
            let mut ports = BTreeSet::new();
            for port in &instrument.ports {
                if !is_label(&port.name) || !ports.insert(&port.name) {
                    return Err(Invalid(format!(
                        "{field}.ports: got the name {:?}, want a DNS label that no other port of the instrument has",
                        port.name
                    )));
                }
            }
            let channels = instrument.parts.iter().filter_map(|part| part.channel);
            if let Some(channel) = channels.into_iter().find(|c| !(1..=16).contains(c)) {
                return Err(Invalid(format!(
                    "{field}.parts: got the channel {channel}, want 1 to 16"
                )));
            }
        }
        Ok(())
    }
}

/// Whether the text is a DNS label (RFC 1123), which holds no path
/// separator and no dot.
fn is_label(text: &str) -> bool {
    let inner = |c: u8| c.is_ascii_lowercase() || c.is_ascii_digit() || c == b'-';
    (1..=63).contains(&text.len())
        && text.bytes().all(inner)
        && !text.starts_with('-')
        && !text.ends_with('-')
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use serde_json::{Value, json};

    pub const EXAMPLE: &[u8] = include_bytes!("../testdata/session.json");
    pub const OF_A_SONG: &[u8] = include_bytes!("../testdata/session-play-along.json");
    pub const WITH_INSTRUMENTS: &[u8] = include_bytes!("../testdata/session-instruments.json");

    /// The example with one value replaced. The path is a JSON pointer.
    fn with(pointer: &str, value: Value) -> Result<Session, Invalid> {
        let mut session: Value = serde_json::from_slice(EXAMPLE).unwrap();
        *session.pointer_mut(pointer).unwrap() = value;
        Session::parse(&serde_json::to_vec(&session).unwrap())
    }

    #[test]
    fn the_example_is_valid() {
        let session = Session::parse(EXAMPLE).unwrap();
        let files: Vec<String> = session.tracks.iter().map(Track::file_name).collect();
        assert_eq!(
            files,
            [
                "kick.wav",
                "overhead-left.wav",
                "overhead-right.wav",
                "vocal.wav"
            ]
        );
    }

    #[test]
    fn the_example_with_instruments_is_the_other_one_with_more() {
        let session = Session::parse(WITH_INSTRUMENTS).unwrap();
        let synth = &session.instruments[0];
        assert_eq!(synth.file_name(), "synth.mid");
        assert_eq!(synth.port_id(&synth.ports[0]), "synth/keys");
        assert_eq!(synth.ports[1].role, Role::Out);
        let without = Session {
            instruments: Vec::new(),
            ..session
        };
        assert_eq!(without, Session::parse(EXAMPLE).unwrap());
    }

    #[test]
    fn the_example_of_a_song_belongs_to_the_first_example() {
        let session = Session::parse(EXAMPLE).unwrap();
        let song = Session::parse(OF_A_SONG).unwrap();
        assert_eq!(song.align_to.as_ref(), Some(&session.uid));
        assert_eq!(song.uid, format!("{}-play-along", session.uid));
        assert_eq!(song.directory, format!("{}/play-along", session.directory));
        assert_eq!(song.node.as_deref(), Some("liken.play-along"));
        assert_eq!(song.keep_free.unwrap().bytes(48_000), 2_073_600_000);
        assert_eq!(song.without[1].parts, ["vocals", "guitar"]);
    }

    #[test]
    fn the_file_of_a_session_with_a_song_asks_for_the_clock() {
        let mut file: Value = serde_json::from_slice(EXAMPLE).unwrap();
        assert!(!Session::parse(EXAMPLE).unwrap().log_clock);
        file["logClock"] = json!(true);
        assert!(
            Session::parse(file.to_string().as_bytes())
                .unwrap()
                .log_clock
        );
    }

    #[test]
    fn a_song_without_a_node_or_a_session_of_its_own_is_refused() {
        let uid = serde_json::from_slice::<Value>(OF_A_SONG).unwrap()["uid"].clone();
        for (field, value) in [
            ("node", json!("")),
            ("alignTo", json!("../6f1c8a52")),
            ("alignTo", uid),
        ] {
            let mut song: Value = serde_json::from_slice(OF_A_SONG).unwrap();
            song[field] = value.clone();
            let error = Session::parse(&serde_json::to_vec(&song).unwrap()).unwrap_err();
            assert!(
                error.to_string().starts_with(field),
                "{field} = {value}: got {error}"
            );
        }
    }

    #[test]
    fn a_wrong_instrument_is_refused() {
        for (pointer, value) in [
            ("/instruments/0/name", json!("../synth")),
            ("/instruments/0/ports/0/name", json!("a/b")),
            ("/instruments/0/ports/0/name", json!("panel")),
            ("/instruments/0/parts/0/channel", json!(0)),
            ("/instruments/0/parts/0/channel", json!(17)),
        ] {
            let mut session: Value = serde_json::from_slice(WITH_INSTRUMENTS).unwrap();
            *session.pointer_mut(pointer).unwrap() = value.clone();
            let error = Session::parse(&serde_json::to_vec(&session).unwrap()).unwrap_err();
            assert!(
                error.to_string().starts_with("instruments[0]."),
                "{pointer} = {value}: got {error}"
            );
        }
    }

    #[test]
    fn a_name_or_a_path_that_could_leave_the_session_is_refused() {
        let long = "a".repeat(64);
        for (pointer, value) in [
            ("/tracks/0/name", json!("../kick")),
            ("/tracks/0/name", json!("a/b")),
            ("/tracks/0/name", json!(".kick")),
            ("/tracks/0/name", json!("kick.wav")),
            ("/tracks/0/name", json!("Kick")),
            ("/tracks/0/name", json!("kick-")),
            ("/tracks/0/name", json!("")),
            ("/tracks/0/name", json!(long)),
            ("/tracks/0/name", json!("vocal")),
            ("/tracks/0/channel", json!(0)),
            ("/tracks", json!([])),
            ("/uid", json!("..")),
            ("/uid", json!("")),
            ("/directory", json!("")),
            ("/directory", json!("/practice-room")),
            ("/directory", json!("practice-room/../../etc")),
            ("/directory", json!("practice-room/.hidden")),
        ] {
            let Err(Invalid(message)) = with(pointer, value.clone()) else {
                panic!("{pointer} = {value} was accepted");
            };
            let field = pointer.split('/').nth(1).unwrap();
            assert!(
                message.starts_with(field),
                "{pointer} = {value}: got {message:?}"
            );
        }
    }

    #[test]
    fn a_field_that_the_recorder_does_not_know_is_refused() {
        let error = with("/wiring", json!({"source": "s", "channels": [], "rate": 1})).unwrap_err();
        assert!(
            error.to_string().starts_with("unknown field `rate`"),
            "got {error}"
        );
    }
}
