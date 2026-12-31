//! How often chords come in a key, and what follows them.
//!
//! These come from how songs are made, not from counting songs. A chord is written as its distance
//! from the root of the major key, and a minor chord has 12 more. A song in a minor key has the
//! chords of its relative major, so vi is its home.

use std::sync::LazyLock;

use super::filter::CHORDS;

/// How often a chord comes that isn't in the list below.
const UNUSUAL: f64 = 0.004;

/// The share of changes that keep to no rule.
const ANY_WAY: f64 = 0.02;

const OFTEN: [(usize, f64); 15] = [
    (0, 0.24),
    (7, 0.18),
    (5, 0.17),
    (12 + 9, 0.13),
    (12 + 2, 0.07),
    (12 + 4, 0.05),
    (10, 0.03),
    (2, 0.025),
    (4, 0.02),
    (9, 0.02),
    (3, 0.012),
    (8, 0.012),
    (12 + 5, 0.012),
    (12 + 7, 0.01),
    (12, 0.01),
];

#[rustfmt::skip]
const LEADS: [(usize, usize, f64); 16] = [
    (7, 0, 2.0), (5, 0, 1.5), (5, 7, 1.5), (0, 5, 1.5), (0, 7, 1.3), // I, IV, and V
    (12 + 2, 7, 3.0), (12 + 9, 5, 2.0), (12 + 4, 12 + 9, 1.5), (12 + 4, 5, 1.5), // the minor ones
    (4, 12 + 9, 4.0), (2, 7, 3.0), (9, 12 + 2, 3.0), // dominants of other chords
    (10, 5, 2.5), (8, 10, 4.0), (3, 5, 2.0), (12 + 5, 0, 2.0), // borrowed ones
];

pub(super) struct Keys {
    /// How often each chord comes in a key: I, V, IV and vi most, then ii and iii, then what songs
    /// borrow, such as bVII in rock and II, III, and VI on the way to V, vi, and ii.
    pub usual: [f64; CHORDS],
    /// What comes after a chord when it changes: the usual ones, and more often those to which it
    /// leads.
    pub follows: [[f64; CHORDS]; CHORDS],
}

pub(super) static KEYS: LazyLock<Keys> = LazyLock::new(|| {
    let mut usual = [UNUSUAL; CHORDS];
    for (chord, often) in OFTEN {
        usual[chord] = often;
    }
    let sum: f64 = usual.iter().sum();
    let usual = usual.map(|often| often / sum);
    let mut follows = [usual; CHORDS];
    for (from, to, more) in LEADS {
        follows[from][to] *= more;
    }
    for (from, row) in follows.iter_mut().enumerate() {
        row[from] = 0.0;
        let sum: f64 = row.iter().sum();
        *row = row.map(|often| often / sum * (1.0 - ANY_WAY) + ANY_WAY / CHORDS as f64);
        row[from] = 0.0;
    }
    Keys { usual, follows }
});
