//! What each track had during an attempt.

use std::collections::BTreeMap;

use super::ears::{Ears, PLAYED_RISE};
use crate::facts::Level;
use crate::time::Span;

/// How far two notes can be from each other and still be the same one, in cents.
const SAME_NOTE: f64 = 60.0;

const SECOND: Span = Span::seconds(1);

#[derive(Clone, Debug, Default)]
pub(super) struct Tally(BTreeMap<String, TrackTally>);

#[derive(Clone, Debug)]
pub(super) struct TrackTally {
    /// In decibels times seconds, over the level beside the song, and over the one of a quiet
    /// room.
    pub rose: f64,
    pub rose_in_room: f64,
    /// How long somebody played, and how much of that a Sequencer did.
    pub up: Span,
    pub program_up: Span,
    pub top: f64,
    /// The pitches, and the ones that an earlier layer has at the same place.
    pub notes: usize,
    pub echoes: usize,
    /// What each second of the attempt had, and how much time is in them.
    pub seconds: Vec<HeardSecond>,
    filled: Span,
    /// The last place in the song at which the track wasn't quiet.
    pub last: i64,
}

/// The highest level in one second.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct HeardSecond {
    pub top: f64,
    /// Somebody played.
    pub up: bool,
    /// It was also louder than what the input has beside the song.
    pub rose: bool,
}

impl Default for TrackTally {
    fn default() -> Self {
        Self {
            rose: 0.0,
            rose_in_room: 0.0,
            up: Span::ZERO,
            program_up: Span::ZERO,
            top: f64::NEG_INFINITY,
            notes: 0,
            echoes: 0,
            seconds: Vec::new(),
            filled: Span::ZERO,
            last: i64::MIN,
        }
    }
}

impl TrackTally {
    /// Takes the level of a line that stands for a time.
    fn add(&mut self, peak: f64, up: bool, rose: bool, lasted: Span) {
        let at = usize::try_from(self.filled.as_nanoseconds() / SECOND.as_nanoseconds())
            .unwrap_or_default();
        if self.seconds.len() <= at {
            self.seconds.resize(
                at + 1,
                HeardSecond {
                    top: f64::NEG_INFINITY,
                    up: false,
                    rose: false,
                },
            );
        }
        let held = &mut self.seconds[at];
        *held = HeardSecond {
            top: held.top.max(peak),
            up: held.up || up,
            rose: held.rose || rose,
        };
        self.filled += lasted;
    }
}

/// Ignores the octave, because the pitch of a chord or of a loudspeaker can be found in another
/// one.
fn is_same_note(one: f64, other: f64) -> bool {
    if one <= 0.0 || other <= 0.0 {
        return false;
    }
    let octaves = (one / other).log2();
    (octaves - octaves.round()).abs() * 1200.0 <= SAME_NOTE
}

impl Tally {
    pub fn get(&self, track: &str) -> Option<&TrackTally> {
        self.0.get(track)
    }

    pub fn of(&mut self, track: &str) -> &mut TrackTally {
        self.0.entry(track.to_owned()).or_default()
    }

    /// Whether somebody played on any track.
    pub fn has_sound(&self) -> bool {
        self.0.values().any(|track| track.up > Span::ZERO)
    }

    /// Adds a line of levels, which stands for a time, at a place in the song.
    pub fn hear(&mut self, ears: &Ears, levels: &[Level], lasted: Span, place: i64) {
        for level in levels {
            let held = self.of(&level.name);
            let (quiet, beside) = (ears.quiet(&level.name), ears.beside(&level.name));
            let is_up = level.peak >= quiet + PLAYED_RISE;
            held.top = held.top.max(level.peak);
            held.add(
                level.peak,
                is_up,
                level.peak >= quiet.max(beside) + PLAYED_RISE,
                lasted,
            );
            if level.peak >= quiet + PLAYED_RISE / 2.0 {
                held.last = held.last.max(place);
            }
            if !is_up {
                continue;
            }
            held.up += lasted;
            held.rose_in_room += (level.peak - quiet) * lasted.as_seconds();
            if level.peak >= beside + PLAYED_RISE {
                held.rose += (level.peak - beside) * lasted.as_seconds();
            }
        }
    }

    /// Adds a pitch in hertz. `layers` has the pitches of the layers that play at the same
    /// place.
    pub fn hear_note(&mut self, track: &str, hertz: f64, layers: &[f64]) {
        let held = self.of(track);
        held.notes += 1;
        held.echoes += usize::from(layers.iter().any(|other| is_same_note(hertz, *other)));
    }
}
