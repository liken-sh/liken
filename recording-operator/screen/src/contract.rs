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
    /// The session saves only silence.
    pub muted: bool,
    /// Nobody can press the space bar.
    pub no_keyboard: bool,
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
    /// Only a `Recorder` with a tuner has it.
    #[serde(deserialize_with = "known")]
    pub tuner: Option<Tuner>,
    /// Only a `Recorder` that splits a song into its parts has it.
    #[serde(rename = "playAlong", deserialize_with = "known")]
    pub play_along: Option<PlayAlong>,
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
    /// What somebody plays on the channel, while it is one clear note.
    #[serde(deserialize_with = "pitch")]
    pub pitch: Option<Pitch>,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Pitch {
    /// The MIDI number of the nearest note.
    pub note: u8,
    /// How far the pitch is above that note.
    pub cents: f64,
    pub hertz: Option<f64>,
}

impl Pitch {
    /// The pitch in cents above the MIDI note 0. The cents of a line go only
    /// to the middle between two notes, so the hertz are better.
    pub fn above_zero(&self, tuner: Option<&Tuner>) -> f64 {
        let hertz = self.hertz.zip(tuner.and_then(|tuner| tuner.reference));
        let exact = hertz.map(|(hertz, a4)| 6900.0 + 1200.0 * (hertz / a4).log2());
        let named = f64::from(self.note) * 100.0 + self.cents;
        exact
            .filter(|exact| (exact - named).abs() < 100.0)
            .unwrap_or(named)
    }
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Tuner {
    pub state: String,
    /// The pitch of A4 in hertz.
    pub reference: Option<f64>,
    /// Why the tuner can't listen, when its state is `failed`.
    pub message: Option<String>,
}

/// A song from a backing track that plays without the parts that somebody
/// turned off.
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct PlayAlong {
    /// The tracks of the song as it comes in.
    pub tracks: Vec<String>,
    pub state: Song,
    /// Why the song can't be split, when its state is `failed`.
    pub message: Option<String>,
    /// How much later than its tracks the song is heard, in seconds.
    pub delay: Option<f64>,
    pub parts: Vec<SongPart>,
    pub heard: Option<Heard>,
    /// A recorder is saving what is heard.
    pub saved: bool,
}

/// What the player hears since the line before, in dBFS.
#[derive(Debug, Clone, Copy, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Heard {
    #[serde(deserialize_with = "peak")]
    pub left: Option<f64>,
    #[serde(deserialize_with = "peak")]
    pub right: Option<f64>,
}

/// A part of the song, such as its vocals.
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct SongPart {
    pub name: String,
    pub key: String,
    /// Somebody turned it off.
    pub out: bool,
}

/// What happens to the song.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Song {
    Loading,
    Silent,
    /// It plays, and nobody hears it yet.
    Starting,
    Playing,
    /// The parts aren't ready in time.
    Late,
    Failed,
    /// A state that this program doesn't know. The screen then says nothing
    /// about it.
    #[default]
    Other,
}

impl<'de> Deserialize<'de> for Song {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "loading" => Self::Loading,
            "silent" => Self::Silent,
            "starting" => Self::Starting,
            "playing" => Self::Playing,
            "late" => Self::Late,
            "failed" => Self::Failed,
            _ => Self::Other,
        })
    }
}

/// What of a line the program can understand. Nobody's audio depends on the
/// tuner or on a song's parts, so what is unreadable about them is absent and
/// the line still counts.
fn known<'de, T: serde::de::DeserializeOwned, D: Deserializer<'de>>(
    from: D,
) -> Result<Option<T>, D::Error> {
    let value = serde_json::Value::deserialize(from)?;
    Ok(serde_json::from_value(value).ok())
}

fn pitch<'de, D: Deserializer<'de>>(from: D) -> Result<Option<Pitch>, D::Error> {
    let pitch: Option<Pitch> = known(from)?;
    Ok(pitch.filter(|pitch| pitch.note < 128 && pitch.cents.abs() <= 100.))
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
            r#"{"state":"recording","now":1000,"session":{"free_seconds":135},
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
                "session":{"name":"a","seconds":7,"new_field":[1]},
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
    fn a_tuner_that_makes_no_sense_is_absent_and_the_line_still_counts() {
        for tuner in ["null", "5", r#"{"state":"failed","message":["No"]}"#] {
            let read = line(&format!(r#"{{"state":"ready","tuner":{tuner}}}"#));
            assert_eq!((read.state, read.tuner), (State::Ready, None), "{tuner}");
        }
    }

    #[test]
    fn a_line_has_the_song_and_its_parts() {
        let song = |rest: &str| {
            let text = format!(
                r#"{{"state":"ready","playAlong":{{"tracks":["phone-left","phone-right"]{rest}}}}}"#
            );
            line(&text).play_along.unwrap()
        };
        let playing = song(
            r#","state":"playing","delay":6.5,"saved":true,"heard":{"left":-10.2,"right":null},
            "parts":[{"name":"vocals","key":"V","out":true},{"name":"bass","key":"B","out":false}]"#,
        );
        assert_eq!(playing.tracks, ["phone-left", "phone-right"]);
        assert_eq!((playing.state, playing.delay), (Song::Playing, Some(6.5)));
        let heard = playing.heard.unwrap();
        assert_eq!(heard.left, Some(-10.2));
        assert_eq!(heard.right, Some(f64::NEG_INFINITY), "silence");
        let parts: Vec<_> = playing.parts.iter().map(|p| (&*p.key, p.out)).collect();
        assert_eq!(parts, [("V", true), ("B", false)]);
        assert!(playing.saved);

        assert_eq!(song("").heard, None, "nobody measured it");
        for (word, state) in [
            ("loading", Song::Loading),
            ("silent", Song::Silent),
            ("starting", Song::Starting),
            ("late", Song::Late),
            ("failed", Song::Failed),
            ("rewinding", Song::Other),
        ] {
            assert_eq!(song(&format!(r#","state":"{word}""#)).state, state);
        }
    }

    #[test]
    fn a_song_that_makes_no_sense_is_absent_and_the_line_still_counts() {
        for song in [
            "null",
            "true",
            r#"{"tracks":"phone"}"#,
            r#"{"tracks":["phone"],"parts":["vocals"]}"#,
            r#"{"tracks":["phone"],"heard":{"left":"loud"}}"#,
            r#"{"tracks":["phone"],"state":4}"#,
        ] {
            let read = line(&format!(r#"{{"state":"ready","playAlong":{song}}}"#));
            assert_eq!(
                (read.state, read.play_along),
                (State::Ready, None),
                "{song}"
            );
        }
    }

    #[test]
    fn a_pitch_that_makes_no_sense_is_absent() {
        let read = |pitch: &str| {
            let text = format!(r#"{{"state":"ready","tracks":[{{"name":"a","pitch":{pitch}}}]}}"#);
            line(&text).tracks.remove(0).pitch
        };
        let pitch = |note, cents| {
            let hertz = None;
            Some(Pitch { note, cents, hertz })
        };
        assert_eq!(read(r#"{"note":70,"cents":-12.4}"#), pitch(70, -12.4));
        for nonsense in [
            "null",
            r#""E2""#,
            r#"{"note":70}"#,
            r#"{"note":128,"cents":0}"#,
            r#"{"note":-3,"cents":0}"#,
            r#"{"note":1e300,"cents":0}"#,
            r#"{"note":70,"cents":-1e300}"#,
        ] {
            assert_eq!(read(nonsense), None, "{nonsense}");
        }
    }

    #[test]
    fn the_hertz_are_better_than_the_cents_when_they_make_sense() {
        let tuner = |reference| Tuner {
            reference,
            ..Tuner::default()
        };
        for (hertz, reference, want) in [
            (None, Some(440.0), 6950.0),
            (Some(455.0), None, 6950.0),
            (Some(455.0), Some(440.0), 6958.0),
            (Some(455.0), Some(442.0), 6950.0),
            (Some(0.0), Some(440.0), 6950.0),
            (Some(-3.0), Some(440.0), 6950.0),
        ] {
            let (note, cents) = (69, 50.0);
            let pitch = Pitch { note, cents, hertz };
            let got = pitch.above_zero(Some(&tuner(reference))).round();
            assert_eq!(got, want, "{hertz:?} at {reference:?}");
        }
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
