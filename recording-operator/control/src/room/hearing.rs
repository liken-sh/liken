//! What the recorder of the session on the screen says, and what follows from it.

use std::collections::BTreeMap;

use jiff::Timestamp;
use serde::Deserialize;

use super::loudness::{Loudness, tenth};
use crate::numbers::real;
use crate::time::{Span, Time};

/// The recorder sends a state each second while it saves audio, and at least every 10 seconds
/// otherwise. An older state isn't news any more.
const CAPTURING_CONTACT: Span = Span::seconds(5);
const IDLE_CONTACT: Span = Span::seconds(12);

/// The age at which a level says nothing about now. The recorder sends one every 50 ms.
pub const LEVELS_CONTACT: Span = Span::seconds(1);

/// How much audio the outbox has room for when it's nearly full. That ends at `ENOUGH_SPACE`,
/// so that a file that comes and goes near the limit doesn't change the page each time.
const LOW_SPACE: Span = Span::minutes(60);
const ENOUGH_SPACE: Span = Span::minutes(70);

/// How long the recorder has to go without a warning about the disk until it's over.
const SLOW_OVER: Span = Span::seconds(30);

/// The size of a sample of 24 bits.
const BYTES_PER_SAMPLE: i64 = 3;

/// One line of the recorder's `GET /state`. Its README is the contract.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct RecorderState {
    pub capturing: bool,
    pub reason: String,
    /// Why nothing is captured. While something is, it's a warning that the disk is falling
    /// behind.
    pub message: String,
    pub started_at: Option<Timestamp>,
    pub frames: i64,
    pub sample_rate: i64,
    pub gaps: i64,
    pub outbox_free_bytes: Option<i64>,
    /// It's absent until the recorder has saved audio.
    pub clock: Option<FilesClock>,
    /// The instruments of the session file by their names.
    pub notes: BTreeMap<String, NoteState>,
}

/// Which frame of the files belongs to a moment of the interface.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct FilesClock {
    pub id: u32,
    pub cookie: u32,
    pub position: i64,
    pub nanoseconds: i64,
    pub frame: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct NoteState {
    pub capturing: bool,
}

impl RecorderState {
    /// Says whether the recorder has saved audio.
    pub fn has_audio(&self) -> bool {
        self.started_at.is_some() || self.frames > 0
    }

    /// The seconds of audio, rounded to what the screen shows.
    pub fn length(&self) -> f64 {
        if self.sample_rate <= 0 {
            return 0.0;
        }
        tenth(real(self.frames) / real(self.sample_rate))
    }

    /// Returns how much more audio the outbox has space for.
    pub fn room(&self, tracks: usize) -> Option<Span> {
        let tracks = i64::try_from(tracks).unwrap_or(i64::MAX);
        let each = tracks
            .saturating_mul(self.sample_rate)
            .saturating_mul(BYTES_PER_SAMPLE);
        let free = self.outbox_free_bytes.filter(|_| each > 0)?;
        Some(Span::seconds(free / each))
    }
}

/// What a person should hear about the outbox of a session that still records. The numbers
/// behind both change each second, so the texts keep the ones of the moment when the warning
/// started.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct OutboxWarnings {
    /// The outbox is nearly full.
    pub low: bool,
    /// The recorder's message about a disk that falls behind.
    pub slow: String,
    slow_at: Time,
}

impl OutboxWarnings {
    /// Follows the recorder's next state.
    pub fn hear(&mut self, next: &RecorderState, tracks: usize, now: Time) {
        if let Some(room) = next.room(tracks) {
            self.low = room < ENOUGH_SPACE && (self.low || room < LOW_SPACE);
        }
        if next.capturing && !next.message.is_empty() {
            self.slow_at = now;
            if self.slow.is_empty() {
                self.slow.clone_from(&next.message);
            }
        } else if now - self.slow_at >= SLOW_OVER {
            self.slow.clear();
        }
    }
}

/// What the recorder of the shown session said, and when.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Hearing {
    /// When control started to listen to this recorder.
    pub since: Time,
    pub state: Option<RecorderState>,
    pub state_at: Time,
    /// A connection that had a state ended, and no other one came yet.
    pub lost: bool,
    /// The levels of the tracks since the last line.
    pub peaks: Vec<f64>,
    pub rms: Vec<f64>,
    pub peaks_at: Time,
    pub warnings: OutboxWarnings,
}

impl Hearing {
    /// Takes a line of the recorder.
    pub fn hear(&mut self, state: RecorderState, tracks: usize, now: Time) {
        self.warnings.hear(&state, tracks, now);
        (self.state, self.state_at, self.lost) = (Some(state), now, false);
    }

    /// Forgets what the recorder said, because its connection ended. A recorder that was killed
    /// can't say that it stopped saving. It returns whether that is news.
    pub fn lose(&mut self) -> bool {
        let had = self.state.take().is_some();
        self.lost |= had;
        had
    }

    /// Takes the levels for the next line.
    pub fn measure(&mut self, levels: &Loudness) {
        self.peaks = levels.peaks().iter().copied().map(tenth).collect();
        self.rms = (0..self.peaks.len())
            .filter_map(|track| levels.rms(track))
            .collect();
    }

    /// Returns the recorder's state, unless the last one is too old to say anything about now.
    pub fn current(&self, now: Time) -> Option<&RecorderState> {
        let state = self.state.as_ref()?;
        let limit = if state.capturing {
            CAPTURING_CONTACT
        } else {
            IDLE_CONTACT
        };
        (now - self.state_at <= limit).then_some(state)
    }

    /// Says whether the recorder of a session sends levels. It measures what it saves, which is
    /// better than what the mixer says.
    pub fn measures(&self, now: Time) -> bool {
        !self.peaks.is_empty() && now - self.peaks_at <= LEVELS_CONTACT
    }
}
