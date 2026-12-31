//! One line of `GET /screen`, the full picture of a studio.
//!
//! `control` and this program are in one pod but can be of different
//! versions during an update. So a field that this program doesn't know is
//! ignored, a missing field means that there is nothing to say, and a state
//! that it doesn't know is [`State::Unknown`]. No line that is hard to read
//! can look like Ready.

use serde::{Deserialize, Deserializer};
use serde_json::error::Category;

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
    /// The `Sequencer`s that somebody listens to. Nobody knows what another one plays. An
    /// older `control` sends none.
    pub sequencers: Vec<Sequencer>,
    pub studio: String,
    /// Why the state is what it is, or a warning. It can come with any
    /// state.
    pub message: Option<String>,
    /// The session saves only silence.
    pub muted: bool,
    /// Nobody can press the space bar.
    pub no_keyboard: bool,
    /// A pad of the MIDI keyboard doesn't do what its key does.
    pub no_pads: bool,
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
    /// The page that is open. An older `control` never sends it, and the screen
    /// then shows the live view without its keys.
    #[serde(deserialize_with = "known")]
    pub page: Option<Page>,
}

/// The page that is open, with its rows and its keys.
#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Page {
    pub name: PageName,
    /// Absent on the live view.
    pub header: Option<Header>,
    /// Somebody plays a take now, after its count-in.
    #[serde(default)]
    pub taking: bool,
    #[serde(default)]
    pub rows: Vec<Row>,
    /// Only on the page of a song.
    pub chart: Option<Chart>,
    /// The number of a count-in or a lead-in.
    pub count: Option<Count>,
    /// Where the clock of the room is, while it runs. Only on the live view.
    #[serde(default, deserialize_with = "known")]
    pub clock: Option<Clock>,
    /// The tempo and the meter while the clock stands.
    pub tempo: Option<String>,
    /// The chord loop of that clock. Only on the live view.
    #[serde(default, deserialize_with = "known")]
    pub r#loop: Option<Loop>,
    /// Which pads do what the space bar does.
    pub pad: Option<String>,
    #[serde(default)]
    pub foot: Vec<Hint>,
    /// The list of all keys. While it is there, it has the place of the rows.
    pub help: Option<Vec<Hint>>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum PageName {
    Main,
    Songs,
    Song,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Header {
    pub state: String,
    pub fact: Option<String>,
    pub quiet: bool,
    /// What the space bar does.
    pub action: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Row {
    pub kind: RowKind,
    pub cap: Option<String>,
    pub name: String,
    pub print: Vec<String>,
    /// Keys in the small print that change this row.
    pub caps: Vec<String>,
    pub note: Option<String>,
    /// The tracks of the line whose sound the row shows.
    pub tracks: Vec<String>,
    /// The tracks with the sound of what a `Sequencer` plays. Without them, nobody knows
    /// where to hear it.
    pub plays_into: Vec<String>,
    /// The MIDI channel on which a `Sequencer` plays, from 1 to 16.
    pub channel: Option<u8>,
    /// What `GET /waves` calls the wave of the row.
    pub wave: Option<String>,
    /// Where the take that is being played begins, in seconds of the song.
    pub take_from: Option<f64>,
    pub lit: bool,
    pub muted: bool,
    pub soloed: bool,
    pub dim: bool,
    pub thrown_away: bool,
    /// Somebody just deleted this layer.
    pub deleted: bool,
    /// Somebody types the name, and `name` has the text so far.
    pub typing: bool,
}

impl Row {
    /// What the page says about a layer or a take that is gone.
    pub fn gone(&self) -> Option<&'static str> {
        match () {
            () if self.deleted => Some("deleted"),
            () if self.thrown_away => Some("thrown away"),
            () => None,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum RowKind {
    Input,
    Song,
    Session,
    Click,
    Layer,
    New,
    /// A program that plays an instrument on the clock of the room.
    Sequencer,
    /// A kind that this program doesn't know.
    #[default]
    #[serde(other)]
    Other,
}

/// The whole song, with its times in seconds from its start.
#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Chart {
    pub from: f64,
    pub to: f64,
    /// What is heard at the time of the line. It moves on while the song runs.
    pub position: f64,
    #[serde(default)]
    pub runs: bool,
    /// Where the next take begins.
    pub place: f64,
    #[serde(default)]
    pub places: Vec<Place>,
    pub bars: Option<Bars>,
    /// The chords of the song, in their order. Absent while nobody looks for any.
    #[serde(default)]
    pub chords: Vec<SongChord>,
    /// The frames of a second, for `GET /waves`.
    pub sample_rate: u32,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Place {
    pub at: f64,
    pub label: String,
}

/// A chord of the song, and the seconds at which it begins and ends.
#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct SongChord {
    pub at: f64,
    pub to: f64,
    /// Empty where something sounds whose chord nobody is sure of. The page then shows nothing.
    #[serde(default)]
    pub name: String,
}

/// A bar line, and the time from one to the next.
#[derive(Debug, Clone, Copy, PartialEq, Deserialize)]
pub struct Bars {
    pub at: f64,
    pub seconds: f64,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Count {
    pub number: u32,
    pub words: String,
    #[serde(default)]
    pub dim: bool,
}

/// Where the clock of the room is.
#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Clock {
    /// The tempo and the meter.
    pub tempo: String,
    /// The bar, or what the clock does.
    pub place: String,
    /// Absent while nobody knows it.
    pub beat: Option<u32>,
    /// The beats are counted for somebody who begins.
    #[serde(default)]
    pub count_in: bool,
}

/// The chord loop of the clock, or the chords of a song in its place.
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Loop {
    /// The chords of each bar, at most two. A bar without one isn't known yet.
    pub bars: Vec<Vec<String>>,
    /// The chord that plays, and the one that follows it.
    pub now: Option<ChordPlace>,
    pub next: Option<ChordPlace>,
    /// When the bar of `now` begins and ends, in the milliseconds of the line.
    pub from: Option<f64>,
    pub until: Option<f64>,
    /// These are the last chords of a song and the next one. A bar without one has nothing
    /// in it.
    pub heard: bool,
    /// Whose chords these are, when somebody could take them for the loop.
    pub name: Option<String>,
    /// Nobody plays the loop.
    pub off: bool,
    /// Somebody teaches it now.
    pub taught: bool,
    pub typing: Option<TypedBar>,
}

impl Loop {
    /// How much of the lit bar is over at this second, up to all of it.
    pub fn over(&self, now: f64) -> Option<f32> {
        let (from, until) = (self.from?, self.until?);
        let over = (now * 1000. - from) / (until - from);
        (until > from).then_some(over.clamp(0., 1.) as f32)
    }
}

/// A bar of the loop, and one of its chords. Both count from 1.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
pub struct ChordPlace {
    pub bar: usize,
    pub chord: usize,
}

/// The bar that somebody changes, with what they typed. It can be the one after the last bar.
#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct TypedBar {
    pub bar: usize,
    pub text: String,
}

/// Some keys and what they do.
#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Hint {
    pub keys: String,
    pub does: String,
    /// Which pads do the same.
    #[serde(default)]
    pub pad: Option<String>,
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
    /// The chord that somebody plays on it, in place of a pitch.
    #[serde(deserialize_with = "known")]
    pub chord: Option<Chord>,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Chord {
    pub name: String,
    /// It has ended, or isn't sure any more.
    #[serde(default)]
    pub over: bool,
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
    pub state: PlayAlongState,
    /// Why the song can't be split, when its state is `failed`.
    pub message: Option<String>,
    /// How much later than its tracks the song is heard, in seconds.
    pub delay: Option<f64>,
    /// In how many seconds the song is heard, at the time of the line. An older
    /// `control` never sends it, and one that began later than the song doesn't
    /// know it.
    pub left: Option<f64>,
    pub parts: Vec<PlayAlongPart>,
    pub heard: Option<Heard>,
    /// A recorder is saving what is heard.
    pub saved: bool,
    /// The letters of the parts do nothing now, because the clock of the room runs.
    pub rests: bool,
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
pub struct PlayAlongPart {
    pub name: String,
    pub key: String,
    /// Somebody turned it off.
    pub out: bool,
}

/// What happens to the song.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum PlayAlongState {
    Loading,
    Silent,
    /// It plays, and nobody hears it yet.
    Starting,
    Playing,
    /// The parts aren't ready in time.
    Late,
    /// People hear its tracks themselves, at once and with every part.
    Direct,
    Failed,
    /// A state that this program doesn't know. The screen then says nothing
    /// about it.
    #[default]
    Other,
}

impl<'de> Deserialize<'de> for PlayAlongState {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "loading" => Self::Loading,
            "silent" => Self::Silent,
            "starting" => Self::Starting,
            "playing" => Self::Playing,
            "late" => Self::Late,
            "direct" => Self::Direct,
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

impl Instrument {
    /// The parts that have a row.
    pub fn played(&self) -> Vec<&Part> {
        self.parts.iter().filter(|part| !part.idle).collect()
    }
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
    /// Nobody plays it, and the instrument has so many parts that it has no row.
    /// An older `control` never says it.
    pub idle: bool,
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

/// What a `Sequencer` plays. It has no notes while it rests, or is muted.
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Sequencer {
    pub name: String,
    pub drums: bool,
    pub plays: Channel,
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
/// contradicts itself, is an error, and the caller shows Unknown. The error is for
/// the log, so it quotes nothing: the line can have what somebody types.
pub fn read(text: &str) -> Result<Line, String> {
    // serde also reads an array as a struct, by the order of the fields.
    if !text.trim_start().starts_with('{') {
        return Err("the line isn't a JSON object".into());
    }
    let line: Line = serde_json::from_str(text).map_err(|error| {
        let what = match error.classify() {
            Category::Data => "a field has a wrong value",
            _ => "it isn't JSON",
        };
        format!("{what}, at column {} of {}", error.column(), text.len())
    })?;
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

    fn page(example: &str) -> Page {
        line(example).page.expect("the line has a page")
    }

    #[test]
    fn a_page_has_its_rows_and_its_keys() {
        let page = page(include_str!("../testdata/page-song-take-over.json"));
        assert_eq!((page.name, page.taking), (PageName::Song, true));
        let header = page.header.unwrap();
        assert_eq!(header.state, "Recording");
        assert_eq!(header.fact.as_deref(), Some("guitar 2, take 3"));
        assert_eq!(header.action.as_deref(), Some("stop"));
        let kinds: Vec<RowKind> = page.rows.iter().map(|row| row.kind).collect();
        assert_eq!(kinds, [RowKind::Click, RowKind::Layer, RowKind::Layer]);
        let played = &page.rows[2];
        assert_eq!((played.take_from, played.lit), (Some(24.0), true));
        assert_eq!(played.wave.as_deref(), Some("l2-7"));
        let chart = page.chart.unwrap();
        assert_eq!(
            (chart.position, chart.runs, chart.place),
            (27.9, true, 24.0)
        );
        assert_eq!(chart.bars.unwrap().seconds, 2.4);
        assert_eq!(chart.places[1].label, "chorus");
        assert_eq!(page.foot[0].keys, "backspace");
    }

    #[test]
    fn a_count_in_has_its_number_and_a_page_can_have_a_list_of_keys() {
        let count = page(include_str!("../testdata/page-song-count-in.json"));
        assert_eq!(count.count.unwrap().number, 4);
        assert!(!count.taking);
        let help = page(include_str!("../testdata/page-main-help.json"));
        let help = help.help.unwrap();
        assert_eq!((&*help[0].does, &help[0].pad), ("record the room", &None));
        let pads = page(include_str!("../testdata/page-main-help-pads.json"));
        assert_eq!(pads.help.unwrap()[0].pad.as_deref(), Some("pad 5"));
    }

    #[test]
    fn a_page_that_makes_no_sense_is_absent_and_the_line_still_counts() {
        for page in [
            "null",
            "5",
            "{}",
            r#"{"name":"mixdown"}"#,
            r#"{"name":"song","chart":{}}"#,
        ] {
            let read = line(&format!(r#"{{"state":"ready","page":{page}}}"#));
            assert_eq!((read.state, read.page), (State::Ready, None), "{page}");
        }
        let read = line(r#"{"state":"ready","page":{"name":"song","rows":[{"kind":"fader"}]}}"#);
        assert_eq!(read.page.unwrap().rows[0].kind, RowKind::Other);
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
        let backing = |rest: &str| {
            let text = format!(
                r#"{{"state":"ready","playAlong":{{"tracks":["phone-left","phone-right"]{rest}}}}}"#
            );
            line(&text).play_along.unwrap()
        };
        let playing = backing(
            r#","state":"playing","delay":6.5,"saved":true,"heard":{"left":-10.2,"right":null},
            "parts":[{"name":"vocals","key":"V","out":true},{"name":"bass","key":"B","out":false}]"#,
        );
        assert_eq!(playing.tracks, ["phone-left", "phone-right"]);
        assert_eq!(
            (playing.state, playing.delay),
            (PlayAlongState::Playing, Some(6.5))
        );
        let heard = playing.heard.unwrap();
        assert_eq!(heard.left, Some(-10.2));
        assert_eq!(heard.right, Some(f64::NEG_INFINITY), "silence");
        let parts: Vec<_> = playing.parts.iter().map(|p| (&*p.key, p.out)).collect();
        assert_eq!(parts, [("V", true), ("B", false)]);
        assert!(playing.saved);

        assert_eq!(backing("").heard, None, "nobody measured it");
        for (word, state) in [
            ("loading", PlayAlongState::Loading),
            ("silent", PlayAlongState::Silent),
            ("starting", PlayAlongState::Starting),
            ("late", PlayAlongState::Late),
            ("direct", PlayAlongState::Direct),
            ("failed", PlayAlongState::Failed),
            ("rewinding", PlayAlongState::Other),
        ] {
            assert_eq!(backing(&format!(r#","state":"{word}""#)).state, state);
        }
    }

    #[test]
    fn a_song_that_makes_no_sense_is_absent_and_the_line_still_counts() {
        for backing in [
            "null",
            "true",
            r#"{"tracks":"phone"}"#,
            r#"{"tracks":["phone"],"parts":["vocals"]}"#,
            r#"{"tracks":["phone"],"heard":{"left":"loud"}}"#,
            r#"{"tracks":["phone"],"state":4}"#,
        ] {
            let read = line(&format!(r#"{{"state":"ready","playAlong":{backing}}}"#));
            assert_eq!(
                (read.state, read.play_along),
                (State::Ready, None),
                "{backing}"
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
