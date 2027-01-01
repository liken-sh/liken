//! The clock of the room on the live view: its keys, the rows of the Sequencers that follow
//! it, and where the bar is. A key writes a field of the Recorder or of a Sequencer and
//! nothing else, so kubectl can do the same. A Recorder without `spec.clock` has none of this.

pub mod drums;
mod faults;
mod forms;
mod hearing;
mod meter;
mod page;
mod patterns;
mod sequencer;
mod writes;

pub use forms::Former;
#[cfg(test)]
pub(crate) use hearing::{ClockBar, ClockListens};
pub use hearing::{ClockHearing, ClockLine, Going};
pub use meter::{
    FASTEST, SLOWEST, TAPS_APART, TAPS_COUNT, length_of_bar, meter_of, next_meter, tempo_of_keys,
};
pub use page::RoomClock;
pub(crate) use page::{fields, words_of};
pub use sequencer::{Performer, followers_of, in_order};
pub use writes::{SpecRequest, SpecWrites};

use std::sync::Arc;

use recording::{Clock, ClockStatus, Condition, Loop, Sequencer, Tempo, USUAL_TEMPO};

use crate::time::Time;

/// The condition of the Recorder that says whether it can start its clock.
pub const CLOCK_READY: &str = "ClockReady";
/// The operator can't reach the conductor. The conductor reads the Recorder all the same.
pub const CONDUCTOR_UNREACHABLE: &str = "ConductorUnreachable";
pub const PLAYBACK_NOT_READY: &str = "PlaybackNotReady";

/// The tracks on which people hear a Synthesizer.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct SynthesizerSound {
    pub synthesizer: String,
    pub tracks: Vec<String>,
}

/// Whether the cluster has a kind.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(rename_all = "camelCase"))]
pub enum KindSeen {
    #[default]
    #[cfg_attr(test, serde(alias = ""))]
    Unknown,
    Missing,
    There,
}

/// What the page knows about the clock. The fields that a key changed have their new values
/// already.
#[derive(Clone, Debug, Default)]
#[cfg_attr(
    test,
    derive(serde::Deserialize),
    serde(default, rename_all = "camelCase")
)]
pub struct ClockFacts {
    /// It's missing without `spec.clock`.
    pub wanted: Option<Clock>,
    pub ready: Condition,
    /// What the operator wrote, and what the conductor says itself, which has the bar.
    pub status: Option<ClockStatus>,
    pub conductor: ClockHearing,
    /// A change of a key is on its way to the Recorder, or the watch doesn't show it yet.
    pub unwritten: bool,

    /// The ones that follow the clock, in the order of their rows. `kind` says whether the
    /// cluster has any.
    pub sequencers: Vec<Arc<Sequencer>>,
    pub kind: KindSeen,
    /// The instruments of the Studio that are a Synthesizer, in its order.
    pub returns: Vec<SynthesizerSound>,

    /// A person can be making a sound.
    pub sounds: bool,
    /// When a key of a keyboard last moved.
    pub played_at: Time,
    /// The tracks whose sound is certainly a Sequencer's.
    pub by_sequencers: Vec<String>,
}

impl ClockFacts {
    /// What the clock does. Without a connection to the conductor, the status has it a little
    /// later, and without the bar. The operator can lose the conductor at the same time.
    pub fn heard(&self) -> ClockHearing {
        let conductor = &self.conductor;
        let Some(status) = self
            .status
            .as_ref()
            .filter(|_| conductor.state == Going::Unknown || !conductor.lost_at.is_never())
        else {
            return conductor.clone();
        };
        ClockHearing {
            state: if status.running {
                Going::Running
            } else {
                Going::Stopped
            },
            run: status.start_at.clone(),
            reason: status.reason.clone(),
            message: status.message.clone(),
            tempo: status.tempo,
            bar: -1,
            ..ClockHearing::default()
        }
    }

    /// Whether nobody knows what the clock does. Its keys only write fields of the Recorder,
    /// so they work all the same.
    pub fn is_unseen(&self) -> bool {
        self.heard().state == Going::Unknown && self.ready.reason == CONDUCTOR_UNREACHABLE
    }

    /// The last start that somebody asked for.
    pub fn wanted_start(&self) -> &str {
        self.wanted.as_ref().map_or("", |clock| &clock.start_at)
    }

    /// Whether J stops the clock. Of an unseen one, only the last start is known.
    pub fn stops_with_j(&self) -> bool {
        self.heard().goes() || self.is_unseen() && !self.wanted_start().is_empty()
    }

    /// The tempo that somebody chose, or the usual one.
    pub fn tempo(&self) -> Tempo {
        self.wanted
            .as_ref()
            .map_or(USUAL_TEMPO, |clock| clock.tempo.or(USUAL_TEMPO))
    }

    /// The loop that the Recorder has, or an empty one.
    pub fn loop_now(&self) -> Loop {
        self.wanted
            .as_ref()
            .and_then(|clock| clock.chord_loop.clone())
            .unwrap_or_default()
    }

    /// Whether the sound of a track is certainly a Sequencer's.
    pub fn is_by_sequencer(&self, track: &str) -> bool {
        self.by_sequencers.iter().any(|each| each == track)
    }

    /// The tracks with the sound of a Sequencer. One with a selector can play anything, so
    /// nobody knows its tracks.
    pub fn plays_into(&self, sequencer: &Sequencer) -> &[String] {
        let synthesizer = &sequencer.spec.plays.synthesizer;
        let found = self.returns.iter().find(|sound| {
            !sound.tracks.is_empty() && !synthesizer.is_empty() && sound.synthesizer == *synthesizer
        });
        found.map_or(&[], |sound| &sound.tracks)
    }
}
