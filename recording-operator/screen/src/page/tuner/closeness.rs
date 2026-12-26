//! How close a note is, as the box around its letter shows it.

use crate::history::{ATTACK, Note};

/// The box is empty at this many cents.
const EMPTY: f64 = 50.0;

/// How long the box of a new note takes to fill, in seconds.
const FILLS: f64 = 0.3;

#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct Closeness {
    /// From 0 for an empty box to 1 for a full one.
    pub fill: f32,
    /// A sharp note fills the box from above and a flat one from below.
    pub sharp: bool,
    /// The note is in tune.
    pub solid: bool,
}

/// How close `note` is now, or was at its end. It follows the mean, because
/// a vibrato is in tune when its middle is.
pub fn closeness(note: &Note) -> Closeness {
    let now = note.last();
    let Some(cents) = note.mean(now) else {
        return Closeness::default();
    };
    let solid = note.tuned.yes;
    let near = 1.0 - cents.abs().min(EMPTY) / EMPTY;
    let filled = ((now - note.start() - ATTACK) / FILLS).clamp(0.0, 1.0);
    Closeness {
        fill: if solid { 1.0 } else { (near * filled) as f32 },
        sharp: cents > 0.0,
        solid,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A note at 20 Hz whose cents are this function of its seconds.
    fn note(seconds: f64, cents: impl Fn(f64) -> f64) -> Note {
        let mut note = Note::new(69, 0.0, cents(0.0));
        for line in 1..=(seconds * 20.0).round() as u32 {
            let at = f64::from(line) / 20.0;
            note.push(at, cents(at));
        }
        note
    }

    /// From one value to another within a second, and then on.
    fn drift(from: f64, to: f64) -> impl Fn(f64) -> f64 {
        move |at| from + (to - from) * (at - 1.0).clamp(0.0, 1.0)
    }

    #[test]
    fn the_box_is_solid_within_5_cents_and_lets_go_at_7() {
        let vibrato = |at: f64| 15.0 * (at * 5.4 * std::f64::consts::TAU).sin();
        let cases = [
            ("in tune", note(2.0, |_| 0.0), true),
            ("a vibrato around 0", note(3.0, vibrato), true),
            ("4 cents flat", note(2.0, |_| -4.0), true),
            ("6 cents sharp", note(3.0, |_| 6.0), false),
            ("from 0 to 6", note(4.0, drift(0.0, 6.0)), true),
            ("from 0 to 8", note(4.0, drift(0.0, 8.0)), false),
            ("from 8 to 6", note(4.0, drift(8.0, 6.0)), false),
            ("from -30 to -3", note(4.0, drift(-30.0, -3.0)), true),
            ("from 0 to 6 for long", note(60.0, drift(0.0, 6.0)), true),
        ];
        for (name, note, want) in cases {
            assert_eq!(closeness(&note).solid, want, "{name}");
        }
    }

    #[test]
    fn a_fast_note_never_turns_solid() {
        let fast = note(0.3, |_| 0.0);
        assert!(!closeness(&fast).solid);
        let held = |line: &u32| note(f64::from(*line) / 20.0, |_| 0.0);
        let since = (0..20).find(|line| closeness(&held(line)).solid);
        assert_eq!(since, Some(7), "a tenth of attack and a quarter of rest");
    }

    #[test]
    fn a_closer_note_has_a_fuller_box() {
        let fill = |cents: f64| closeness(&note(2.0, |_| cents));
        for (cents, want, sharp) in [
            (-60.0, 0.0, false),
            (-50.0, 0.0, false),
            (-30.0, 0.4, false),
            (10.0, 0.8, true),
            (6.0, 0.88, true),
        ] {
            let got = fill(cents);
            assert!((got.fill - want).abs() < 0.001, "{cents}: {}", got.fill);
            assert_eq!(got.sharp, sharp, "{cents}");
        }
    }

    #[test]
    fn a_new_note_starts_empty_and_glides() {
        let fills: Vec<f32> = (0..=20)
            .map(|line| closeness(&note(f64::from(line) / 20.0, |_| 10.0)).fill)
            .collect();
        assert_eq!(fills[0], 0.0);
        assert!(
            fills
                .array_windows()
                .all(|[a, b]| (0.0..0.2).contains(&(b - a)))
        );
        assert!((fills[20] - 0.8).abs() < 0.001);
    }
}
