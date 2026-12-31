//! Where a take is in the files. The player says when a place of the song was heard, and the
//! recorder which frame of its files belongs to that moment (`recorder/PLAYER.md`, Where a take
//! belongs).

use crate::numbers::{even, real};
use crate::player::{Anchor, FilesClock, Rates, Said};
use crate::time::Span;

/// How far a clock can move before a take becomes two takes.
const CLOCK_BREAK: Span = Span::millis(1);

/// The doubt in milliseconds up to which the place of a take is right.
const SURE_PLACE: f64 = 3.0;

/// What the two programs said during one attempt.
#[derive(Clone, Debug, Default)]
pub(super) struct Placing {
    pub anchors: Vec<Anchor>,
    /// The first clock of the recorder and each one after a break.
    pub clocks: Vec<FilesClock>,
    pub rates: Rates,
    /// The last anchor by the time of the lines. It counts while the two programs have no clock
    /// in common.
    guess: Option<Anchor>,
}

/// A part of an attempt in which no clock had a break.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Stretch {
    pub from: i64,
    pub frames: i64,
    pub at: i64,
}

fn is_break(frames: i64, rate: i64) -> bool {
    real(frames).abs() > CLOCK_BREAK.as_seconds() * real(rate)
}

impl Placing {
    /// Keeps a clock of the recorder when it says something new.
    pub fn hear_clock(&mut self, next: FilesClock) {
        let goes_on = self.clocks.last().is_some_and(|last| {
            let moved = (next.frame - next.position) - (last.frame - last.position);
            last.id == next.id && last.cookie == next.cookie && !is_break(moved, self.rates.files)
        });
        if !goes_on {
            self.clocks.push(next);
        }
    }

    /// Whether every anchor is good enough for a layer.
    pub fn is_sure(&self) -> bool {
        !self.anchors.is_empty() && self.anchors.iter().all(|anchor| anchor.doubt <= SURE_PLACE)
    }

    /// The last anchor and the last clock of the recorder, when they can be compared.
    pub fn compared(&self) -> Option<(&Anchor, &FilesClock)> {
        let (anchor, files) = (self.anchors.last()?, self.clocks.last()?);
        (anchor.id == files.id && anchor.cookie == files.cookie).then_some((anchor, files))
    }

    /// The anchors without the ones that say nothing new. Of two that agree, the one with less
    /// doubt counts for both.
    fn joined(&self) -> Vec<Anchor> {
        let mut out: Vec<Anchor> = Vec::new();
        for next in &self.anchors {
            if let Some(last) = out.last_mut() {
                let since =
                    even(real(next.at - last.at) * real(self.rates.files) / real(self.rates.song));
                let moved = next.position - (last.position + since);
                if last.id == next.id
                    && last.cookie == next.cookie
                    && !is_break(moved, self.rates.files)
                {
                    if next.doubt < last.doubt {
                        (last.position, last.doubt) = (next.position - since, next.doubt);
                    }
                    continue;
                }
            }
            out.push(*next);
        }
        out
    }

    /// What somebody played between two places of the song. The list is empty while the two
    /// programs have no clock in common.
    pub fn stretches(&self, begin: i64, end: i64) -> Vec<Stretch> {
        let anchors = self.joined();
        let mut out = Vec::new();
        for (index, anchor) in anchors.iter().enumerate() {
            let low = if index > 0 {
                begin.max(anchor.at)
            } else {
                begin
            };
            let high = anchors.get(index + 1).map_or(end, |next| end.min(next.at));
            out.extend(self.under(anchor, low, high));
        }
        out
    }

    /// The same when the two programs have no clock in common. A take that is a little late is
    /// better than none, also when the player is gone since. `said` is what the player says
    /// about this attempt.
    pub fn stretches_or_guess(
        &mut self,
        said: Option<&Said>,
        begin: i64,
        end: i64,
    ) -> Vec<Stretch> {
        let parts = self.stretches(begin, end);
        let Some(files) = self.clocks.last().filter(|_| parts.is_empty()) else {
            return parts;
        };
        self.guess = said
            .and_then(|said| anchor_by_time(said, files, self.rates.files))
            .or(self.guess);
        let Some(guess) = self.guess else {
            return parts;
        };
        Self {
            anchors: vec![guess],
            ..self.clone()
        }
        .stretches(begin, end)
    }

    /// The stretches that one anchor counts for, one for each clock of the recorder.
    fn under(&self, anchor: &Anchor, low: i64, high: i64) -> Vec<Stretch> {
        let rates = self.rates;
        let place =
            |files: &FilesClock| Some((anchor.place_of(files.frame, files, rates)?, *files));
        let mut clocks: Vec<_> = self.clocks.iter().filter_map(place).collect();
        clocks.sort_by_key(|(at, _)| *at);
        let mut out = Vec::new();
        for (index, (at, files)) in clocks.iter().enumerate() {
            let mut from = if index > 0 { low.max(*at) } else { low };
            let to = clocks
                .get(index + 1)
                .map_or(high, |(next, _)| high.min(*next));
            if from >= to {
                continue;
            }
            let frame = |place| anchor.frame_of(place, files, rates).unwrap_or(0);
            let (mut first, last) = (frame(from), frame(to));
            if first < 0 {
                // The Recording began in the middle of the attempt.
                from = anchor.place_of(0, files, rates).unwrap_or(0);
                first = 0;
            }
            if last > first {
                out.push(Stretch {
                    from: first,
                    frames: last - first,
                    at: from,
                });
            }
        }
        out
    }
}

/// An anchor for a player that hasn't compared the clocks yet. Both programs say when they wrote
/// a line, on one clock of the machine, and that is right to within some milliseconds.
fn anchor_by_time(said: &Said, files: &FilesClock, rate: i64) -> Option<Anchor> {
    let later = said.now * 1e6 - real(files.nanoseconds);
    Some(Anchor {
        at: said.at?,
        id: files.id,
        cookie: files.cookie,
        doubt: 2.0 * SURE_PLACE,
        position: files.position + even(later * real(rate) / 1e9),
    })
}

#[cfg(test)]
mod tests;
