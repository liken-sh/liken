// The card: the two lines under one piece of art, which a strip slot and
// a wall cell both draw here. Line one is bright at the caption size and
// says what the art cannot; line two is smaller, faint, and italic and
// says the facts. Focus is the mark alone, so a card adds no word and
// changes no color when it takes focus. Both lines are cut by the shaper
// at the read, each at its own size, and this module holds those cuts as
// well as the draw.

use std::borrow::Cow;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::Rectangle;

use super::{Card, area, byline, text};
use crate::audience::faces::Faces;
use crate::look::{self, Ink, Typeface};

/// How many lines a card draws under its art.
pub const LINES: usize = 2;

/// The height this many lines of a card take: the first at the caption
/// size and every line under it at the smaller face size.
pub fn height(lines: usize) -> f32 {
    match lines {
        0 => 0.0,
        lines => text::height(1, look::CAPTION) + text::height(lines - 1, look::FACE),
    }
}

/// The band the second line draws in: right under the first, and as tall
/// as the smaller size it draws at.
pub fn under(band: Rectangle) -> Rectangle {
    area(
        band.x,
        band.y + band.height,
        band.width,
        text::height(1, look::FACE),
    )
}

/// The first line cut by the shaper to a band of this width.
pub fn cut(caption: &str, width: f32) -> String {
    text::measured_cut(caption, Typeface::regular(look::CAPTION), width)
}

/// Whether the first line fits a band of this width whole.
pub fn fits(caption: &str, width: f32) -> bool {
    text::measured(caption, Typeface::regular(look::CAPTION)) <= width
}

/// The second line cut by the shaper to the same band at its own smaller
/// size. The measure runs in the roman face: the italic the line draws in
/// is a hair narrower, so a cut that fits the roman fits the italic.
pub fn under_cut(line: &str, width: f32) -> String {
    text::measured_cut(line, Typeface::regular(look::FACE), width)
}

/// The width of a second line that is not cut.
pub fn under_width(line: &str) -> f32 {
    text::measured(line, Typeface::regular(look::FACE))
}

/// Draw one card's two lines: the first in the band it is given, and the
/// second in the band under it. The first line of a title that was
/// recommended is the faces of the people who did, where the screen has any
/// faces to draw. The read cut both lines to this band in the regular face,
/// so they draw as they stand, except for a first line in a heavier face,
/// which is cut again.
pub fn draw<T: Card>(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    card: &T,
    band: Rectangle,
    faces: Option<&Faces>,
) {
    match faces {
        Some(faces) if !card.by().is_empty() => byline::carded(frame, ink, card.by(), band, faces),
        _ => {
            let (line, face) = first(card, ink, band.width);
            text::faced(frame, &line, band, face, ink.text.color);
        }
    }
    text::faced(
        frame,
        card.under_fitted(),
        under(band),
        Typeface::italic(look::FACE),
        ink.faint.color,
    );
}

// The first line of a card as it draws, and its face. A tagline is the film's
// own words and draws in the italic face; a title draws in the upright one of
// the page. The read's cut measures in the regular face, which is a hair wider
// than the italic, so a tagline draws as the read cut it.
fn first<'a>(card: &'a impl Card, ink: &Ink, width: f32) -> (Cow<'a, str>, Typeface) {
    if card.leads_with_tagline() {
        return (card.fitted().into(), Typeface::italic(look::CAPTION));
    }
    let face = ink.text.face(look::CAPTION);
    (refitted(card.fitted(), face, width), face)
}

// A first line that the read cut in the regular face, cut to the band in the
// face it draws in.
fn refitted(fitted: &str, face: Typeface, width: f32) -> Cow<'_, str> {
    match face == Typeface::regular(face.size) {
        true => Cow::Borrowed(fitted),
        false => Cow::Owned(text::measured_cut(fitted, face, width)),
    }
}

#[cfg(test)]
mod tests {
    use iced_winit::core::Color;
    use iced_winit::core::font::Weight;

    use super::*;
    use crate::look::Pen;

    const BAND: f32 = 200.0;

    #[test]
    fn a_cards_second_line_is_shorter_than_its_first() {
        assert_eq!(height(0), 0.0);
        assert_eq!(height(1), text::height(1, look::CAPTION));
        assert_eq!(
            height(2),
            text::height(1, look::CAPTION) + text::height(1, look::FACE)
        );
        assert!(height(2) - height(1) < text::height(1, look::CAPTION));
    }

    #[test]
    fn the_second_line_stands_under_the_first_at_the_smaller_size() {
        let band = area(10.0, 20.0, BAND, text::height(1, look::CAPTION));
        let under = under(band);
        assert_eq!(under.x, band.x);
        assert_eq!(under.width, band.width);
        assert_eq!(under.y, band.y + band.height);
        assert_eq!(under.height, text::height(1, look::FACE));
        assert_eq!(band.height + under.height, height(2));
    }

    #[test]
    fn each_line_is_cut_at_the_size_it_draws_at() {
        let long = "W".repeat(60);
        let first = cut(&long, BAND);
        let second = under_cut(&long, BAND);
        assert!(first.ends_with('\u{2026}'));
        assert!(second.ends_with('\u{2026}'));
        assert!(text::measured(&first, Typeface::regular(look::CAPTION)) <= BAND);
        assert!(text::measured(&second, Typeface::regular(look::FACE)) <= BAND);
        assert!(second.chars().count() >= first.chars().count());
        assert_eq!(cut("Film one", BAND), "Film one");
        assert_eq!(under_cut("1987 · 1h 37m", BAND), "1987 · 1h 37m");
    }

    // A card whose first line the read left whole.
    struct Whole {
        line: &'static str,
        tagline: bool,
    }

    impl Card for Whole {
        fn name(&self) -> &str {
            self.line
        }

        fn leads_with_tagline(&self) -> bool {
            self.tagline
        }
    }

    // The words fill the band to the last pixel in the regular face, so the read
    // leaves them whole and the semibold face has no room for the end of them.
    #[test]
    fn a_first_line_that_draws_in_semibold_is_cut_again_to_its_band() {
        let line = "A caption of a poster";
        let band = text::measured(line, Typeface::regular(look::CAPTION));
        let pale = Ink {
            text: Pen::semibold(Color::BLACK),
            ..Ink::black()
        };
        let title = Whole {
            line,
            tagline: false,
        };
        let (drawn, face) = first(&title, &pale, band);
        assert!(drawn.ends_with('\u{2026}'), "{drawn}");
        assert!(text::measured(&drawn, face) <= band);
        assert_eq!(first(&title, &Ink::black(), band).0, line);

        let tagline = Whole {
            line,
            tagline: true,
        };
        assert_eq!(first(&tagline, &pale, band).0, line);
    }

    // A line that the read cut ends in one ellipsis after the second cut too.
    #[test]
    fn a_line_cut_twice_ends_in_one_ellipsis() {
        let semibold = Typeface::upright(look::CAPTION, Weight::Semibold);
        let read = cut(&"caption ".repeat(8), BAND);
        let drawn = refitted(&read, semibold, BAND);
        assert_eq!(drawn.matches('\u{2026}').count(), 1, "{drawn}");
    }
}
