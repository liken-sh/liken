//! What the pages know. The loop of `control` collects it before each key and each line of
//! the screen. Nothing in the pages asks for more, so they never wait.

use std::borrow::Cow;
use std::collections::{BTreeMap, BTreeSet};
use std::sync::Arc;

use jiff::tz::TimeZone;
use recording::{Recorder, Recording, Song};

use crate::chords::{HeardChords, PlayedKey};
use crate::clock::ClockFacts;
use crate::inputs::{InputRow, Playback, SongSwitch};
use crate::keys::KeyPress;
use crate::player::{FilesClock, Said};
use crate::recorder::OnScreen;
use crate::time::{Span, Time, zone};

/// How old the levels can be that say something about now.
const LEVELS_CONTACT: Span = Span::seconds(1);

/// What is true at one moment, as far as `control` knows.
#[derive(Clone, Debug, Default)]
#[cfg_attr(
    test,
    derive(serde::Deserialize),
    serde(default, rename_all = "camelCase")
)]
pub struct Facts {
    pub now: Time,
    /// The zero of the times in a line.
    pub began: Time,
    /// It's missing when the Recorder doesn't exist.
    pub recorder: Option<Arc<Recorder>>,
    pub inputs: Vec<InputRow>,

    /// Every Song of the Recorder. `no_songs` means that there is no such kind in the
    /// cluster, or that nobody may read it.
    pub songs: Vec<Arc<Song>>,
    pub no_songs: bool,
    /// The sessions that a person can open ([`crate::songs::open_sessions`]).
    pub sessions: Vec<Arc<Recording>>,
    /// Where each track of a session has sound, by the uid of the session. A session is
    /// missing until somebody knows, and `no_sounds` says why when nobody can find it out.
    pub sounds: Arc<BTreeMap<String, BTreeMap<String, SoundSpan>>>,
    pub no_sounds: String,
    /// How many frames after its note a Sequencer sounds in the session that is open. It's 0
    /// when nobody knows.
    pub sound_delay: i64,
    /// The tracks of the inputs whose chords somebody hears, and the takes of the open song
    /// whose chords the chord finder is about to find.
    #[cfg_attr(test, serde(deserialize_with = "crate::replay::names"))]
    pub chord_tracks: BTreeSet<String>,
    #[cfg_attr(test, serde(deserialize_with = "crate::replay::names"))]
    pub hearing: BTreeSet<String>,

    pub room: SavedRoom,
    /// The rate of the inputs, and of a new song.
    pub sample_rate: i64,
    /// The claim of the archive that the player reads.
    pub mounted: String,

    /// The highest levels since the last time that they were here, and when they came.
    pub levels: Vec<Level>,
    pub levels_at: Time,
    /// The notes of the tuner in hertz, by the track.
    pub pitches: BTreeMap<String, f64>,

    /// The last line of the player, and when it came. It's missing without a connection,
    /// and `no_player` says why when that takes long.
    pub player: Option<Arc<Said>>,
    pub player_at: Time,
    pub no_player: String,

    /// Why a take of the open song isn't in its Song yet.
    pub unwritten: String,

    /// The name of each part of a song that somebody plays along to, by its key.
    pub parts: BTreeMap<u16, String>,
    /// The way in which people hear the song that they play along to. `splits` is true while
    /// the splitter has such a song.
    pub song: SongSwitch,
    pub splits: bool,
    /// Where people hear the layers of a song and the click.
    pub layers_at: Playback,

    /// What the Sequencers of the room follow.
    pub clock: ClockFacts,
    /// The notes of the keyboards in the last seconds. It's missing without a keyboard.
    pub played: Option<Vec<PlayedKey>>,
    /// What somebody hears on each input whose chords the Recorder wants. It's missing when
    /// it wants none.
    pub chords: Option<HeardChords>,

    /// `keyboard` counts the times that one was found.
    pub keyboard_lost: bool,
    pub keyboard: i64,

    /// No pad does what its key does.
    pub pads_lost: bool,
    /// The screen is black.
    pub dark: bool,

    /// The result of the space bar on the live view isn't there yet.
    pub pressing: bool,
}

/// The highest level of a track since the line before, in dBFS.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct Level {
    pub name: String,
    #[cfg_attr(test, serde(deserialize_with = "crate::replay::decibels"))]
    pub peak: f64,
}

/// From the first to the last second with sound in a track, in frames. The sound itself
/// begins at `heard`, somewhere in that first second.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct SoundSpan {
    pub from: i64,
    pub to: i64,
    pub heard: i64,
}

/// What is being saved.
#[derive(Clone, Debug, Default)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct SavedRoom {
    /// The state of the picture.
    pub state: RoomState,
    /// No session can start now.
    pub blocked: bool,
    /// The session on the screen.
    pub shown: Option<Arc<Recording>>,
    /// What the recorder of that session said last. It's missing when that is too old.
    pub saved: Option<SavedFiles>,
}

/// What the room does, as the picture says it.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(rename_all = "camelCase"))]
pub enum RoomState {
    Starting,
    Recording,
    #[default]
    #[cfg_attr(test, serde(other))]
    Other,
}

/// What the pages need of a line of the recorder.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
#[cfg_attr(
    test,
    derive(serde::Deserialize),
    serde(default, rename_all = "camelCase")
)]
pub struct SavedFiles {
    pub capturing: bool,
    pub sample_rate: i64,
    pub frames: i64,
    pub clock: Option<FilesClock>,
}

impl SavedRoom {
    /// The session that runs.
    pub fn active(&self) -> Option<&Recording> {
        self.shown.as_deref().filter(|shown| shown.active())
    }

    /// The session that saves the room for a Song, or will in a moment.
    pub fn keeps_for(&self, song: &str) -> Option<&Recording> {
        self.active()
            .filter(|shown| !shown.spec.song.is_empty() && shown.spec.song == song)
    }

    /// Whether a new session can start.
    pub fn is_free(&self) -> bool {
        !self.blocked && self.active().is_none()
    }

    /// The recorder's clock while it saves audio.
    pub fn clock(&self) -> Option<FilesClock> {
        let saved = self
            .saved
            .filter(|saved| saved.capturing && self.state == RoomState::Recording)?;
        saved.clock
    }
}

impl Facts {
    /// Returns the same facts for the moment of a key. Only a pad comes later than that.
    pub(crate) fn when(&self, k: &KeyPress) -> Cow<'_, Self> {
        if !k.pad {
            return Cow::Borrowed(self);
        }
        Cow::Owned(Self {
            now: k.when(self.now),
            ..self.clone()
        })
    }

    /// The round trip of the Recorder, and nothing when nobody has measured it.
    pub fn late(&self) -> Option<Span> {
        let layers = self.recorder.as_ref()?.spec.plays_layers()?;
        Span::read(&layers.round_trip).filter(|late| *late >= Span::ZERO)
    }

    /// Whether the Recorder records songs in layers.
    pub fn has_layers(&self) -> bool {
        self.asks_for_layers() && !self.no_songs
    }

    pub fn asks_for_layers(&self) -> bool {
        self.recorder
            .as_ref()
            .is_some_and(|recorder| recorder.spec.plays_layers().is_some())
    }

    /// Whether anybody measures the inputs now.
    pub fn levels_known(&self) -> bool {
        !self.levels.is_empty() && self.now - self.levels_at <= LEVELS_CONTACT
    }

    pub fn row(&self, name: &str) -> Option<&InputRow> {
        self.inputs.iter().find(|row| row.name == name)
    }

    /// The tracks of some rows, in the order of the rows.
    pub fn tracks_of_rows(&self, names: &[String]) -> Vec<String> {
        self.inputs
            .iter()
            .filter(|row| names.contains(&row.name))
            .flat_map(InputRow::names)
            .collect()
    }

    /// The rows that have any of the tracks.
    pub fn rows_of_tracks(&self, tracks: &[String]) -> Vec<String> {
        let has_any = |row: &&InputRow| tracks.iter().any(|track| row.has(track));
        self.inputs
            .iter()
            .filter(has_any)
            .map(|row| row.name.clone())
            .collect()
    }

    /// The name that a layer with these tracks gets, such as guitar, or guitar + vocal for a
    /// layer with both.
    pub fn input_of(&self, tracks: &[String]) -> String {
        let mut names: Vec<&str> = Vec::new();
        for track in tracks {
            let name = self
                .inputs
                .iter()
                .find(|row| row.has(track))
                .map_or(track, |row| &row.name);
            if !names.contains(&name.as_str()) {
                names.push(name);
            }
        }
        names.join(" + ")
    }

    /// The small print of a layer with these tracks. A track that the Studio doesn't have any
    /// more has no number.
    pub fn print_of(&self, tracks: &[String]) -> String {
        let all = || self.inputs.iter().flat_map(|row| &row.tracks);
        let found: Vec<_> = tracks
            .iter()
            .flat_map(|name| all().filter(move |track| track.name == *name))
            .collect();
        crate::inputs::print(&found)
    }

    pub fn is_backing(&self, track: &str) -> bool {
        self.inputs.iter().any(|row| row.backing && row.has(track))
    }

    /// Whether the chord finder hears any of the tracks.
    pub fn has_chord_track(&self, tracks: &[String]) -> bool {
        tracks.iter().any(|track| self.chord_tracks.contains(track))
    }

    /// The day of a moment as the page writes it.
    pub fn date(&self, at: Time) -> String {
        let zone = self
            .recorder
            .as_ref()
            .and_then(|recorder| zone(&recorder.spec.time_zone));
        at.day(&zone.unwrap_or(TimeZone::UTC))
    }

    /// The chords that somebody hears now, and none when the Recorder wants none.
    pub fn heard_chords(&self) -> &HeardChords {
        const NONE: &HeardChords = &HeardChords(Vec::new());
        self.chords.as_ref().unwrap_or(NONE)
    }
}
