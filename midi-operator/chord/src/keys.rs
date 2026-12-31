use crate::pitches::Pitches;
use crate::{Chord, Pitch, find};

/// The keys that are down, by their MIDI notes from 0 to 127. A higher number is no
/// MIDI note, and the methods ignore it.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct Keys(u128);

const NOTES: u8 = 128;

impl Keys {
    pub fn press(&mut self, note: u8) {
        if note < NOTES {
            self.0 |= 1 << note;
        }
    }

    pub fn release(&mut self, note: u8) {
        if note < NOTES {
            self.0 &= !(1 << note);
        }
    }

    pub fn holds(&self, note: u8) -> bool {
        note < NOTES && self.0 & 1 << note != 0
    }

    pub fn is_empty(&self) -> bool {
        self.0 == 0
    }

    /// The MIDI notes of the keys, from the lowest one up.
    pub fn iter(&self) -> impl Iterator<Item = u8> + use<> {
        let mut left = self.0;
        std::iter::from_fn(move || {
            let lowest = u8::try_from(left.trailing_zeros()).ok()?;
            left &= left.checked_sub(1)?;
            Some(lowest)
        })
    }

    /// How many different notes the keys are. Octaves are the same note.
    pub fn notes(&self) -> usize {
        self.iter().map(Pitch::of).collect::<Pitches>().len()
    }

    /// What the keys mean, or nothing for a melody and for keys that are no chord.
    pub fn chord(&self) -> Option<Chord> {
        // Not a Vec, because the bass asks between two notes, and an allocation can wait.
        let mut held = [0; NOTES as usize];
        let mut count = 0;
        for note in self.iter() {
            held[count] = note;
            count += 1;
        }
        find::chord(&held[..count])
    }
}

impl FromIterator<u8> for Keys {
    fn from_iter<T: IntoIterator<Item = u8>>(notes: T) -> Self {
        let mut keys = Self::default();
        notes.into_iter().for_each(|note| keys.press(note));
        keys
    }
}
