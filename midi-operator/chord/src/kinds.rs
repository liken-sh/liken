use crate::steps::*;
use crate::{Fifth, Seventh, Third};

#[cfg(test)]
mod tests;

/// What comes after the root in the name of a chord, and the third, the fifth, and the
/// seventh that it means.
pub(crate) struct Kind(
    pub(crate) &'static str,
    Option<Third>,
    Fifth,
    Option<Seventh>,
);

impl Kind {
    pub(crate) fn steps(&self) -> Steps {
        let &Self(_, third, fifth, seventh) = self;
        (third, Some(fifth), seventh)
    }
}

/// Several names can have the same notes, and a chord is written with the first.
/// deploy/recorders-crd.yaml of recording-operator has the same list, and a test
/// compares them.
pub(crate) const KINDS: [Kind; 47] = [
    Kind("", MAJOR, PERFECT, TRIAD),
    Kind("m", MINOR, PERFECT, TRIAD),
    Kind("5", NO_THIRD, PERFECT, TRIAD),
    Kind("7", MAJOR, PERFECT, SEVENTH),
    Kind("m7", MINOR, PERFECT, SEVENTH),
    Kind("maj7", MAJOR, PERFECT, MAJOR_SEVENTH),
    Kind("mmaj7", MINOR, PERFECT, MAJOR_SEVENTH),
    Kind("6", MAJOR, PERFECT, SIXTH),
    Kind("m6", MINOR, PERFECT, SIXTH),
    Kind("sus4", FOURTH, PERFECT, TRIAD),
    Kind("sus2", SECOND, PERFECT, TRIAD),
    Kind("7sus4", FOURTH, PERFECT, SEVENTH),
    Kind("7sus2", SECOND, PERFECT, SEVENTH),
    Kind("6sus4", FOURTH, PERFECT, SIXTH),
    Kind("dim", MINOR, FLAT, TRIAD),
    Kind("dim7", MINOR, FLAT, SIXTH),
    Kind("m7b5", MINOR, FLAT, SEVENTH),
    Kind("aug", MAJOR, SHARP, TRIAD),
    Kind("7#5", MAJOR, SHARP, SEVENTH),
    Kind("maj7#5", MAJOR, SHARP, MAJOR_SEVENTH),
    Kind("7b5", MAJOR, FLAT, SEVENTH),
    Kind("7no3", NO_THIRD, PERFECT, SEVENTH),
    // Other names of the same chords.
    Kind("maj", MAJOR, PERFECT, TRIAD),
    Kind("min", MINOR, PERFECT, TRIAD),
    Kind("min7", MINOR, PERFECT, SEVENTH),
    Kind("M7", MAJOR, PERFECT, MAJOR_SEVENTH),
    Kind("sus", FOURTH, PERFECT, TRIAD),
    Kind("7sus", FOURTH, PERFECT, SEVENTH),
    Kind("+", MAJOR, SHARP, TRIAD),
    Kind("aug7", MAJOR, SHARP, SEVENTH),
    // A Chord has nothing above the seventh, so these lose it.
    Kind("add9", MAJOR, PERFECT, TRIAD),
    Kind("madd9", MINOR, PERFECT, TRIAD),
    Kind("69", MAJOR, PERFECT, SIXTH),
    Kind("m69", MINOR, PERFECT, SIXTH),
    Kind("9", MAJOR, PERFECT, SEVENTH),
    Kind("m9", MINOR, PERFECT, SEVENTH),
    Kind("maj9", MAJOR, PERFECT, MAJOR_SEVENTH),
    Kind("9sus4", FOURTH, PERFECT, SEVENTH),
    Kind("7b9", MAJOR, PERFECT, SEVENTH),
    Kind("7#9", MAJOR, PERFECT, SEVENTH),
    Kind("7#11", MAJOR, PERFECT, SEVENTH),
    Kind("maj7#11", MAJOR, PERFECT, MAJOR_SEVENTH),
    Kind("11", MAJOR, PERFECT, SEVENTH),
    Kind("m11", MINOR, PERFECT, SEVENTH),
    Kind("13", MAJOR, PERFECT, SEVENTH),
    Kind("m13", MINOR, PERFECT, SEVENTH),
    Kind("maj13", MAJOR, PERFECT, MAJOR_SEVENTH),
];
