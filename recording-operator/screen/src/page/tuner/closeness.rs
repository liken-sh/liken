//! How close a note is, as the box around its letter shows it.

use crate::history::{ATTACK, Note};

/// The box is solid from this many cents on.
const IN: f64 = 5.0;

/// A solid box lets go at this many cents, so that it doesn't flicker at the
/// edge.
const OUT: f64 = 7.0;

/// The box is empty at this many cents.
const EMPTY: f64 = 50.0;

/// How long a note has to be close before the box is solid, in seconds, so
/// that a run of fast notes doesn't flash.
const STEADY: f64 = 0.25;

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

/// How close `note` is at second `now`, or was at its end. It follows the
/// mean, because a vibrato is in tune when its middle is.
pub fn closeness(note: &Note, now: f64) -> Closeness {
    let now = now.min(note.last());
    let Some(cents) = note.mean(now) else {
        return Closeness::default();
    };
    let solid = solid(note, now);
    let near = 1.0 - cents.abs().min(EMPTY) / EMPTY;
    let filled = ((now - note.start() - ATTACK) / FILLS).clamp(0.0, 1.0);
    Closeness {
        fill: if solid { 1.0 } else { (near * filled) as f32 },
        sharp: cents > 0.0,
        solid,
    }
}

/// Looks back for what decided last: a mean that was close for long enough,
/// or one that was too far off.
fn solid(note: &Note, now: f64) -> bool {
    let mut close_until = None;
    for (at, _) in note.points.iter().rev().filter(|(at, _)| *at <= now) {
        let Some(cents) = note.mean(*at) else {
            return false;
        };
        if cents.abs() > OUT {
            return false;
        }
        if cents.abs() > IN {
            close_until = None;
        } else if *close_until.get_or_insert(*at) - at >= STEADY - 0.001 {
            return true;
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A note at 20 Hz whose cents are this function of its seconds.
    fn note(seconds: f64, cents: impl Fn(f64) -> f64) -> Note {
        let points = (0..=(seconds * 20.0).round() as u32)
            .map(|line| f64::from(line) / 20.0)
            .map(|at| (at, cents(at)))
            .collect();
        Note {
            key: 69,
            points,
            end: None,
        }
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
        ];
        for (name, note, want) in cases {
            assert_eq!(closeness(&note, 9.0).solid, want, "{name}");
        }
    }

    #[test]
    fn a_fast_note_never_turns_solid() {
        let fast = note(0.3, |_| 0.0);
        assert!(!closeness(&fast, 9.0).solid);
        let held = note(1.0, |_| 0.0);
        let since = (0..20).find(|line| closeness(&held, f64::from(*line) / 20.0).solid);
        assert_eq!(since, Some(7), "a tenth of attack and a quarter of rest");
    }

    #[test]
    fn a_closer_note_has_a_fuller_box() {
        let fill = |cents: f64| closeness(&note(2.0, |_| cents), 2.0);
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
        let note = note(1.0, |_| 10.0);
        let fills: Vec<f32> = (0..=20)
            .map(|line| closeness(&note, f64::from(line) / 20.0).fill)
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
