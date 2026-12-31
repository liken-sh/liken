//! The chords one after the other.

use super::beats::{CLEAR_AFTER, FRAME_TIME};
use super::filter::{CHORDS, NO_CHORD};
use super::{Chord, Heard, MOST_HEARD, Third};
use crate::net::{Sure, SureNext};
use crate::{Nanos, SECOND};

/// How many chords the ear keeps, about 20 minutes of a song.
const REMEMBERED: usize = 512;

/// How many frames a chord lasts at least. One that's shorter is a slip of the ear, and the chord
/// before goes on.
pub(super) const SHORTEST: i64 = 4;

// How likely the root and the third have to be, on average over the frames of a chord, so that 9 of
// 10 such chords were right in the songs of our tests.
const SURE_OF_ROOT: f64 = 0.9;
const SURE_OF_THIRD: f64 = 0.92;

/// Where the ear is lost for a while, one clear chord isn't sure either. So the roots of the last
/// 16 s have to be likely too, on average. That keeps it quiet in most jazz.
const SURE_LATELY: f64 = 0.85;
const LATELY_LASTS: i64 = 160;

/// A net can have a limit for the last minute too. In a style that it doesn't know, such as jazz,
/// it's often sure for a while.
const LONGER_LASTS: i64 = 600;

/// A net can have a limit for how often the chords changed in the last 40 s.
const BUSY_LASTS: i64 = 400;

// Live, a new chord waits this many frames before anybody reads it: fewer when it's clear.
const CLEAR_HOLDS: i64 = 3;
const CLEAR_ROOT: f64 = 0.75;
const UNCLEAR_HOLDS: i64 = 5;

/// What has to be true before a chord is sure, without a limit that is 0 where it means the usual
/// one.
#[derive(Clone, Copy)]
pub(super) struct Limits {
    pub root: f64,
    pub third: f64,
    pub lately: f64,
    pub longer: f64,
    pub next: SureNext,
}

impl From<Sure> for Limits {
    fn from(own: Sure) -> Self {
        let or = |own: f64, usual: f64| if own == 0.0 { usual } else { own };
        let (root, lately) = (or(own.root, SURE_OF_ROOT), or(own.lately, SURE_LATELY));
        let next = own.next.unwrap_or(SureNext {
            lately,
            longer: own.longer,
            ..SureNext::default()
        });
        let next = SureNext {
            root: or(next.root, root),
            ..next
        };
        Self {
            root,
            third: or(own.third, SURE_OF_THIRD),
            lately,
            longer: own.longer,
            next,
        }
    }
}

/// A chord with the frames in which it was heard, from `first` to before `end`.
#[derive(Clone, Copy, Default)]
pub(super) struct Stretch {
    pub chord: usize,
    pub first: i64,
    pub end: i64,
    /// The sums of how likely its root and its name were.
    pub root: f64,
    pub name: f64,
}

impl Stretch {
    pub fn frames(&self) -> i64 {
        self.end - self.first
    }

    pub fn from(&self) -> Nanos {
        time_of(self.first)
    }

    pub fn sure_root(&self, limit: f64) -> bool {
        self.root >= limit * self.frames() as f64
    }

    /// This is about the third alone, whatever the root is.
    pub fn sure_third(&self, limit: f64) -> bool {
        self.name >= limit * self.root
    }

    /// Whether a chord that has just begun is worth showing: after a moment when it's clear, and
    /// after a longer one in any case.
    pub fn holds(&self) -> bool {
        let frames = self.frames();
        frames >= UNCLEAR_HOLDS || frames >= CLEAR_HOLDS && self.root >= CLEAR_ROOT * frames as f64
    }

    /// The chord under its most likely name.
    pub fn named(&self) -> Heard {
        let third = if self.chord >= 12 {
            Third::Minor
        } else {
            Third::Major
        };
        let chord = Chord {
            root: (self.chord % 12) as u8,
            third,
        };
        Heard {
            chord,
            from: self.from(),
            to: time_of(self.end),
            sure: false,
        }
    }
}

/// When somebody played what is clear in a frame.
fn time_of(frame: i64) -> Nanos {
    ((frame + 1 - CLEAR_AFTER) * FRAME_TIME).max(0)
}

/// The last chords.
#[derive(Clone)]
pub(super) struct History {
    ring: Vec<Stretch>,
    pub count: usize,
    pub limits: Limits,
}

impl History {
    pub fn new(limits: Limits) -> Self {
        Self {
            ring: vec![Stretch::default(); REMEMBERED],
            count: 0,
            limits,
        }
    }

    /// Takes all that another one has, into the space that this one has.
    pub fn take(&mut self, other: &Self) {
        self.ring.copy_from_slice(&other.ring);
        self.count = other.count;
    }

    pub fn at(&self, i: usize) -> &Stretch {
        &self.ring[i % REMEMBERED]
    }

    fn at_mut(&mut self, i: usize) -> &mut Stretch {
        &mut self.ring[i % REMEMBERED]
    }

    /// The number of the oldest chord that is still there.
    pub fn first(&self) -> usize {
        self.count.saturating_sub(REMEMBERED)
    }

    /// The number of the newest chord.
    pub fn last(&self) -> Option<usize> {
        self.count.checked_sub(1)
    }

    /// Whether the roots of the last seconds and of the last minute, up to a chord, were as likely as
    /// the limits.
    pub fn clear(&self, i: usize, lately: f64, longer: f64) -> bool {
        self.likely(i, LATELY_LASTS, lately) && self.likely(i, LONGER_LASTS, longer)
    }

    fn likely(&self, i: usize, lasts: i64, limit: f64) -> bool {
        let end = self.at(i).end;
        let stretches = (self.first()..=i)
            .rev()
            .map(|from| self.at(from))
            .take_while(|s| end - s.end < lasts);
        let (sum, frames) = stretches
            .filter(|s| s.chord != NO_CHORD)
            .fold((0.0, 0), |(sum, frames), s| {
                (sum + s.root, frames + s.frames())
            });
        sum >= limit * frames as f64
    }

    /// How many chords a minute began in the last BUSY_LASTS frames, up to the start of one.
    fn changes(&self, i: usize) -> f64 {
        let end = self.at(i).first;
        let count = (self.first()..=i)
            .rev()
            .take_while(|&from| end - self.at(from).first < BUSY_LASTS)
            .count();
        count as f64 * (60 * SECOND / FRAME_TIME) as f64 / BUSY_LASTS as f64
    }

    /// Whether a person can rely on a chord that comes after the one that they hear.
    pub fn sure_next(&self, now: usize, i: usize) -> bool {
        let (limits, next) = (&self.limits.next, self.at(i));
        next.sure_root(limits.root)
            && self.at(now).sure_root(limits.present)
            && self.clear(i, limits.lately, limits.longer)
            && next.frames() as f64 >= limits.heard * (SECOND / FRAME_TIME) as f64
            && (limits.changes == 0.0 || self.changes(i) <= limits.changes)
    }

    /// Puts a frame at the end. The chord before it goes on, or it's over. When it was only a slip,
    /// its frames belong to the chord before that.
    pub fn add(&mut self, frame: &Stretch) {
        if self.count > self.first() + 1 {
            let slip = *self.at(self.count - 1);
            if slip.chord != frame.chord && slip.frames() < SHORTEST {
                self.at_mut(self.count - 2).end = slip.end;
                self.count -= 1;
            }
        }
        if self.count > self.first() {
            let last = self.at_mut(self.count - 1);
            if last.chord == frame.chord {
                last.end = frame.end;
                last.root += frame.root;
                last.name += frame.name;
                return;
            }
        }
        *self.at_mut(self.count) = *frame;
        self.count += 1;
    }

    /// A chord as a person reads it.
    pub fn heard(&self, i: usize) -> Heard {
        let (s, limits) = (self.at(i), &self.limits);
        let mut out = s.named();
        out.sure = self.clear(i, limits.lately, limits.longer) && s.sure_root(limits.root);
        if !s.sure_third(limits.third) {
            out.chord.third = self.third_of(i);
        }
        out
    }

    /// The third that the same root had whenever it was clear, because songs come back to their
    /// chords. When it had both, or was clear only once, the name has no third.
    fn third_of(&self, i: usize) -> Third {
        let root = self.at(i).chord % 12;
        let from = self.first().max(i.saturating_sub(MOST_HEARD));
        let same = |s: &&Stretch| {
            s.chord < CHORDS
                && s.chord % 12 == root
                && s.sure_root(self.limits.root)
                && s.sure_third(self.limits.third)
        };
        let clear = (from..i).map(|before| self.at(before)).filter(same);
        let (major, minor) = clear.fold((0, 0), |(major, minor), s| {
            if s.chord < 12 {
                (major + 1, minor)
            } else {
                (major, minor + 1)
            }
        });
        match (major, minor) {
            (2.., 0) => Third::Major,
            (0, 2..) => Third::Minor,
            _ => Third::None,
        }
    }
}
