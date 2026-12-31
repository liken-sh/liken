//! Looks for the place in the past that is like now, to say what comes next.

use super::Heard;
use super::beats::Beats;
use super::filter::{CHORDS, LOOK_BACK, NO_CHORD, STATES};
use super::history::{History, SHORTEST, Stretch};
use crate::Nanos;

/// A song repeats itself. This is how many frames back the ear looks for the same chords, 100 s.
const FARTHEST: usize = 1000;

/// Keeps a chord that lasts from looking like a repeat of itself.
const NEAREST: usize = 2 * LOOK_BACK;

/// How much of an old fit stays after a frame, about 10 s of it. A frame with another chord costs
/// more than one with the same chord gives, because a repeat that is right has few of them.
const FIT_MEMORY: f64 = 0.99;
const OTHER_COSTS: f64 = 1.6;
const PER_FRAME: f64 = 0.2;

/// The fit from which a distance has a vote. The votes grow with the fit.
const FITS_AT_LEAST: f64 = 2.0;
const FITS_AT_MOST: f64 = 14.0;
const VOTE_GROWS: f64 = 0.5;

/// How many votes the usual chords of the key have.
const THEORY: f64 = 30.0;

// What a guess needs before it's sure: a clear repeat, nearly all votes, and guesses before it that
// came true. TRACK_MEMORY is how much a guess counts after the next one, and DOUBT is as many wrong
// guesses at the beginning.
const SURE_FIT: f64 = 4.0;
const SURE_VOTES: f64 = 0.9;
const SURE_TRACK: f64 = 0.6;
const TRACK_MEMORY: f64 = 0.85;
const SURE_TIMES: usize = 2;
const DOUBT: f64 = 1.5;

/// How long a chord often lasts, in frames.
const OFTEN_LASTS: i64 = 20;

/// A frame that's final, with its chord and how likely its root and its name were.
#[derive(Clone, Copy, Default)]
pub(super) struct Place {
    pub chord: usize,
    pub root: f64,
    pub name: f64,
    /// Its place in the history.
    pub stretch: usize,
}

/// What a distance back says about the next chord.
#[derive(Clone, Copy, Default)]
struct Vote {
    chord: usize,
    /// In how many frames it comes.
    ahead: i64,
    weight: f64,
}

/// What comes after the last chord.
#[derive(Clone, Copy)]
pub(super) struct Guess {
    pub chord: usize,
    /// The frame in which it comes.
    at: i64,
    sure: bool,
}

impl Guess {
    /// With a clock, a chord comes on a beat.
    pub fn heard(&self, clock: &Beats) -> Heard {
        let named = Stretch {
            chord: self.chord,
            first: self.at,
            end: self.at + 1,
            ..Stretch::default()
        }
        .named();
        Heard {
            sure: self.sure,
            to: 0,
            from: clock.nearest(named.from),
            ..named
        }
    }
}

pub(super) struct Guesser {
    count: usize,
    ring: Vec<Place>,
    /// How well each distance back fits now.
    fit: Vec<f64>,

    /// How many of the guesses before came true, of how many.
    hits: f64,
    tries: f64,
    /// The chord that was to come, and the chord in the history that it was to follow.
    said: Option<(usize, usize)>,

    /// The votes of the distances that have one.
    votes: Vec<Vote>,
    guess: Option<Guess>,
}

impl Guesser {
    pub fn new() -> Self {
        Self {
            count: 0,
            ring: vec![Place::default(); 2 * FARTHEST],
            fit: vec![0.0; FARTHEST + 1],
            hits: 0.0,
            tries: DOUBT,
            said: None,
            votes: Vec::with_capacity(FARTHEST + 1),
            guess: None,
        }
    }

    pub fn reset(&mut self) {
        (self.count, self.said, self.guess) = (0, None, None);
        (self.hits, self.tries) = (0.0, DOUBT);
        self.fit.fill(0.0);
    }

    pub fn known(&self) -> Option<&Guess> {
        self.guess.as_ref()
    }

    fn place(&self, i: usize) -> &Place {
        &self.ring[i % self.ring.len()]
    }

    /// Takes the next final frame.
    pub fn hear(&mut self, now: Place) {
        let slot = self.count % self.ring.len();
        self.ring[slot] = now;
        for back in NEAREST..=self.count.min(FARTHEST) {
            let then = self.ring[(self.count - back) % self.ring.len()];
            let mut same = 0.0;
            if then.chord == now.chord {
                same = then.name * now.name / 2.0;
            }
            if then.chord < CHORDS && now.chord < CHORDS && then.chord % 12 == now.chord % 12 {
                same += then.root * now.root / 2.0;
            }
            let fit = &mut self.fit[back];
            *fit = (*fit * FIT_MEMORY + (same - (1.0 - same) * OTHER_COSTS) * PER_FRAME).max(0.0);
        }
        self.count += 1;
    }

    /// Follows a slip, whose frames went to the chord before it.
    pub fn rename(&mut self, stretch: usize) {
        let size = self.ring.len();
        for i in (0..self.count).rev() {
            let place = &mut self.ring[i % size];
            if place.stretch <= stretch {
                return;
            }
            place.stretch = stretch;
        }
    }

    /// Finds what comes after the last chord of `heard`, whose last frame is `frame`. `settled` are
    /// the chords that are final, and `usually` is how often each chord follows in this key.
    pub fn guess(
        &mut self,
        heard: &History,
        settled: &History,
        frame: usize,
        usually: &[f64; CHORDS],
    ) {
        self.guess = None;
        let Some(last) = heard.last() else { return };
        let now = heard.at(last);
        if now.chord == NO_CHORD {
            return;
        }
        self.check(last, now);
        let mut sums = [0.0; STATES];
        let mut times = [0; CHORDS];
        let (mut all, mut best) = (0.0, 0.0f64);
        let mut before = None;
        self.votes.clear();
        for back in NEAREST..=self.count.saturating_sub(1).min(FARTHEST) {
            let fit = self.fit[back];
            // The last frames aren't final yet, so the place is as far from the newest one.
            let at = frame - back;
            if fit < FITS_AT_LEAST || at >= self.count {
                continue;
            }
            let like = *self.place(at);
            if like.chord != now.chord {
                continue;
            }
            let Some((over, next)) = after(&like, settled) else {
                continue;
            };
            if next % 12 == now.chord % 12 && next < CHORDS || over <= at as i64 {
                continue;
            }
            let weight = (VOTE_GROWS * fit.min(FITS_AT_MOST)).exp() - 1.0;
            self.votes.push(Vote {
                chord: next,
                ahead: over - at as i64,
                weight,
            });
            sums[next] += weight;
            all += weight;
            if before != Some(like.stretch) && next < CHORDS {
                times[next] += 1;
                before = Some(like.stretch);
            }
            best = best.max(fit);
        }
        let (mut most, mut votes) = (0, 0.0);
        for chord in 0..CHORDS {
            let sum = sums[chord] + THEORY * usually[chord];
            if chord % 12 != now.chord % 12 && sum > votes {
                (most, votes) = (chord, sum);
            }
        }
        let track = self.hits / self.tries;
        self.guess = Some(Guess {
            chord: most,
            at: frame as i64 + self.wait(most, sums[most], now.frames()),
            sure: best >= SURE_FIT
                && votes / (all + THEORY) >= SURE_VOTES
                && track >= SURE_TRACK
                && times[most] >= SURE_TIMES,
        });
        if self.said.is_none_or(|(_, after)| after != last) && now.frames() > SHORTEST {
            self.said = Some((most, last));
        }
    }

    /// Compares the guess before with the chord that came.
    fn check(&mut self, last: usize, now: &Stretch) {
        let Some((said, after)) = self.said else {
            return;
        };
        if last == after + 1 && now.frames() > SHORTEST {
            self.hits *= TRACK_MEMORY;
            self.tries = self.tries * TRACK_MEMORY + 1.0;
            if said == now.chord {
                self.hits += 1.0;
            }
        }
    }

    /// In how many frames the chord comes: the middle one of the votes for it, or as long as a chord
    /// lasts often when nobody voted.
    fn wait(&self, next: usize, votes: f64, lasted: i64) -> i64 {
        if votes == 0.0 {
            return (OFTEN_LASTS - lasted).max(1);
        }
        // Half of the votes come before the middle one. The frames ahead are few, so it counts up.
        let until = |ahead: i64| {
            let early = self
                .votes
                .iter()
                .filter(|vote| vote.chord == next && vote.ahead <= ahead);
            early.fold(0.0, |sum, vote| sum + vote.weight)
        };
        (1..)
            .find(|&ahead| until(ahead) * 2.0 >= votes * (1.0 - 1e-9))
            .unwrap_or(1)
    }
}

/// Returns the frame in which the chord of a place ended, and the chord that came then. Another third
/// on the same root is no other chord for a player, and often a slip.
fn after(like: &Place, settled: &History) -> Option<(i64, usize)> {
    if like.stretch + 1 >= settled.count || like.stretch < settled.first() {
        return None;
    }
    let same = |&then: &usize| {
        let chord = settled.at(then).chord;
        chord < CHORDS && chord % 12 == like.chord % 12
    };
    let then = (like.stretch + 1..settled.count - 1)
        .find(|then| !same(then))
        .unwrap_or(settled.count - 1);
    Some((settled.at(then).first, settled.at(then).chord))
}

/// Keeps a guess in the future of a place: a chord that is late comes next, not before.
pub(super) const LATE_BY: Nanos = 100_000_000;
