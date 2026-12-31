/// A note without its octave.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub struct Pitch(u8);

impl Pitch {
    /// The pitch that lies some half steps above C, from 0 for C to 11 for B.
    pub const fn new(half_steps: u8) -> Option<Self> {
        if half_steps < 12 {
            Some(Self(half_steps))
        } else {
            None
        }
    }

    /// The pitch of a MIDI note.
    pub const fn of(note: u8) -> Self {
        Self(note % 12)
    }

    /// All pitches, from C to B.
    pub fn all() -> impl Iterator<Item = Self> {
        (0..12).map(Self)
    }

    /// The half steps above C.
    pub const fn half_steps(self) -> u8 {
        self.0
    }

    /// The pitch that lies some half steps above this one.
    pub const fn up(self, half_steps: u8) -> Self {
        Self((self.0 + half_steps % 12) % 12)
    }

    /// The half steps from another pitch up to this one, from 0 to 11.
    pub const fn above(self, other: Self) -> u8 {
        (self.0 + 12 - other.0) % 12
    }
}
