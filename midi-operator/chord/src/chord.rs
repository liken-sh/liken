use crate::Pitch;

/// What a bass has to know about a chord. Every value has a name, or a nearest
/// one, which [`to_string`](ToString::to_string) writes.
///
/// A chord has no ninth and nothing above it. The name `C9` reads as C7.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub struct Chord {
    pub root: Pitch,
    /// The lowest note. It's the root, unless the hand or the name asks for
    /// another one, as in C/E.
    pub bass: Pitch,
    /// A5 has none. A name such as Asus2 has a second here, but the keys of a sus2
    /// chord have none.
    pub third: Option<Third>,
    /// Only the numbers of a sender can leave it out. A name and the keys that
    /// somebody holds always have one.
    pub fifth: Option<Fifth>,
    pub seventh: Option<Seventh>,
}

/// The third, or the note that a sus chord has in its place. The numbers are half
/// steps above the root.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[repr(u8)]
pub enum Third {
    /// In a sus2.
    Second = 2,
    Minor = 3,
    Major = 4,
    /// In a sus4.
    Fourth = 5,
}

/// The fifth, in half steps above the root.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[repr(u8)]
pub enum Fifth {
    Diminished = 6,
    Perfect = 7,
    Augmented = 8,
}

/// The seventh, or the sixth in its place, in half steps above the root.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[repr(u8)]
pub enum Seventh {
    /// In a 6 and an m6. It's also the seventh of a diminished seventh chord.
    Sixth = 9,
    Minor = 10,
    Major = 11,
}

impl Chord {
    /// Reads the root, the bass, the third, the fifth, and the seventh, as the
    /// loop message of a MIDI clock has them. The root and the bass are half steps
    /// above C, and the others are half steps above the root, or 0 for none. It
    /// returns nothing when a number is none of these.
    pub fn from_numbers([root, bass, third, fifth, seventh]: [u8; 5]) -> Option<Self> {
        Some(Self {
            root: Pitch::new(root)?,
            bass: Pitch::new(bass)?,
            third: match third {
                0 => None,
                2 => Some(Third::Second),
                3 => Some(Third::Minor),
                4 => Some(Third::Major),
                5 => Some(Third::Fourth),
                _ => return None,
            },
            fifth: match fifth {
                0 => None,
                6 => Some(Fifth::Diminished),
                7 => Some(Fifth::Perfect),
                8 => Some(Fifth::Augmented),
                _ => return None,
            },
            seventh: match seventh {
                0 => None,
                9 => Some(Seventh::Sixth),
                10 => Some(Seventh::Minor),
                11 => Some(Seventh::Major),
                _ => return None,
            },
        })
    }

    /// Writes the numbers that [`from_numbers`](Self::from_numbers) reads.
    pub fn numbers(self) -> [u8; 5] {
        [
            self.root.half_steps(),
            self.bass.half_steps(),
            self.third.map_or(0, |third| third as u8),
            self.fifth.map_or(0, |fifth| fifth as u8),
            self.seventh.map_or(0, |seventh| seventh as u8),
        ]
    }
}
