//! How dark one band is at its darkest. It takes the first need of a scene
//! as fast as the overlay fades in. After that it holds, and a brighter
//! scene raises it slowly, so a cut never makes it flicker. A need that is
//! late to arrive replaces the guess that stood in for it, also slowly.

/// The most that a band hides. It puts white at the grey where the
/// overlay's quiet words still have a contrast of 4.5.
pub const MOST: f32 = 0.62;

/// The strength for a film with no thumbnails, whose scene is unknown. It
/// is about what a bright scene needs.
pub const FIXED: f32 = 0.5;

/// How many ticks of a summon wait for the first thumbnail, half a second,
/// before the band takes `FIXED`.
const PATIENCE: u32 = 30;

/// A first need is taken in this many ticks, inside the overlay's own fade
/// when its thumbnail is quick to read.
const TAKE: f32 = 8.0;

/// A change that the viewer can see, from nothing to `MOST` or back, takes
/// three seconds.
const SLOW: f32 = MOST / 180.0;

#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct Strength {
    value: f32,
    /// The highest need so far, or `None` before the first one.
    goal: Option<f32>,
    /// How far each tick moves toward the goal.
    pace: f32,
    waited: u32,
    /// Whether the goal is `FIXED` because the need is not known.
    guessed: bool,
}

impl Strength {
    pub fn value(self) -> f32 {
        self.value
    }

    pub fn need(&mut self, need: f32) {
        let need = need.clamp(0.0, MOST);
        match self.goal {
            None => {
                self.goal = Some(need);
                self.pace = need / TAKE;
            }
            Some(goal) if need > goal || self.guessed => {
                self.goal = Some(need);
                self.pace = SLOW;
            }
            Some(_) => {}
        }
        self.guessed = false;
    }

    /// Takes `FIXED` in place of a need that is not known. A need that is
    /// already held stays, and the next one replaces the guess.
    pub fn guess(&mut self) {
        if self.goal.is_none() {
            self.need(FIXED);
            self.guessed = true;
        }
    }

    pub fn moving(self) -> bool {
        self.goal != Some(self.value)
    }

    pub fn step(&mut self) {
        match self.goal {
            Some(goal) => {
                self.value += (goal - self.value).clamp(-self.pace, self.pace);
                if (goal - self.value).abs() < f32::EPSILON {
                    self.value = goal;
                }
            }
            None => {
                self.waited += 1;
                if self.waited >= PATIENCE {
                    self.guess();
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn after(mut strength: Strength, ticks: usize) -> f32 {
        for _ in 0..ticks {
            strength.step();
        }
        strength.value()
    }

    fn holding(need: f32) -> Strength {
        let mut strength = Strength::default();
        strength.need(need);
        while strength.moving() {
            strength.step();
        }
        strength
    }

    /// The strength after the first need, and after a second one has had a
    /// quarter of a second and ten seconds.
    #[test]
    fn a_later_need_only_raises_and_only_slowly() {
        for (first, second, soon, late) in [
            (0.4, 0.0, 0.4, 0.4),
            (0.4, 0.4, 0.4, 0.4),
            (0.0, 0.0, 0.0, 0.0),
            (0.2, 0.5, 0.252, 0.5),
            (0.0, 0.9, 0.052, MOST),
        ] {
            let mut strength = holding(first);
            assert_eq!(strength.value(), first);
            strength.need(second);
            assert!(
                (after(strength, 15) - soon).abs() < 0.001,
                "{first} to {second} is at {} soon after",
                after(strength, 15)
            );
            assert_eq!(after(strength, 600), late, "{first} to {second}");
        }
    }

    #[test]
    fn a_scene_that_is_never_read_gets_the_fixed_strength() {
        assert_eq!(after(Strength::default(), PATIENCE as usize - 1), 0.0);
        assert_eq!(after(Strength::default(), 60), FIXED);
    }

    /// A sheet on a slow disk can be read after the wait is over. The fixed
    /// strength was a guess, so the first need replaces it, slowly, and then
    /// holds.
    #[test]
    fn a_late_first_need_slowly_replaces_the_fixed_strength() {
        for (need, soon) in [(0.0, 0.448), (0.3, 0.448), (MOST, 0.552)] {
            let mut strength = Strength::default();
            for _ in 0..60 {
                strength.step();
            }
            strength.need(need);
            assert!((after(strength, 15) - soon).abs() < 0.001, "to {need}");
            assert_eq!(after(strength, 600), need);
            strength.need(0.0);
            assert_eq!(after(strength, 600), need, "{need} was not held");
        }
    }
}
