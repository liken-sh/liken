//! The sound that the inputs had while the song ran. A player hears the song and
//! plays at the same moment, so a level belongs to the place of its line.

use std::collections::BTreeMap;

use super::Wave;
use crate::contract::Track;

/// The length of one value, in seconds. `control` sends a level at most this
/// often.
const STEP: f64 = 0.05;

/// The longest time between two lines whose levels belong together, in seconds.
/// A level is the highest since the line before.
const JOINED: f64 = 1.1;

/// The levels of all inputs, because `control` can learn during a take who plays
/// it.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Played {
    /// The place of the first value, in seconds of the song.
    from: f64,
    /// The place of the last line.
    last: Option<f64>,
    taking: bool,
    tracks: BTreeMap<String, Vec<f32>>,
}

impl Played {
    pub(super) fn hear(&mut self, tracks: &[Track], position: f64, taking: bool) {
        let begun = self.last.filter(|last| {
            // A take can go on after a time that nobody saved. Without one, a jump
            // is somebody who listens to another place.
            self.taking == taking && position >= *last && (taking || position - last < JOINED)
        });
        let Some(last) = begun else {
            *self = Self {
                from: position,
                last: Some(position),
                taking,
                tracks: BTreeMap::new(),
            };
            return;
        };
        self.last = Some(position);
        if position - last > JOINED {
            return;
        }
        let place = |at: f64| ((at - self.from) / STEP).round() as usize;
        let (first, end) = (place(last), place(position));
        for track in tracks {
            let Some(peak) = track.peak else { continue };
            if !self.tracks.contains_key(&track.name) {
                self.tracks.insert(track.name.clone(), Vec::new());
            }
            let values = self.tracks.get_mut(&track.name).expect("it was added");
            values.resize(values.len().max(first), f32::NAN);
            values.resize(values.len().max(end), peak as f32);
        }
    }

    /// The loudest of these inputs at each place.
    pub fn wave(&self, tracks: &[String]) -> Wave {
        let sides = tracks.iter().filter_map(|name| self.tracks.get(name));
        let mut peaks = Vec::new();
        for side in sides {
            if peaks.len() < side.len() {
                peaks.resize(side.len(), f32::NAN);
            }
            for (peak, other) in peaks.iter_mut().zip(side) {
                *peak = peak.max(*other);
            }
        }
        Wave {
            from: self.from,
            step: STEP,
            peaks,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tracks(peaks: &[(&str, f64)]) -> Vec<Track> {
        let track = |(name, peak): &(&str, f64)| Track {
            name: name.to_string(),
            peak: Some(*peak),
            ..Track::default()
        };
        peaks.iter().map(track).collect()
    }

    fn names(names: &[&str]) -> Vec<String> {
        names.iter().map(ToString::to_string).collect()
    }

    #[test]
    fn a_level_is_at_the_place_that_the_player_heard() {
        let mut played = Played::default();
        for (at, left, right) in [(24., -9., -9.), (24.1, -20., -30.), (24.2, -40., -12.)] {
            played.hear(&tracks(&[("left", left), ("right", right)]), at, true);
        }
        let pair = played.wave(&names(&["left", "right"]));
        assert_eq!((pair.from, pair.peaks), (24., vec![-20., -20., -12., -12.]));
        assert_eq!(played.wave(&names(&["left"])).peaks[2], -40.);
        assert!(played.wave(&names(&["vocal"])).peaks.is_empty());
    }

    #[test]
    fn a_take_that_starts_over_begins_with_nothing() {
        let guitar = tracks(&[("guitar", -10.)]);
        let mut played = Played::default();
        for (at, taking) in [(3., true), (3.5, true), (1., true), (1.1, true)] {
            played.hear(&guitar, at, taking);
        }
        let wave = played.wave(&names(&["guitar"]));
        assert_eq!((wave.from, wave.peaks.len()), (1., 2));
        played.hear(&guitar, 1.2, false);
        assert!(played.wave(&names(&["guitar"])).peaks.is_empty());
    }

    /// Where the screen heard nothing, the recorder still has the sound.
    #[test]
    fn a_hole_between_two_lines_has_no_level() {
        let guitar = tracks(&[("guitar", -10.)]);
        let mut played = Played::default();
        for at in [0., 0.1, 2.1, 2.2] {
            played.hear(&guitar, at, true);
        }
        let wave = played.wave(&names(&["guitar"]));
        let known = wave.peaks.iter().filter(|peak| !peak.is_nan());
        assert_eq!((wave.peaks.len(), known.count()), (44, 4));
    }
}
