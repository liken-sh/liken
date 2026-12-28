// What text is written with. A page's art decides the color of its words, and
// how heavy they are goes with that color: on a light page the renderer thins
// a dark stroke, so small dark words are semibold there. A view takes one pen
// from the page's ink, so it can't use the dark color and leave the weight.

use iced_winit::core::font::{Style, Weight};
use iced_winit::core::{Color, Font};

use super::{FONT, ITALIC, SEMIBOLD, TITLE};

/// A color of text, and the weight its small words draw in.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Pen {
    pub color: Color,
    pub weight: Weight,
}

impl Pen {
    /// A pen of the regular weight: light words on a dark ground, and a title.
    pub const fn regular(color: Color) -> Self {
        Self {
            color,
            weight: Weight::Normal,
        }
    }

    /// The semibold pen of dark words on a light page.
    pub const fn semibold(color: Color) -> Self {
        Self {
            color,
            weight: Weight::Semibold,
        }
    }

    /// The same pen at this opacity, for words that fade.
    pub fn faded(self, opacity: f32) -> Self {
        let color = Color {
            a: opacity,
            ..self.color
        };
        Self { color, ..self }
    }

    /// The upright face this pen writes in at this size.
    pub fn face(self, size: f32) -> Typeface {
        Typeface::upright(size, self.weight)
    }
}

/// One face at one size. Everything that measures, wraps, or cuts text takes
/// the face the text is drawn in, because a semibold line is wider than a
/// regular one.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Typeface {
    pub size: f32,
    pub font: Font,
}

impl Typeface {
    /// The upright face that words of this weight take at this size. Words
    /// of a title's size or larger are regular at every weight, because
    /// their strokes are thick enough to keep their color.
    pub const fn upright(size: f32, weight: Weight) -> Self {
        match weight {
            Weight::Semibold if size < TITLE => Self {
                size,
                font: SEMIBOLD,
            },
            _ => Self::regular(size),
        }
    }

    /// The regular upright face, which every black screen writes in.
    pub const fn regular(size: f32) -> Self {
        Self {
            size,
            font: Font::with_name(FONT),
        }
    }

    /// The italic face, which has one weight on every page.
    pub const fn italic(size: f32) -> Self {
        Self { size, font: ITALIC }
    }

    /// The face a line in this one is measured in: the regular face for the
    /// italic, which is a hair narrower, so a cut that fits the regular face
    /// fits the italic.
    pub fn measure(self) -> Self {
        match self.font.style {
            Style::Italic | Style::Oblique => Self::regular(self.size),
            Style::Normal => self,
        }
    }

    /// What a cache keeps a measure in this face by.
    pub fn key(self) -> (u32, Font) {
        (self.size.to_bits(), self.font)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::look;

    #[test]
    fn a_semibold_pen_writes_every_size_under_a_title_s_in_semibold() {
        let pen = Pen::semibold(Color::BLACK);
        for size in [look::NAME, look::CAPTION, look::FACE, 39.0, TITLE - 1.0] {
            assert_eq!(pen.face(size).font.weight, Weight::Semibold, "{size}");
        }
    }

    #[test]
    fn a_title_is_regular_in_every_pen() {
        let pen = Pen::semibold(Color::BLACK);
        assert_eq!(pen.face(TITLE), Typeface::regular(TITLE));
        assert_eq!(pen.face(76.0), Typeface::regular(76.0));
    }

    #[test]
    fn a_regular_pen_writes_in_the_regular_face() {
        let pen = Pen::regular(Color::WHITE);
        assert_eq!(pen.face(look::NAME), Typeface::regular(look::NAME));
    }
}
