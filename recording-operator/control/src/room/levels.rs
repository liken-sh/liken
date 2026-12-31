//! The levels of the mixers between two lines, and what somebody in the room does without the
//! space bar.

use std::collections::{BTreeMap, BTreeSet};

use super::dark::Activity;
use super::hearing::LEVELS_CONTACT;
use super::live_view::LiveView;
use super::loudness::Loudness;
use crate::time::Time;

/// A signal counts as sound from the first level on, and until it falls below the second. The
/// preamplifiers of a mixer and the synthesizers behind them have noise at about -70 to
/// -85 dBFS, and somebody who speaks next to an open microphone gets about -40. The space
/// between the two keeps one slow fade from counting many times. They were chosen from these
/// typical figures, and not measured in a studio.
const SOUND_STARTS: f64 = -45.0;
const SOUND_ENDS: f64 = -55.0;

/// Says whether a peak is sound. `sounds` is what it was before.
pub fn is_sound(peak: f64, sounds: bool) -> bool {
    peak >= if sounds { SOUND_ENDS } else { SOUND_STARTS }
}

/// The levels of one mixer since the last line.
#[derive(Clone, Debug, Default)]
struct MixerLevels {
    loudness: Loudness,
    at: Time,
}

/// The levels of the mixers by their addresses.
#[derive(Clone, Debug, Default)]
pub struct Meters(BTreeMap<String, MixerLevels>);

impl Meters {
    /// Forgets the mixers that nobody follows any more.
    pub fn keep(&mut self, follows: impl Fn(&str) -> bool) {
        self.0.retain(|address, _| follows(address));
    }

    /// Takes what a mixer sent since the last time, and when it sent something last.
    pub fn hear(&mut self, address: &str, levels: &Loudness, at: Time) {
        let held = self.0.entry(address.into()).or_default();
        held.loudness.add(levels);
        held.at = at;
    }

    /// Returns the level of a channel.
    pub fn peak_of(&self, view: &LiveView, channel: &str, now: Time) -> Option<f64> {
        let input = view.inputs.get(channel)?;
        let held = self.0.get(&input.address)?;
        let peaks = held.loudness.peaks();
        peaks
            .get(input.place)
            .copied()
            .filter(|_| now - held.at <= LEVELS_CONTACT)
    }

    /// Starts the next line. The levels stay until others come.
    pub fn sent(&mut self) {
        for held in self.0.values_mut() {
            held.loudness.shown = true;
        }
    }

    /// When a mixer last sent levels.
    pub fn heard_at(&self) -> Time {
        let times = self.0.values().map(|held| held.at);
        times.max().unwrap_or_default()
    }
}

/// What somebody did up to the last look.
#[derive(Clone, Debug, Default)]
pub struct Presence {
    sounding: BTreeSet<String>,
    /// When somebody last moved a key of an instrument.
    pub played_at: Time,
    /// When somebody last held a note that the tuner heard.
    tuned_at: Time,
}

impl Presence {
    /// Looks at everything that came since the last look. The sound of a wind chime or of a
    /// voice in the next room must not light the screen, so it only keeps a lit one on.
    ///
    /// `played_at` is what the notebook has. With pads alone, the other keys of their keyboard
    /// light nothing. `tuned_at` is what the tuner says.
    pub fn look(
        &mut self,
        view: &LiveView,
        meters: &Meters,
        played_at: Option<Time>,
        tuned_at: Option<Time>,
        song_plays: bool,
        now: Time,
    ) -> Activity {
        let mut found = Activity {
            plays: false,
            sounds: song_plays,
        };
        for channel in view.inputs.keys() {
            let before = self.sounding.contains(channel);
            let peak = meters.peak_of(view, channel, now);
            if !peak.is_some_and(|peak| is_sound(peak, before)) {
                self.sounding.remove(channel);
                continue;
            }
            if !before {
                self.sounding.insert(channel.clone());
            }
            if view.returns(channel) {
                found.plays = true;
            } else {
                found.sounds = true;
            }
        }
        if let Some(at) = played_at.filter(|at| view.shows.notes && *at > self.played_at) {
            (self.played_at, found.plays) = (at, true);
        }
        if let Some(at) = tuned_at.filter(|at| *at > self.tuned_at) {
            (self.tuned_at, found.plays) = (at, true);
        }
        found
    }
}
