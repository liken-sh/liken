use std::fmt::{self, Display, Formatter};
use std::str::FromStr;

use crate::kinds::KINDS;
use crate::steps::Steps;
use crate::{Chord, Fifth, Pitch, Third};

/// The notes without a sharp or a flat, and their half steps above C.
const LETTERS: [(char, u8); 7] = [
    ('C', 0),
    ('D', 2),
    ('E', 4),
    ('F', 5),
    ('G', 7),
    ('A', 9),
    ('B', 11),
];

/// The usual names of the roots. A minor chord has C# and G#, and a major one Db
/// and Ab.
const SHARP: [&str; 12] = [
    "C", "C#", "D", "Eb", "E", "F", "F#", "G", "G#", "A", "Bb", "B",
];
const FLAT: [&str; 12] = [
    "C", "Db", "D", "Eb", "E", "F", "F#", "G", "Ab", "A", "Bb", "B",
];

/// How many letters lie between two notes, by their half steps. The third of A is a C,
/// so A/C# has no Db.
const LETTERS_UP: [usize; 12] = [0, 1, 1, 2, 2, 3, 4, 4, 4, 5, 6, 6];

/// A text that is no name of a chord.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct NoChord(String);

impl Display for NoChord {
    fn fmt(&self, f: &mut Formatter) -> fmt::Result {
        write!(
            f,
            "{:?} isn't a chord: want a letter from A to G, # or b after it if it needs one, and what kind of chord it is, as in Am, F#m7, C/E, or A5",
            self.0
        )
    }
}

impl std::error::Error for NoChord {}

/// Reads a name such as Am, F#m7, C/E, or A5. A chord without a third has a 5, because A
/// is A major.
impl FromStr for Chord {
    type Err = NoChord;

    fn from_str(name: &str) -> Result<Self, NoChord> {
        read(name).ok_or_else(|| NoChord(name.to_owned()))
    }
}

fn read(name: &str) -> Option<Chord> {
    let (above, below) = parts(name);
    let (root, rest) = pitch(above)?;
    let kind = KINDS.iter().find(|kind| kind.0 == rest)?;
    let bass = match below {
        Some(below) => pitch(below).filter(|(_, rest)| rest.is_empty())?.0,
        None => root,
    };
    let (third, fifth, seventh) = kind.steps();
    Some(Chord {
        root,
        bass,
        third,
        fifth,
        seventh,
    })
}

/// The text before the first slash, and the one after it.
fn parts(name: &str) -> (&str, Option<&str>) {
    match name.split_once('/') {
        Some((above, below)) => (above, Some(below)),
        None => (name, None),
    }
}

/// Reads the note at the beginning of a text, and returns the rest too.
fn pitch(text: &str) -> Option<(Pitch, &str)> {
    let (_, half_steps) = LETTERS
        .iter()
        .find(|(letter, _)| text.starts_with(*letter))?;
    let (letter, rest) = (Pitch::of(*half_steps), &text[1..]);
    if let Some(rest) = rest.strip_prefix('#') {
        return Some((letter.up(1), rest));
    }
    if let Some(rest) = rest.strip_prefix('b') {
        return Some((letter.up(11), rest));
    }
    Some((letter, rest))
}

/// Says whether the name of a chord can begin with the text, as while somebody types
/// it. Every name begins with an empty text.
pub fn begins(text: &str) -> bool {
    if text.is_empty() {
        return true;
    }
    let (above, below) = parts(text);
    let Some((_, kind)) = pitch(above) else {
        return false;
    };
    match below {
        None => KINDS.iter().any(|each| each.0.starts_with(kind)),
        Some(below) => {
            KINDS.iter().any(|each| each.0 == kind)
                && (below.is_empty() || pitch(below).is_some_and(|(_, rest)| rest.is_empty()))
        }
    }
}

/// Writes a name that the chord reads as. A chord that has none gets the nearest one.
impl Display for Chord {
    fn fmt(&self, f: &mut Formatter) -> fmt::Result {
        let names = match self.third {
            Some(Third::Major | Third::Fourth) => FLAT,
            _ => SHARP,
        };
        let root = names[usize::from(self.root.half_steps())];
        write!(f, "{root}{}", self.kind())?;
        if self.bass != self.root {
            write!(f, "/{}", self.bass_after(root))?;
        }
        Ok(())
    }
}

impl Chord {
    fn kind(&self) -> &'static str {
        let nearest: [Steps; 3] = [
            (self.third, self.fifth, self.seventh),
            (self.third, self.fifth, None),
            (self.third, Some(Fifth::Perfect), None),
        ];
        nearest
            .iter()
            .find_map(|steps| KINDS.iter().find(|kind| kind.steps() == *steps))
            .map_or("5", |kind| kind.0)
    }

    /// The name of the lowest note of a chord whose root has a name.
    fn bass_after(&self, root: &str) -> String {
        let from = LETTERS
            .iter()
            .position(|(letter, _)| root.starts_with(*letter));
        let up = LETTERS_UP[usize::from(self.bass.above(self.root))];
        let (letter, half_steps) = LETTERS[(from.unwrap_or(0) + up) % LETTERS.len()];
        match self.bass.above(Pitch::of(half_steps)) {
            0 => format!("{letter}"),
            1 => format!("{letter}#"),
            11 => format!("{letter}b"),
            _ => SHARP[usize::from(self.bass.half_steps())].to_owned(),
        }
    }
}
