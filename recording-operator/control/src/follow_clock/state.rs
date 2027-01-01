//! What the conductor says. `recorder conduct` says it to `follow-clock`
//! (`recorder/CONDUCTOR.md`), and `follow-clock` says it to the operator, with its own
//! reason when it refused a start.

use recording::Tempo;
use serde::{Deserialize, Serialize};

pub(super) const STOPPED: &str = "stopped";
pub(super) const STARTING: &str = "starting";
const RUNNING: &str = "running";
pub(super) const STOPPING: &str = "stopping";

/// It comes only from `follow-clock`, while it doesn't know the Recorder or the conductor
/// yet. The message says which.
pub(super) const CONNECTING: &str = "connecting";

/// How many changes `follow-clock` tells the operator, which reads each one as it comes. A
/// line for the operator has a limit, and the 1,000 of the conductor don't fit.
pub(super) const MOST_CHANGES_TOLD: usize = 200;

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct ConductorState {
    pub state: String,
    /// The `startAt` of the last start.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub run: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub message: String,
    /// It has a chord loop.
    #[serde(rename = "loop", skip_serializing_if = "std::ops::Not::not")]
    pub has_loop: bool,
    #[serde(flatten)]
    pub tempo: Tempo,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub bar: Option<ConductorBar>,
    /// The count-in goes on until an `enter`.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub listening: Option<ConductorListening>,
    /// The newest one is the last. The operator makes the tempo of a session from them.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub changes: Vec<ConductorChange>,
}

/// The bar that plays, or the last one. 0 is the count-in.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct ConductorBar {
    pub number: i64,
    /// The frame of its first tick on the clock of the Sink, and the same moment on the
    /// machine's `CLOCK_MONOTONIC`.
    pub position: u64,
    pub nanoseconds: u64,
}

/// The beat that plays in a count-in without an end, from 1 at its first one.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct ConductorListening {
    pub beat: i64,
}

/// A start, a beat from which on the tempo, the meter, or the clock of the Sink was another
/// one, or the end of a run.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ConductorChange {
    pub run: String,
    pub bar: i64,
    pub beat: i64,
    pub position: u64,
    pub nanoseconds: u64,
    pub sample_rate: i64,
    /// `position` has nothing to do with the ones before it.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub new_clock: bool,
    /// It's in a count-in without an end, whose bars are no bars of a song.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub listening: bool,
    /// The end of a run has only `run`, `position`, and `nanoseconds` besides.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub end: bool,
    #[serde(flatten)]
    pub tempo: Tempo,
}

impl ConductorState {
    /// Whether a start would do nothing.
    pub fn is_busy(&self) -> bool {
        [RUNNING, STOPPING, STARTING].contains(&self.state.as_str())
    }

    /// Whether the clock runs or is about to, and nobody stopped it.
    pub(super) fn goes_on(&self) -> bool {
        self.is_busy() && self.state != STOPPING
    }
}
