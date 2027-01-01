//! The clock of a Recorder, which lets somebody start a `MidiClock` that has the speed
//! of an audio interface.

use serde::{Deserialize, Serialize};

use crate::Unknown;
use crate::json::{is_zero, number};

/// What a person and the keys want from the clock. No field is required. The keys
/// write all but `name` and `playback`, with a field manager of their own, so those stay
/// behind alone when somebody takes `clock` out of the manifest that they applied.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Clock {
    /// The name of a `MidiClock`.
    #[serde(skip_serializing_if = "is_zero")]
    pub name: String,
    /// An entry of the Studio's `playback`, whose interface gives the clock its speed.
    #[serde(skip_serializing_if = "is_zero")]
    pub playback: String,
    #[serde(flatten)]
    pub tempo: Tempo,
    /// The chords that the Sequencers follow.
    #[serde(rename = "loop", skip_serializing_if = "is_zero")]
    pub chord_loop: Option<Loop>,
    /// An RFC 3339 time. The clock starts when it's new and close to the present, and
    /// stops when somebody takes it away.
    #[serde(skip_serializing_if = "is_zero")]
    pub start_at: String,
    /// Stops the clock without waiting for the end of the bar.
    #[serde(skip_serializing_if = "is_zero")]
    pub stop_immediately: bool,
    /// The names of Sequencers in the order of their rows on the page. The others come
    /// after them, by their names.
    #[serde(skip_serializing_if = "is_zero")]
    pub sequencers: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// How fast a clock goes, and in which meter.
#[derive(Clone, Copy, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Tempo {
    /// It counts the beats of the meter, so eighths in 6/8.
    #[serde(skip_serializing_if = "is_zero", serialize_with = "number")]
    pub beats_per_minute: f64,
    #[serde(skip_serializing_if = "is_zero")]
    pub beats: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub unit: i64,
}

/// What a clock plays for which nobody chose anything.
pub const USUAL_TEMPO: Tempo = Tempo {
    beats_per_minute: 100.0,
    beats: 4,
    unit: 4,
};

impl Tempo {
    /// Returns the tempo with the values of another one for what is missing.
    pub fn or(self, other: Self) -> Self {
        fn or<T: Default + PartialEq>(value: T, other: T) -> T {
            if is_zero(&value) { other } else { value }
        }
        Self {
            beats_per_minute: or(self.beats_per_minute, other.beats_per_minute),
            beats: or(self.beats, other.beats),
            unit: or(self.unit, other.unit),
        }
    }
}

/// A chord loop that goes around while the clock runs, so that every Sequencer knows the
/// chord of now and the next one.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Loop {
    /// The chords of each bar: one, two with a space between them, or none when the
    /// chord before goes on.
    #[serde(skip_serializing_if = "is_zero")]
    pub bars: Vec<String>,
    /// Which bar is the first one. Without it, and for any other start of the clock,
    /// that's bar 1.
    #[serde(skip_serializing_if = "is_zero")]
    pub begins: Option<LoopBegin>,
    /// It's there while somebody teaches the loop. `bars` stays as it was until then.
    #[serde(skip_serializing_if = "is_zero")]
    pub learn: Option<Learn>,
    /// It's there while the clock waits for somebody to play the loop.
    #[serde(skip_serializing_if = "is_zero")]
    pub listen: Option<Listen>,
    /// Keeps the loop, and the Sequencers play as if there were none.
    #[serde(skip_serializing_if = "is_zero")]
    pub off: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A bar of one start of the clock.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct LoopBegin {
    /// The clock's `startAt` of that start, letter for letter.
    pub start_at: String,
    pub bar: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A loop that somebody teaches.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Learn {
    pub start_at: String,
    pub bar: i64,
    /// How many bars the loop will have.
    pub length: i64,
    /// The first bars, as in `Loop`.
    #[serde(skip_serializing_if = "is_zero")]
    pub heard: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A start of the clock whose count-in goes on until somebody has played a loop.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Listen {
    /// The clock's `startAt` of that start, letter for letter.
    pub start_at: String,
    /// The beat of the count-in with which bar 1 begins, from 1. Without it, the
    /// count-in goes on.
    #[serde(skip_serializing_if = "is_zero")]
    pub enter_at: Option<i64>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the clock does.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ClockStatus {
    pub running: bool,
    /// What plays. It's empty while the clock doesn't run.
    #[serde(flatten)]
    pub tempo: Tempo,
    /// The last `startAt` that was acted on or refused.
    #[serde(skip_serializing_if = "is_zero")]
    pub start_at: String,
    /// Why that one doesn't run, when nobody stopped it.
    #[serde(skip_serializing_if = "is_zero")]
    pub reason: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub message: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What became of the last start in a [`ClockStatus`].
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct LastStart {
    pub start_at: String,
    /// The conductor said last that the clock ran or was about to. Without it and
    /// without a reason, somebody stopped the clock.
    pub running: bool,
    #[serde(skip_serializing_if = "is_zero")]
    pub reason: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub message: String,
    #[serde(flatten)]
    pub other: Unknown,
}
