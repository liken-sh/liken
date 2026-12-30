//! The colors, sizes, and margins of the screen.
//!
//! `liken-iced` has the values that `liken`'s full-screen programs share.
//! The rest belong to this screen: the colors of the states and of sound, and
//! type that has to be read across a room by someone holding an instrument.
//!
//! Every length is in canvas pixels.

use iced_winit::core::Color;
use liken_iced::palette;
pub use liken_iced::screen::{muted, rounded, text};

use crate::studio::Status;

/// The distance between the lines of a text of this size. The line box that
/// `liken-iced` has for libass has room for the tallest letters of every
/// language. A sentence here has two or three lines in a low place, and is
/// easier to read when they are closer.
pub const fn leading(size: f32) -> f32 {
    1.32 * size
}

/// The height of a capital or a digit, as a share of the font size.
pub const CAPITAL: f32 = 0.714;

/// The baseline of a line of this size whose capitals are around this middle.
pub const fn centered(middle: f32, size: f32) -> f32 {
    middle + CAPITAL / 2. * size
}

/// The background. While a session is active it is the brand's dark
/// `--page`. The Ready screen is darker, because it is on for days in a
/// room where people do other things.
pub fn background(status: Status) -> Color {
    let page = palette::dark().page;
    match status {
        Status::Ready | Status::Starting => {
            Color::from_rgb(page.r * 0.6, page.g * 0.6, page.b * 0.6)
        }
        _ => page,
    }
}

/// The frame of Recording. The brand has no red, and people expect a red
/// light in a studio. White text on it has a contrast above 4.5 to 1.
pub const RED: Color = Color::from_rgb8(0xc6, 0x2f, 0x2b);

/// The red of text, which is lighter so that it is legible on the
/// background.
pub const RED_TEXT: Color = Color::from_rgb8(0xff, 0x6a, 0x61);

/// The color of a warning: the dark scheme's `--warm`.
pub fn amber() -> Color {
    palette::dark().warm
}

pub const RULE: Color = Color::from_rgb8(0x33, 0x39, 0x40);

/// Saved sound, and the part of it that is near the end of the range.
pub const SAVED: Color = Color::from_rgb8(0x6f, 0x86, 0x56);
pub const SAVED_HOT: Color = Color::from_rgb8(0xd3, 0xe3, 0xb8);

/// The outline of sound that nobody saves.
pub const UNSAVED: Color = Color::from_rgb8(0x73, 0x7a, 0x82);
pub const UNSAVED_HOT: Color = Color::from_rgb8(0xc4, 0xc9, 0xcf);

/// The words for a pad beside a key. They stand out from what the key does.
pub const HAND: Color = UNSAVED_HOT;

/// A part of a song that is out. It says by itself that nobody hears it.
pub const OUT: Color = UNSAVED;

/// The sound of a layer. It is saved, and no more than that happens to it now.
pub const PLAYED: Color = Color::from_rgb8(0x56, 0x61, 0x6c);
pub const PLAYED_HOT: Color = Color::from_rgb8(0x74, 0x81, 0x8d);

/// The text of a row that nobody hears.
pub const DIM: Color = Color::from_rgb8(0x8a, 0x91, 0x99);

/// The band behind the lit row.
pub fn lit(ground: Color) -> Color {
    mix(muted(), ground, 0.13)
}

pub fn mix(a: Color, b: Color, amount: f32) -> Color {
    let channel = |x: f32, y: f32| y + (x - y) * amount * a.a;
    Color::from_rgb(channel(a.r, b.r), channel(a.g, b.g), channel(a.b, b.b))
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The WCAG contrast of a text on a background, with the text's alpha
    /// blended the way the renderer does it.
    fn contrast(text: Color, ground: Color) -> f32 {
        let over = |one: f32, two: f32| one * text.a + two * (1.0 - text.a);
        let drawn = Color::from_rgb(
            over(text.r, ground.r),
            over(text.g, ground.g),
            over(text.b, ground.b),
        );
        let (one, other) = (
            drawn.relative_luminance() + 0.05,
            ground.relative_luminance() + 0.05,
        );
        (one / other).max(other / one)
    }

    #[test]
    fn every_text_is_legible_on_its_background() {
        let page = background(Status::Recording);
        let ready = background(Status::Ready);
        let cases = [
            ("white on red", Color::WHITE, RED, 4.5),
            ("red text", RED_TEXT, page, 4.5),
            ("amber text", amber(), page, 4.5),
            ("muted text", muted(), page, 4.5),
            ("muted text on Ready", muted(), ready, 4.5),
            ("dark on amber", page, amber(), 4.5),
            ("dim text", DIM, page, 4.5),
            ("dim text in the lit row", DIM, lit(page), 4.),
            ("muted text in the lit row", muted(), lit(page), 4.5),
        ];
        for (name, text, ground, want) in cases {
            let got = contrast(text, ground);
            assert!(got >= want, "{name}: the contrast is {got}, want {want}");
        }
    }

    #[test]
    fn the_ready_screen_is_the_darkest() {
        let light = |status| background(status).relative_luminance();
        assert!(light(Status::Ready) < light(Status::Recording));
    }
}
