use crate::pitches::Pitches;
use crate::steps::*;
use crate::{Chord, Fifth, Pitch, Seventh, Third};

use Form::{Bare, Second, Whole};

/// A chord without its root, by its third, its fifth, its seventh, and the keys that
/// make it.
pub(crate) struct Shape(Option<Third>, Fifth, Option<Seventh>, Form);

/// What the keys of a shape have, compared with its chord.
#[derive(Clone, Copy, PartialEq, Eq)]
enum Form {
    /// The same notes.
    Whole,
    /// One more, two half steps above the root. A chord leaves it out, also in a sus2,
    /// which has no third.
    Second,
    /// No fifth, as people leave it out of a seventh chord.
    Bare,
}

/// The simpler names are first. When the lowest key doesn't decide, the first
/// shape that fits does: Am7 before C6, and sus4 before sus2.
pub(crate) const SHAPES: [Shape; 22] = [
    Shape(MAJOR, PERFECT, TRIAD, Whole),
    Shape(MINOR, PERFECT, TRIAD, Whole),
    Shape(MINOR, FLAT, TRIAD, Whole),
    Shape(MAJOR, SHARP, TRIAD, Whole),
    Shape(FOURTH, PERFECT, TRIAD, Whole),
    Shape(NO_THIRD, PERFECT, TRIAD, Second),
    Shape(MAJOR, PERFECT, SEVENTH, Whole),
    Shape(MAJOR, PERFECT, MAJOR_SEVENTH, Whole),
    Shape(MINOR, PERFECT, SEVENTH, Whole),
    Shape(MINOR, PERFECT, MAJOR_SEVENTH, Whole),
    Shape(MINOR, FLAT, SEVENTH, Whole),
    Shape(MINOR, FLAT, SIXTH, Whole),
    Shape(MAJOR, SHARP, SEVENTH, Whole),
    Shape(MAJOR, SHARP, MAJOR_SEVENTH, Whole),
    Shape(FOURTH, PERFECT, SEVENTH, Whole),
    Shape(NO_THIRD, PERFECT, SEVENTH, Second),
    Shape(MAJOR, PERFECT, SIXTH, Whole),
    Shape(MINOR, PERFECT, SIXTH, Whole),
    Shape(MAJOR, PERFECT, SEVENTH, Bare),
    Shape(MAJOR, PERFECT, MAJOR_SEVENTH, Bare),
    Shape(MINOR, PERFECT, SEVENTH, Bare),
    Shape(MINOR, PERFECT, MAJOR_SEVENTH, Bare),
];

/// How many of the shapes, from the first one, have three notes with a third.
pub(crate) const TRIADS: usize = 4;

/// Chords that [`extended`](crate::find) would find on another of their notes,
/// each with one more note, in half steps above the root. When the root is the
/// lowest key, it decides. The last two have no such note, so it's the root.
pub(crate) const ON_THE_LOWEST_KEY: [(Shape, u8); 5] = [
    // A major seventh with a thirteenth, and A minor with C at the bottom.
    (Shape(MAJOR, PERFECT, MAJOR_SEVENTH, Whole), 9),
    (Shape(MINOR, FLAT, SEVENTH, Whole), 5),
    (Shape(MINOR, FLAT, SIXTH, Whole), 5),
    (Shape(FOURTH, PERFECT, SIXTH, Second), 0),
    (Shape(MAJOR, FLAT, SEVENTH, Second), 0),
];

impl Shape {
    /// The notes of the shape on a root.
    pub(crate) fn on(&self, root: Pitch) -> Pitches {
        let &Self(third, fifth, seventh, form) = self;
        let steps = 1
            | u16::from(form == Second) << 2
            | third.map_or(0, |third| 1 << third as u8)
            | u16::from(form != Bare) << fifth as u8
            | seventh.map_or(0, |seventh| 1 << seventh as u8);
        Pitches::on(root, steps)
    }

    pub(crate) fn chord(&self, root: Pitch) -> Chord {
        let &Self(third, fifth, seventh, _) = self;
        Chord {
            root,
            bass: root,
            third,
            fifth: Some(fifth),
            seventh,
        }
    }
}
