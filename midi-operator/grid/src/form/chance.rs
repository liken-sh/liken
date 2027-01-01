use std::hash::{BuildHasher, RandomState};

use super::{Form, Pick, Place};

/// Where a program gets its random numbers. A test gives its own.
pub trait Chance {
    /// A number from 0 to one below the limit.
    fn below(&mut self, limit: usize) -> usize;
}

impl<F: FnMut(usize) -> usize> Chance for F {
    fn below(&mut self, limit: usize) -> usize {
        self(limit)
    }
}

/// Marsaglia's xorshift, which needs no system call for a number.
pub struct Dice(u64);

impl Dice {
    /// The same seed gives the same numbers.
    pub fn new(seed: u64) -> Self {
        // Seeds beside each other shall begin differently, and 0 would give only zeros.
        Self(seed.wrapping_add(1).wrapping_mul(0x9E37_79B9_7F4A_7C15) | 1)
    }

    /// Other numbers each time. The standard library asks the kernel for random bytes to
    /// seed its hash maps, and this is their hash of nothing.
    pub fn from_the_system() -> Self {
        Self::new(RandomState::new().hash_one(()))
    }
}

impl Chance for Dice {
    fn below(&mut self, limit: usize) -> usize {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        (self.0 >> 11) as usize % limit
    }
}

/// What chance chose for a form. It stays until the longest circle is over, so that a
/// person recognizes a fill when it comes back.
pub struct Picks {
    began: Option<i64>, // the bar before the circle
    by_circle: Vec<usize>,
}

impl Picks {
    pub fn new(form: &Form) -> Self {
        Self {
            began: None,
            by_circle: vec![0; form.circles.len()],
        }
    }

    /// Chooses anew when a bar is in another longest circle than the last one.
    pub fn draw(&mut self, form: &Form, at: Place, chance: &mut dyn Chance) {
        let before = at.before_in(form.longest).count() as i64;
        let began = at.bar - 1 - before;
        if before > 0 && self.began == Some(began) {
            return;
        }
        self.began = Some(began);
        for (pick, circle) in self.by_circle.iter_mut().zip(&form.circles) {
            if let Some(play) = &circle.play
                && play.choices.len() > 1
                && play.pick != (Pick::InTurn { from_either: false })
            {
                *pick = chance.below(play.choices.len());
            }
        }
    }

    /// Lets the next bar choose anew.
    pub fn forget(&mut self) {
        self.began = None;
    }

    pub(super) fn of(&self, circle: usize) -> usize {
        self.by_circle[circle]
    }
}
