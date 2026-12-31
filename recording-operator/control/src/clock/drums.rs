//! Which sounds in the room are a Sequencer's. Drums that play on a synthesizer come back to
//! the mixer like a person's.
//!
//! Only what is certain is a Sequencer's. In every doubt a sound is a person's, because a take
//! or a recording that ends while somebody plays is worse than one that goes on for nobody.
//! Only the clock's own stop has another rule ([`for_nobody`]). It is certain when all of this
//! is known:
//!
//!  1. A Sequencer that is ready and not muted plays the instrument, and names it. One with a
//!     selector can play any.
//!  2. Its `MidiClock` runs. The conductor says it for the clock of the room, and the
//!     `MidiClock` for every other one.
//!  3. Nobody plays the keys of the instrument. That takes `spec.live.notes`, and a listener
//!     that hears every keyboard of it. The listener hears no keys of the instrument itself.
//!     They come on its port out, and drums on a sound module with such a cable would never be
//!     certain.

use std::sync::Arc;

use recording::{Condition, Conditions, InstrumentStatus, MidiClock, Sequencer, Studio};

use super::{ClockHearing, Going, Performer, SynthesizerSound};
use crate::studio::current_instruments;
use crate::time::{Span, Time};

/// How long the last notes of the Sequencers sound after the clock of the room.
const DRUMS_RING: Span = Span::seconds(5);

/// What tells the drums from a person.
pub struct RoomSound<'a> {
    pub studio: Option<&'a Studio>,
    pub sequencers: &'a [Arc<Sequencer>],
    /// The clock of the room, and whether its Sequencers can sound now.
    pub clock: &'a str,
    pub plays: bool,
    /// The other clocks, as far as the cluster shows them.
    pub clocks: &'a [Arc<MidiClock>],
    /// Whether it's known that nobody plays the keys of an instrument.
    pub is_untouched: &'a dyn Fn(&str) -> bool,
}

/// Remembers when the clock of the room last went.
#[derive(Clone, Copy, Debug, Default)]
pub struct LastBeat(Time);

impl LastBeat {
    /// Whether the Sequencers of the room's clock can sound now.
    pub fn sounds(&mut self, heard: &ClockHearing, now: Time) -> bool {
        if !heard.lost_at.is_never() {
            return false;
        }
        if heard.goes() {
            self.0 = now;
        }
        heard.goes() || heard.state == Going::Stopped && now - self.0 < DRUMS_RING
    }
}

fn returns_of(instrument: &InstrumentStatus) -> impl Iterator<Item = String> {
    instrument.returns.iter().map(|back| back.channel.clone())
}

fn instruments(studio: Option<&Studio>) -> &[InstrumentStatus] {
    studio
        .and_then(|studio| current_instruments(studio).ok())
        .unwrap_or_default()
}

fn is_ready(conditions: &[Condition]) -> bool {
    conditions
        .named("Ready")
        .is_some_and(|ready| ready.status == "True")
}

impl RoomSound<'_> {
    fn runs(&self, clock: &str) -> bool {
        clock == self.clock && self.plays
            || self.clocks.iter().any(|each| {
                each.metadata.name == clock
                    && each.status.running
                    && is_ready(&each.status.conditions)
            })
    }

    /// Returns the tracks whose sound is certainly a Sequencer's. A track that also has another
    /// instrument isn't one.
    pub fn by_sequencers(&self) -> Vec<String> {
        let is_played = |instrument: &InstrumentStatus| {
            let plays = |each: &Arc<Sequencer>| {
                !instrument.synthesizer.is_empty()
                    && each.spec.plays.synthesizer == instrument.synthesizer
                    && !each.spec.muted
                    && is_ready(&each.status.conditions)
                    && self.runs(&each.spec.clock)
            };
            self.sequencers.iter().any(plays) && (self.is_untouched)(&instrument.name)
        };
        let (certain, doubtful): (Vec<_>, Vec<_>) = instruments(self.studio)
            .iter()
            .partition(|each| is_played(each));
        let doubtful: Vec<_> = doubtful.into_iter().flat_map(returns_of).collect();
        let mut certain: Vec<_> = certain.into_iter().flat_map(returns_of).collect();
        certain.retain(|track| !doubtful.contains(track));
        certain
    }
}

/// Returns the tracks whose sound doesn't keep the clock going, which stops by itself after 30
/// minutes without a person. Here the rule is the other way round than for a take or a
/// recording: besides the certain ones, the drums of the clock count as nobody, even if somebody
/// can be playing the same synthesizer. A clock that stops too early loses nothing, and
/// forgotten drums would play all night. A key that moves starts the 30 minutes again anyway.
///
/// `followers` are the Sequencers of the clock.
pub fn for_nobody(
    studio: Option<&Studio>,
    followers: &[Arc<Sequencer>],
    by_sequencers: &[String],
) -> Vec<String> {
    let is_played = |instrument: &&InstrumentStatus| {
        let mut heard = followers.iter().filter(|each| !each.spec.muted);
        heard.any(|each| each.can_play(&instrument.synthesizer))
    };
    let mut drums = by_sequencers.to_vec();
    drums.extend(
        instruments(studio)
            .iter()
            .filter(is_played)
            .flat_map(returns_of),
    );
    drums
}

/// Returns what the Studio says about its Synthesizers.
pub fn synthesizer_sounds(studio: Option<&Studio>) -> Vec<SynthesizerSound> {
    let sound = |each: &InstrumentStatus| SynthesizerSound {
        synthesizer: each.synthesizer.clone(),
        tracks: returns_of(each).collect(),
    };
    instruments(studio).iter().map(sound).collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    /// Drums on a clock that isn't the one of the room.
    #[test]
    fn drums_on_another_clock_are_a_sequencers_while_it_runs() {
        let ready = json!([{"type": "Ready", "status": "True"}]);
        let studio: Studio = serde_json::from_value(json!({
            "spec": {"instruments": [{"name": "drums"}]},
            "status": {
                "conditions": [{"type": "InstrumentsReady", "status": "True"}],
                "instruments": [{
                    "name": "drums", "synthesizer": "sound-module",
                    "returns": [{"channel": "synth", "source": "desk", "number": 1}],
                }],
            },
        }))
        .unwrap();
        let sequencer: Sequencer = serde_json::from_value(json!({
            "spec": {"clock": "stage", "plays": {"synthesizer": "sound-module", "channel": 10}},
            "status": {"conditions": ready},
        }))
        .unwrap();
        let certain = |running| {
            let clock: MidiClock = serde_json::from_value(json!({
                "metadata": {"name": "stage"},
                "status": {"running": running, "conditions": ready},
            }))
            .unwrap();
            RoomSound {
                studio: Some(&studio),
                sequencers: &[Arc::new(sequencer.clone())],
                clock: "desk",
                plays: true,
                clocks: &[Arc::new(clock)],
                is_untouched: &|_| true,
            }
            .by_sequencers()
        };
        assert_eq!(certain(true), ["synth"]);
        assert!(certain(false).is_empty());
    }
}
