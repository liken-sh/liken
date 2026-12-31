use crate::Pitch;

/// A set of pitches, with a bit for each.
#[derive(Clone, Copy, PartialEq, Eq)]
pub(crate) struct Pitches(u16);

impl Pitches {
    pub(crate) const NONE: Self = Self(0);

    /// The pitches above a root, with a bit for each half step, from the root itself.
    pub(crate) fn on(root: Pitch, steps: u16) -> Self {
        let up = steps << root.half_steps();
        Self((up | steps >> (12 - root.half_steps())) & 0xFFF)
    }

    pub(crate) fn has(self, pitch: Pitch) -> bool {
        self.0 & 1 << pitch.half_steps() != 0
    }

    pub(crate) fn with(self, pitch: Pitch) -> Self {
        Self(self.0 | 1 << pitch.half_steps())
    }

    pub(crate) fn without(self, pitch: Pitch) -> Self {
        Self(self.0 & !(1 << pitch.half_steps()))
    }

    pub(crate) fn len(self) -> usize {
        self.0.count_ones() as usize
    }
}

impl FromIterator<Pitch> for Pitches {
    fn from_iter<T: IntoIterator<Item = Pitch>>(pitches: T) -> Self {
        pitches.into_iter().fold(Self::NONE, Self::with)
    }
}
