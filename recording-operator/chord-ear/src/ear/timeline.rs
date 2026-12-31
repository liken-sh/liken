//! What was heard. The filter can still change the last frames, so they are apart from the chords
//! that are final.

use super::filter::{CHORDS, Filter, Likely, NO_CHORD};
use super::history::{History, Limits, Stretch};
use super::next::{Guesser, Place};
use crate::net::Sure;

/// Live, the last SETTLES frames have to be this clear too.
const SETTLES: usize = 7;
const SURE_STILL: f64 = 0.9;

pub(super) struct Timeline {
    /// How many frames there are.
    pub count: usize,
    last: Vec<Stretch>,
    done: History,
    /// All of `done`, and then the last frames.
    pub now: History,
    pub past: Guesser,
}

impl Timeline {
    /// Returns one whose last frames can still change, this many beside the newest.
    pub fn new(back: usize, sure: Sure) -> Self {
        let history = History::new(Limits::from(sure));
        Self {
            count: 0,
            last: vec![Stretch::default(); back + 1],
            done: history.clone(),
            now: history,
            past: Guesser::new(),
        }
    }

    pub fn reset(&mut self) {
        (self.count, self.done.count, self.now.count) = (0, 0, 0);
        self.past.reset();
    }

    /// Makes room for a frame. The oldest one is final from here on.
    pub fn add(&mut self) {
        let at = self.count % self.last.len();
        if self.count >= self.last.len() {
            let slot = self.last[at];
            let before = self.done.count;
            self.done.add(&slot);
            let stretch = self.done.count - 1;
            if self.done.count < before || self.done.count == before && slot.chord != NO_CHORD {
                self.past.rename(stretch);
            }
            self.past.hear(Place {
                chord: slot.chord,
                root: slot.root,
                name: slot.name,
                stretch,
            });
        }
        let first = self.count as i64;
        self.last[at] = Stretch {
            first,
            end: first + 1,
            ..Stretch::default()
        };
        self.count += 1;
    }

    /// Makes the chords of all frames.
    pub fn finish(&mut self) {
        self.now.take(&self.done);
        for i in self.count.saturating_sub(self.last.len())..self.count {
            self.now.add(&self.last[i % self.last.len()]);
        }
    }

    /// Says what comes after the last chord.
    pub fn guess(&mut self, filter: &Filter) {
        if let Some(last) = self.now.last() {
            let usually = filter.usually(self.now.at(last).chord);
            self.past
                .guess(&self.now, &self.done, self.count - 1, &usually);
        }
    }

    /// Takes what the filter thinks now of a frame that isn't long ago.
    pub fn revise(&mut self, ago: usize, likely: &Likely) {
        let at = (self.count - 1 - ago) % self.last.len();
        let mut best = 0;
        for (chord, value) in likely.iter().enumerate() {
            if *value > likely[best] {
                best = chord;
            }
        }
        let s = &mut self.last[at];
        s.chord = best;
        s.name = likely[best];
        s.root = if best < CHORDS {
            likely[best % 12] + likely[best % 12 + 12]
        } else {
            likely[best]
        };
    }

    /// The chord that a frame has now, for one of the last frames.
    pub fn chord_of(&self, frame: usize) -> usize {
        self.last[frame % self.last.len()].chord
    }

    /// Whether the last frames still belong to the chord that they began, so that a chord isn't sure
    /// any more when another one may have come.
    pub fn steady(&self) -> bool {
        let now = self.now.at(self.now.count - 1);
        now.frames() >= SETTLES as i64
            && (1..=SETTLES).all(|ago| {
                let last = &self.last[(self.count - ago) % self.last.len()];
                last.chord % 12 == now.chord % 12 && last.root >= SURE_STILL
            })
    }
}
