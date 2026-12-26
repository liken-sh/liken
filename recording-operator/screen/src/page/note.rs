//! The name of a note, such as F♯4. The brand's font has neither a sharp nor
//! a flat, and the image has no other font, so this draws both.
use iced_widget::canvas::{Path, path::Builder};
use iced_winit::core::{Color, Point};

use super::{Canvas, Sheet, pen, pen::Side::Left};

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

/// Where the ink of a letter begins and ends, for a size of 1.
pub fn ink(letter: &str) -> (f32, f32) {
    match letter {
        "A" => (0.003, 0.541),
        "B" => (0.09, 0.548),
        "C" => (0.052, 0.538),
        "D" => (0.09, 0.564),
        "E" => (0.09, 0.478),
        "F" => (0.09, 0.468),
        _ => (0.052, 0.55),
    }
}

/// Finds the point at this place on the baseline, for a size of 1.
type At<'a> = &'a dyn Fn(f32, f32) -> Point;

/// The room of an accidental in a line of text.
fn room(accidental: Accidental, size: f32) -> f32 {
    match accidental {
        Accidental::None => 0.,
        Accidental::Sharp => 0.42 * size,
        Accidental::Flat => 0.34 * size,
    }
}

pub fn width(key: u8, size: f32) -> f32 {
    let (letter, accidental, octave) = parts(key);
    pen::width(letter, size) + room(accidental, size) + pen::width(&octave, size)
}

impl Sheet<'_> {
    /// Writes the name in one line, and gives the place after it.
    pub fn note(
        &self,
        f: &mut Canvas,
        (x, base): (f32, f32),
        key: u8,
        size: f32,
        color: Color,
    ) -> f32 {
        let (letter, accidental, octave) = parts(key);
        self.text(f, (x, base), letter, size, color, Left);
        let after = x + pen::width(letter, size);
        self.accidental(f, (after + 0.03 * size, base), accidental, size, color);
        let x = after + room(accidental, size);
        self.text(f, (x, base), &octave, size, color, Left);
        x + pen::width(&octave, size)
    }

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
                    base - 0.76 * size,
                    stem,
                    0.76 * size,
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
