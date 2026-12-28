//! The parts of the name of a note, such as F♯4. The brand's font has neither a sharp nor
//! a flat, and those of another font don't match its letters, so this draws both.
use iced_widget::canvas::{Path, path::Builder};
use iced_winit::core::{Color, Point};

use super::{Canvas, Sheet};

/// The names that players use most.
const NAMES: [(&str, Accidental); 12] = {
    use Accidental::*;
    [
        ("C", None),
        ("C", Sharp),
        ("D", None),
        ("E", Flat),
        ("E", None),
        ("F", None),
        ("F", Sharp),
        ("G", None),
        ("A", Flat),
        ("A", None),
        ("B", Flat),
        ("B", None),
    ]
};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Accidental {
    None,
    Sharp,
    Flat,
}

/// The letter of a MIDI note, its accidental and its octave.
pub fn parts(key: u8) -> (&'static str, Accidental, String) {
    let (letter, accidental) = NAMES[usize::from(key % 12)];
    let octave = (i32::from(key / 12) - 1).to_string().replace('-', "−");
    (letter, accidental, octave)
}

/// Where the ink of a letter of the brand's font begins and ends, for a size of 1.
pub fn ink(letter: &str) -> (f32, f32) {
    match letter {
        "A" => (0., 0.638),
        "B" => (0.097, 0.596),
        "C" => (0.061, 0.601),
        "D" => (0.097, 0.669),
        "E" => (0.097, 0.496),
        "F" => (0.097, 0.496),
        _ => (0.061, 0.654),
    }
}

/// The height of a flat, for a size of 1.
pub const FLAT: f32 = 0.76;

/// Finds the point at this place on the baseline, for a size of 1.
type At<'a> = &'a dyn Fn(f32, f32) -> Point;

impl Sheet<'_> {
    /// Draws an accidental on the baseline of text of this size.
    pub fn accidental(
        &self,
        f: &mut Canvas,
        (x, base): (f32, f32),
        accidental: Accidental,
        size: f32,
        color: Color,
    ) {
        let u = self.layout.unit;
        let shape = |draw: &dyn Fn(&mut Builder, At)| {
            Path::new(|path| {
                draw(path, &|a, b| {
                    Point::new((x + a * size) * u, (base - b * size) * u)
                })
            })
        };
        let stem = (0.035 * size).max(1. / u);
        match accidental {
            Accidental::None => {}
            Accidental::Sharp => {
                for (left, low) in [(0.1, -0.06), (0.22, -0.02)] {
                    self.rect(
                        f,
                        x + left * size,
                        base - (low + 0.7) * size,
                        stem,
                        0.7 * size,
                        color,
                    );
                }
                let half = (0.035 * size).max(0.7 / u) / size;
                for middle in [0.18, 0.4] {
                    let bar = shape(&|path, at| {
                        path.move_to(at(0.02, middle - 0.03 - half));
                        path.line_to(at(0.35, middle + 0.05 - half));
                        path.line_to(at(0.35, middle + 0.05 + half));
                        path.line_to(at(0.02, middle - 0.03 + half));
                        path.close();
                    });
                    f.fill(&bar, color);
                }
            }
            Accidental::Flat => {
                self.rect(
                    f,
                    x + 0.04 * size,
                    base - FLAT * size,
                    stem,
                    FLAT * size,
                    color,
                );
                // The bowl is one curve inside another.
                let bowl = shape(&|path, at| {
                    path.move_to(at(0.06, 0.34));
                    path.bezier_curve_to(at(0.18, 0.5), at(0.32, 0.44), at(0.3, 0.29));
                    path.bezier_curve_to(at(0.28, 0.17), at(0.14, 0.08), at(0.05, 0.));
                    path.line_to(at(0.06, 0.1));
                    path.bezier_curve_to(at(0.15, 0.17), at(0.2, 0.22), at(0.21, 0.31));
                    path.bezier_curve_to(at(0.215, 0.39), at(0.14, 0.38), at(0.06, 0.27));
                    path.close();
                });
                f.fill(&bowl, color);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_note_has_the_name_that_players_use() {
        use Accidental::*;
        for (key, letter, accidental, octave) in [
            (0, "C", None, "−1"),
            (28, "E", None, "1"),
            (61, "C", Sharp, "4"),
            (63, "E", Flat, "4"),
            (66, "F", Sharp, "4"),
            (68, "A", Flat, "4"),
            (69, "A", None, "4"),
            (70, "B", Flat, "4"),
            (127, "G", None, "9"),
        ] {
            assert_eq!(parts(key), (letter, accidental, octave.into()), "{key}");
        }
    }
}
