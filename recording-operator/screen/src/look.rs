//! The colors, sizes, and margins of the screen.
//!
//! The first part has the values that `liken`'s screens share, and they come
//! from `media-operator/idle/src/look.rs`. The second part belongs to this
//! screen: the colors of the states, the border, and type that has to be
//! read across a room by someone holding an instrument.
//!
//! Every length is in canvas pixels.

use iced_widget::canvas::Path;
use iced_winit::core::{Color, Point, Rectangle, Size};
use liken_iced::palette;

use crate::studio::Status;

// The shared values.

/// The canvas is 1080 rows tall, and its width follows the aspect ratio of
/// the real surface, so a canvas pixel is square.
pub const CANVAS_HEIGHT: f32 = 1080.0;

/// The canvas width for a surface size in pixels, or the 16:9 width when
/// either dimension is 0.
pub fn canvas_width(surface: (u32, u32)) -> f32 {
    if surface.0 == 0 || surface.1 == 0 {
        return CANVAS_HEIGHT * 16.0 / 9.0;
    }
    (CANVAS_HEIGHT * surface.0 as f32 / surface.1 as f32 + 0.5).floor()
}

/// The distance from the left and right edges to the elements placed
/// against them.
pub const MARGIN_X: f32 = 96.0;

/// The distance from the top and bottom edges to the elements placed
/// against them.
pub const MARGIN_Y: f32 = 90.0;

/// The bounding height of Source Sans 3 divided by its em.
const FACE_METRIC: f32 = 1326.0 / 1000.0;

/// The height of the line box of font size `size`.
pub const fn line_box(size: f32) -> f32 {
    size * FACE_METRIC
}

/// The font size whose line box is `height` tall, the inverse of
/// [`line_box`].
pub const fn type_size(height: f32) -> f32 {
    height / FACE_METRIC
}

/// The font sizes of small text.
pub const LABEL: f32 = 30.0;
pub const SMALL: f32 = 26.0;
pub const TINY: f32 = 21.0;

/// The color of text: the dark scheme's `--ink`.
pub fn text() -> Color {
    palette::dark().ink
}

/// The color of secondary text: the dark scheme's `--ink-muted`.
pub fn muted() -> Color {
    palette::dark().ink_muted
}

/// The color of a bar's fill: the dark scheme's `--link`, the palest green
/// of the palette.
pub fn fill() -> Color {
    palette::dark().link
}

/// The color of a bar's track: the light scheme's `--link`, the darkest
/// green of the palette, so the fill shows against it.
pub fn track() -> Color {
    palette::light().link
}

/// Returns `color` with its alpha set to `alpha`.
pub const fn faded(color: Color, alpha: f32) -> Color {
    Color { a: alpha, ..color }
}

/// The opacity of a dim part of the screen.
pub const DIM: f32 = 87.0 / 255.0;
/// The opacity of a bar's track.
pub const TRACK_OPACITY: f32 = 175.0 / 255.0;
/// The opacity of a panel behind text. Nothing on this screen has one yet.
pub const SURFACE: f32 = 203.0 / 255.0;

/// A rounded rectangle whose radius is capped at half the shape's width and
/// half its height, so a bar with only a few pixels of fill still draws as
/// a rounded shape.
pub fn rounded(shape: Rectangle, radius: f32) -> Path {
    let radius = radius.min(shape.width / 2.0).min(shape.height / 2.0);
    Path::rounded_rectangle(
        Point::new(shape.x, shape.y),
        Size::new(shape.width, shape.height),
        radius.into(),
    )
}

// The values of this screen.

/// The background. While a session is active it is the brand's dark
/// `--page`. The Ready screen is darker, because it is on for days in a
/// room where people do other things.
pub fn background(status: Status) -> Color {
    let page = palette::dark().page;
    match status {
        Status::Ready => Color::from_rgb(page.r * 0.6, page.g * 0.6, page.b * 0.6),
        _ => page,
    }
}

/// The text of the Ready screen, for someone who looks for it. It is
/// brighter than [`DIM`] would make it, because it has the hint about the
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

/// The color of a warning: `--warm` of the dark scheme in `liken.css`,
/// which `liken-iced` doesn't export.
pub const AMBER: Color = Color::from_rgb8(0xe0, 0x87, 0x2f);

/// The width of the border, which is what someone sees from the corner of
/// an eye.
pub const BORDER: f32 = 36.0;

/// The font size of the running time.
pub const TIME: f32 = 300.0;
/// The word on a page without a time.
pub const WORD: f32 = 170.0;
/// The state over the time.
pub const TITLE: f32 = 66.0;
/// What a person has to know now.
pub const SENTENCE: f32 = 46.0;

/// The height of the capitals and digits of Source Sans 3, and the space
/// above them in their line box, as multiples of the font size.
pub const CAPITAL: f32 = 0.66;
pub const ABOVE: f32 = 0.34;

/// The space that the face leaves on the left of most letters and digits,
/// as a multiple of the font size. Large type moves left by it, so its edge
/// lines up with the small type below it.
pub const BEARING: f32 = 0.045;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_16_by_9_surface_has_a_canvas_of_1920() {
        assert_eq!(canvas_width((3840, 2160)), 1920.0);
        assert_eq!(canvas_width((0, 1080)), 1920.0);
        assert_eq!(canvas_width((1280, 400)), 3456.0);
    }

    #[test]
    fn a_type_size_and_its_line_box_convert_to_each_other() {
        assert!((type_size(line_box(SMALL)) - SMALL).abs() < 0.001);
    }

    #[test]
    fn amber_is_the_warm_color_of_the_dark_scheme() {
        let css = include_str!("../../../brand/liken.css");
        let dark = css.split("prefers-color-scheme: dark").last().unwrap();
        let [r, g, b, _] = AMBER.into_rgba8();
        assert!(dark.contains(&format!("--warm: #{r:02x}{g:02x}{b:02x};")));
    }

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
            ("amber text", AMBER, page, 4.5),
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
