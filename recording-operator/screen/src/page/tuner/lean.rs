//! The color of an error. A flat note is red and a sharp one blue, as light
//! shifts with its frequency, and a note in tune has the white of all text.
use std::ops::RangeInclusive;

use iced_winit::core::Color;

use crate::{
    history::{Note, Reading, Tuned},
    look::{mix, text},
};

/// They are soft, so that a flat note doesn't look like the frame of a
/// session.
pub const FLAT: Color = Color::from_rgb8(0xee, 0x7d, 0x6c);
pub const SHARP: Color = Color::from_rgb8(0x5f, 0xa8, 0xe6);

/// Up to here a note is white, and from there on its color gets deeper, in
/// cents.
const WHITE: f64 = 4.;
const FULL: f64 = 22.;

/// The color of another note comes after this many seconds, and takes this many
/// to come, so that a run of fast notes doesn't flash.
const WAITS: f64 = 0.2;
const COMES: f64 = 0.5;

/// From 0 to 1 without a corner at the ends.
fn smooth(part: f64) -> f64 {
    let part = part.clamp(0., 1.);
    part * part * (3. - 2. * part)
}

/// From -1 for a note that is far too flat to 1 for one that is far too sharp.
fn depth(cents: f64) -> f64 {
    smooth((cents.abs() - WHITE) / (FULL - WHITE)).copysign(cents)
}

fn color(depth: f64) -> Color {
    let full = if depth > 0. { SHARP } else { FLAT };
    mix(full, text(), depth.abs() as f32)
}

/// The color of the letter of a note that sounds. The words beside it follow
/// `tuned`, so a note that they call in tune is white.
pub fn letter(note: &Note, reading: &Reading) -> Color {
    let now = note.last();
    let off = reading.tuned.filter(|tuned| *tuned != Tuned::In);
    // In the attack of a note that is played again, the number and the words
    // are still those of the one before it.
    let cents = note.mean(now).or(reading.cents);
    let Some((cents, _)) = cents.zip(off) else {
        return text();
    };
    color(depth(cents) * smooth((now - reading.since - WAITS) / COMES))
}

/// How many colors a line has between white and the deepest one. Each of them
/// is a shape of its own.
const SHADES: f64 = 24.;

/// The parts of a line with one color each, by the cents of its points. A part
/// ends at the point where the next one begins.
pub fn shades(line: &[f64]) -> Vec<(Color, RangeInclusive<usize>)> {
    let mut parts: Vec<(f64, RangeInclusive<usize>)> = Vec::new();
    for (i, [a, b]) in line.array_windows().enumerate() {
        let shade = (depth((a + b) / 2.) * SHADES).round();
        match parts.last_mut() {
            Some((old, part)) if *old == shade => *part = *part.start()..=i + 1,
            _ => parts.push((shade, i..=i + 1)),
        }
    }
    let parts = parts.into_iter();
    parts.map(|(s, part)| (color(s / SHADES), part)).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A note at 20 Hz that is this many cents off for so long.
    fn held(seconds: f64, cents: f64) -> Color {
        let mut note = Note::new(69, 0., cents);
        for line in 1..=(seconds * 20.).round() as u32 {
            note.push(f64::from(line) / 20., cents);
        }
        letter(&note, &reading(0., cents, Some(Tuned::of(cents, None))))
    }

    fn reading(since: f64, cents: f64, tuned: Option<Tuned>) -> Reading {
        Reading {
            key: 69,
            cents: Some(cents),
            since,
            tuned,
        }
    }

    fn bytes(color: Color) -> [u8; 4] {
        color.into_rgba8()
    }

    /// How red a color is, below 0 for blue.
    fn red(color: Color) -> f32 {
        color.r - color.b
    }

    #[test]
    fn a_flat_note_is_red_a_sharp_one_blue_and_one_in_tune_white() {
        for (cents, want) in [
            (-40., FLAT),
            (-22., FLAT),
            (-5., text()),
            (0., text()),
            (5., text()),
            (22., SHARP),
            (40., SHARP),
        ] {
            assert_eq!(bytes(held(2., cents)), bytes(want), "{cents}");
        }
    }

    #[test]
    fn the_color_gets_deeper_with_the_distance() {
        for side in [-1., 1.] {
            let reds = [6., 8., 11., 14., 18., 21.].map(|cents| red(held(2., side * cents)));
            let deeper = reds.map(|red| f64::from(red) * -side);
            assert!(deeper[0] > 0., "{deeper:?}");
            assert!(deeper.is_sorted_by(|a, b| a + 0.01 < *b), "{deeper:?}");
        }
    }

    /// The words let go of a note a little later than they take it.
    #[test]
    fn a_note_that_the_words_call_in_tune_is_white() {
        let mut note = Note::new(69, 0., 7.);
        (1..40).for_each(|line| note.push(f64::from(line) / 20., 7.));
        let said = |tuned| letter(&note, &reading(0., 7., tuned));
        assert_eq!(said(Some(Tuned::In)), text());
        assert_ne!(said(Some(Tuned::Sharp)), text());
        assert_eq!(said(None), text());
    }

    /// The words stay with the note before, and the color with the words.
    #[test]
    fn a_note_that_is_played_again_keeps_its_color() {
        for lines in 0..=20 {
            let mut note = Note::new(69, 5., -30.);
            (1..=lines).for_each(|line| note.push(5. + f64::from(line) / 20., -30.));
            let again = letter(&note, &reading(4., -30., Some(Tuned::Flat)));
            assert_eq!(bytes(again), bytes(FLAT), "after {lines} lines");
        }
    }

    #[test]
    fn a_new_note_starts_white_and_glides_to_its_color() {
        let reds: Vec<f32> = (0..=20)
            .map(|line| red(held(f64::from(line) / 20., -30.)))
            .collect();
        assert_eq!(reds[4], 0., "a fifth of a second");
        assert!(reds[5] < 0.02, "a fast note: {}", reds[5]);
        assert!(
            reds.array_windows()
                .all(|[a, b]| (0.0..0.1).contains(&(b - a)))
        );
        assert_eq!(bytes(held(0.7, -30.)), bytes(FLAT));
    }

    #[test]
    fn a_line_has_the_color_of_each_place() {
        let line: Vec<f64> = (-30..=30).map(f64::from).collect();
        let shades = shades(&line);
        let reds: Vec<f32> = shades.iter().map(|(color, _)| red(*color)).collect();
        assert!(reds.is_sorted_by(|a, b| a > b), "{reds:?}");
        let ends = [&shades[0], &shades[shades.len() - 1]].map(|(color, _)| bytes(*color));
        assert_eq!(ends, [FLAT, SHARP].map(bytes));
        let white = shades.iter().find(|(color, _)| *color == text()).unwrap();
        assert!(white.1.contains(&27) && white.1.contains(&33), "{white:?}");
        let joined = |[a, b]: &[(Color, RangeInclusive<usize>); 2]| a.1.end() == b.1.start();
        assert!(shades.array_windows().all(joined));
        assert_eq!(
            (*shades[0].1.start(), *shades[shades.len() - 1].1.end()),
            (0, 60)
        );
    }
}
