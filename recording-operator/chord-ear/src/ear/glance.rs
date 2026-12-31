//! Names a chord from the sound since a strike alone. The filter needs some more frames until it
//! believes in a change, because it doesn't know when one came.

use super::Ear;
use super::filter::{CHORDS, NO_CHORD};
use super::history::Stretch;
use super::notes::fit;
use super::spectrum::{BINS, EAR_RATE, HOP, hann, retune, whiten};
use super::timeline::Timeline;

// The first glance is this long after a strike, and there's one more each GLANCE_HOP until GLANCES.
// Before that, the window is too short to tell low notes apart.
const FIRST_GLANCE: usize = EAR_RATE * 18 / 100;
const GLANCE_HOP: usize = EAR_RATE * 2 / 100;
const GLANCES: usize = 9;

/// The chance for a glance that the strike began another chord. The sound since then says more than
/// what was there before.
const STRUCK_CHANGE: f64 = 0.9;

// A glance has to be this sure of the root, and as many of them one after the other, before anybody
// reads it.
const GLANCE_ROOT: f64 = 0.7;
const GLANCE_AGAIN: usize = 2;

/// How many frames after a strike the filter says whether a glance was right. In a band, a drum or a
/// voice is often what was struck, so strikes count only while PROVES_ENOUGH of the last glances with
/// a new root came true. PROOFS is how many those are, more or less, and BEGAN_WITH the share of them
/// that is right at the start.
const PROVES_AFTER: usize = 12;
const PROVES_ENOUGH: f64 = 0.7;
const PROOFS: f64 = 10.0;
const BEGAN_WITH: f64 = 0.9;

/// How many changes wait until the filter has judged them.
const CLAIMS: usize = 4;

/// Another root that a glance found.
#[derive(Clone, Copy, Default)]
struct Claim {
    root: usize,
    frame: usize,
    open: bool,
}

/// What a glance said that was sure enough.
#[derive(Clone, Copy)]
pub(super) struct Seen {
    pub chord: Stretch,
    /// The sample of its strike.
    pub began: u64,
}

pub(super) struct Glance {
    shapes: Vec<Vec<f64>>,
    /// The sample of the newest strike.
    struck: u64,
    /// The next look.
    next: usize,
    /// How many frames were over at the strike.
    frames: usize,

    chord: usize,
    same: usize,

    /// The last one. It stays while the next strike is looked at.
    pub seen: Option<Seen>,

    /// The last changes that a glance saw.
    claimed: [Claim; CLAIMS],
    claims: usize,
    right: f64,
    count: f64,
}

impl Glance {
    pub fn new() -> Self {
        let shape = |look: usize| {
            let size = FIRST_GLANCE + look * GLANCE_HOP;
            (0..size)
                .map(|at| hann(size, at) * 2.0 / size as f64)
                .collect()
        };
        Self {
            shapes: (0..GLANCES).map(shape).collect(),
            struck: 0,
            next: GLANCES,
            frames: 0,
            chord: 0,
            same: 0,
            seen: None,
            claimed: [Claim::default(); CLAIMS],
            claims: 0,
            right: BEGAN_WITH * PROOFS / 2.0,
            count: PROOFS / 2.0,
        }
    }

    pub fn reset(&mut self) {
        (self.next, self.seen) = (GLANCES, None);
        self.claimed = [Claim::default(); CLAIMS];
        (self.right, self.count) = (BEGAN_WITH * PROOFS / 2.0, PROOFS / 2.0);
    }

    /// Whether the last glances came true.
    pub fn believed(&self) -> bool {
        self.right >= PROVES_ENOUGH * self.count
    }

    /// Keeps a change until the filter can say whether it was one.
    fn claim(&mut self, root: usize, frame: usize) {
        let last = &mut self.claimed[(self.claims + CLAIMS - 1) % CLAIMS];
        if last.open && last.frame == frame {
            last.root = root;
            return;
        }
        self.claimed[self.claims % CLAIMS] = Claim {
            root,
            frame,
            open: true,
        };
        self.claims += 1;
    }

    /// Compares the claims with what the filter thinks now.
    pub fn prove(&mut self, names: &Timeline) {
        for claim in &mut self.claimed {
            if !claim.open || names.count <= claim.frame + PROVES_AFTER {
                continue;
            }
            claim.open = false;
            self.count = self.count * (1.0 - 1.0 / PROOFS) + 1.0;
            self.right *= 1.0 - 1.0 / PROOFS;
            if names.chord_of(claim.frame + PROVES_AFTER / 2) % 12 == claim.root {
                self.right += 1.0;
            }
        }
    }

    /// Begins again with a sample.
    pub fn strike(&mut self, sample: u64) {
        (self.struck, self.frames, self.next, self.same) = (sample, sample as usize / HOP, 0, 0);
    }

    /// Whether it's time for the next look.
    pub fn due(&self, sample: u64) -> bool {
        self.next < GLANCES
            && sample - self.struck >= (FIRST_GLANCE + self.next * GLANCE_HOP) as u64
    }
}

impl Ear {
    /// Names the chord of the sound since the strike.
    pub(super) fn look(&mut self) {
        let glance = &mut self.glance;
        let shape = &glance.shapes[glance.next];
        glance.next += 1;
        let mut raw = [0.0; BINS];
        self.long
            .measure_with(shape, &self.ring, self.at, &mut raw, 0..BINS);
        let heard = fit(&whiten(&retune(&raw, self.tuning.now())));
        self.alone.struck(&heard.classes);
        let fits = super::score(&heard.notes);
        let likely = self
            .filter
            .expect(glance.frames.checked_sub(1), STRUCK_CHANGE, &fits);
        let mut best = 0;
        for chord in 0..CHORDS {
            if likely[chord] > likely[best] {
                best = chord;
            }
        }
        let root = likely[best % 12] + likely[best % 12 + 12];
        if best % 12 != glance.chord % 12 || root < GLANCE_ROOT {
            glance.same = 0;
        }
        glance.chord = best;
        if root < GLANCE_ROOT || self.alone.now() {
            return;
        }
        glance.same += 1;
        if glance.same < GLANCE_AGAIN {
            return;
        }
        glance.seen = Some(Seen {
            chord: Stretch {
                chord: best,
                first: 0,
                end: 1,
                root,
                name: likely[best],
            },
            began: glance.struck,
        });
        let last = self
            .names
            .now
            .last()
            .map(|last| self.names.now.at(last).chord);
        if last.is_some_and(|last| last != NO_CHORD && last % 12 != best % 12) {
            glance.claim(best % 12, glance.frames);
        }
    }
}
