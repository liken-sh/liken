//! The colors, sizes, and margins of the screen.
//!
//! `liken-iced` has the values that `liken`'s full-screen programs share.
//! The rest belong to this screen: the colors of the states, the border, and
//! type that has to be read across a room by someone holding an instrument.
//!
//! Every length is in canvas pixels.

use iced_winit::core::Color;
use liken_iced::palette;
pub use liken_iced::screen::{TRACK_OPACITY, faded, fill, line_box, muted, rounded, text, track};

use crate::studio::Status;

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

/// The text of the Ready screen, for someone who looks for it. It is
/// bright enough for the hint about the
/// space bar.
pub fn quiet() -> Color {
    faded(muted(), TRACK_OPACITY)
}

/// The border of Recording. The brand has no red, and people expect a red
/// light in a studio. White text on it has a contrast above 4.5 to 1.
pub const RED: Color = Color::from_rgb8(0xc6, 0x2f, 0x2b);

/// The red of text, which is lighter so that it is legible on the
/// background.
pub const RED_TEXT: Color = Color::from_rgb8(0xff, 0x6a, 0x61);

/// The color of a warning: the dark scheme's `--warm`.
pub fn amber() -> Color {
    palette::dark().warm
}

/// The width of the border, which is what someone sees from the corner of
/// an eye.
pub const BORDER: f32 = 36.0;

pub const RULE: Color = Color::from_rgb8(0x33, 0x39, 0x40);
pub const LIGHT: Color = Color::from_rgb8(0x93, 0xa8, 0x77);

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
            // The quiet text is large, for which WCAG asks for 3 to 1.
            ("quiet text", quiet(), ready, 3.0),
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
