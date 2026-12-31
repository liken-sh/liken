//! How loud each track is while nobody plays.

use std::collections::BTreeMap;

use crate::facts::Level;
use crate::time::{Span, Time};

/// How many decibels an input has to rise.
pub(super) const PLAYED_RISE: f64 = 12.0;

/// The level of a quiet input is between these two. A lower one is digital silence, and with a
/// higher one somebody played all the time.
const QUIETEST: f64 = -75.0;
const LOUDEST_QUIET: f64 = -50.0;
const UNKNOWN_QUIET: f64 = -60.0;

/// In dBFS. Between takes, the page names an input from there on.
pub(crate) const SURELY_PLAYED: f64 = -40.0;

/// How many seconds of each kind the ears remember.
const QUIET_SECONDS: usize = 60;

#[derive(Clone, Debug, Default)]
pub struct Ears {
    /// For a room in which the layers are silent too.
    room: BTreeMap<String, LastSeconds>,
    /// For one in which they play.
    song: BTreeMap<String, LastSeconds>,
}

/// The highest level of each of the last seconds.
#[derive(Clone, Debug, Default)]
struct LastSeconds {
    tops: Vec<f64>,
    since: Time,
}

impl LastSeconds {
    fn add(&mut self, now: Time, peak: f64) {
        match self.tops.last_mut() {
            Some(top) if now - self.since < Span::seconds(1) => *top = top.max(peak),
            _ => {
                self.tops.push(peak);
                self.since = now;
                let old = self.tops.len().saturating_sub(QUIET_SECONDS);
                self.tops.drain(..old);
            }
        }
    }
}

impl Ears {
    pub(crate) fn hear(&mut self, now: Time, levels: &[Level], song_plays: bool) {
        let kept = if song_plays {
            &mut self.song
        } else {
            &mut self.room
        };
        for level in levels {
            kept.entry(level.name.clone())
                .or_default()
                .add(now, level.peak);
        }
    }

    /// The level of a track in a quiet room: its quietest second. So somebody who practises
    /// between the takes doesn't raise it.
    pub(super) fn quiet(&self, track: &str) -> f64 {
        let Some(held) = self.room.get(track) else {
            return UNKNOWN_QUIET;
        };
        held.tops
            .iter()
            .copied()
            .fold(f64::INFINITY, f64::min)
            .clamp(QUIETEST, LOUDEST_QUIET)
    }

    /// The usual level of a track while the song plays, and never less than in a quiet room.
    pub(super) fn beside(&self, track: &str) -> f64 {
        let quiet = self.quiet(track);
        let Some(held) = self.song.get(track) else {
            return quiet;
        };
        let mut tops = held.tops.clone();
        tops.sort_by(f64::total_cmp);
        quiet.max(tops[tops.len() / 2])
    }

    /// Whether somebody plays on a track.
    pub(super) fn rises(&self, level: &Level) -> bool {
        level.peak >= self.quiet(&level.name) + PLAYED_RISE
    }
}
