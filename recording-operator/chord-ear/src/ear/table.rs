//! What each note says about a chord.

use super::spectrum::NOTES_HEARD;

/// How much each note speaks for a major chord and for a minor one: 12 notes from the root up, the
/// same 12 in the bass, and last what the chord has before any sound.
pub(super) type Table = [[f64; NOTES_HEARD + 1]; 2];

/// It comes from music that a program made up: guitars, keyboards, a bass, drums, and a voice, with
/// chords drawn at random.
#[rustfmt::skip]
pub(super) const LEARNED: Table = [
    [
        3.89, -1.13, -0.59, -2.08, 3.32, -1.40, -0.53, 2.46, -1.06, -1.37, -0.63, -0.89,
        3.44, -0.19, -0.69, -1.24, 0.66, -0.30, -0.50, 1.56, -1.23, -0.99, 0.07, -0.58,
        0.08,
    ],
    [
        3.91, -1.16, -0.40, 3.49, -2.07, -1.79, -0.51, 2.51, -1.62, -1.29, 0.13, -1.21,
        3.62, -0.41, -0.68, 0.64, -1.49, -0.24, -0.48, 1.77, -0.86, -1.49, -0.12, -0.27,
        -0.08,
    ],
];
