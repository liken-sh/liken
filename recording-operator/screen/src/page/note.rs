//! The name of a note, such as F♯4.
use iced_widget::canvas::Path;
use iced_winit::core::{Color, Point};

use super::{Canvas, Sheet, pen, pen::Side::Left};

const LETTERS: [&str; 12] = [
    "C", "C♯", "D", "D♯", "E", "F", "F♯", "G", "G♯", "A", "A♯", "B",
];

/// The letter of a MIDI note, whether it has a sharp, and its octave.
fn parts(key: u8) -> (&'static str, bool, String) {
    let name = LETTERS[usize::from(key % 12)];
    let octave = (i32::from(key / 12) - 1).to_string().replace('-', "−");
    (&name[..1], name.len() > 1, octave)
}

/// The size of the octave beside a letter. In small type it is as large as
/// the letter, because nobody could read it.
fn octave_size(size: f32) -> f32 {
    if size > 60. { 0.26 * size } else { size }
}

pub fn width(key: u8, size: f32) -> f32 {
    let (letter, sharp, octave) = parts(key);
    let gap = if sharp { sharp_room(size) } else { 0.02 * size };
    pen::width(letter, size) + gap + pen::width(&octave, octave_size(size))
}

/// The octave of a large name is under the sharp and not beside it.
fn sharp_room(size: f32) -> f32 {
    if size > 60. { 0.05 * size } else { 0.44 * size }
}

impl Sheet<'_> {
    pub fn note(
        &self,
        f: &mut Canvas,
        (x, base): (f32, f32),
        key: u8,
        size: f32,
        color: Color,
        quiet: Color,
    ) {
        let (letter, sharp, octave) = parts(key);
        self.text(f, (x, base), letter, size, color, Left);
        let mut x = x + pen::width(letter, size);
        if sharp {
            self.sharp(f, (x + 0.02 * size, base - 0.7 * size), size, color);
            x += sharp_room(size);
        } else {
            x += 0.02 * size;
        }
        self.text(f, (x, base), octave, octave_size(size), quiet, Left);
    }

    /// Draws a sharp with its corner at the top left. The brand's font has
    /// none, and the image has no other font.
    fn sharp(&self, f: &mut Canvas, (x, y): (f32, f32), size: f32, color: Color) {
        let u = self.layout.unit;
        let large = if size > 60. { 1. } else { 1.3 };
        let (width, height) = (0.3 * large * size, 0.46 * large * size);
        let stem = (0.027 * size).max(1. / u);
        for (across, down) in [(0.3, 0.03), (0.7, -0.03)] {
            let x = x + across * width - stem / 2.;
            self.rect(f, x, y + down * height, stem, height, color);
        }
        let half = (0.034 * size).max(0.7 / u);
        for down in [0.36, 0.66] {
            let (left, right) = (y + (down + 0.076) * height, y + (down - 0.076) * height);
            let bar = Path::new(|path| {
                path.move_to(Point::new(x * u, (left - half) * u));
                path.line_to(Point::new((x + width) * u, (right - half) * u));
                path.line_to(Point::new((x + width) * u, (right + half) * u));
                path.line_to(Point::new(x * u, (left + half) * u));
                path.close();
            });
            f.fill(&bar, color);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_note_has_its_name_and_its_octave() {
        for (key, letter, sharp, octave) in [
            (0, "C", false, "−1"),
            (28, "E", false, "1"),
            (66, "F", true, "4"),
            (69, "A", false, "4"),
            (72, "C", false, "5"),
            (127, "G", false, "9"),
        ] {
            assert_eq!(parts(key), (letter, sharp, octave.into()), "{key}");
        }
    }
}
