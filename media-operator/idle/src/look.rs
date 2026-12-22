// The colors, type scale, and margins of the idle screen. `liken-iced` has
// the ones that the other full-screen programs draw with too. The rest are
// the ones that only this screen has.

use iced_widget::canvas::Text;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::{Alignment, LineHeight};
use iced_winit::core::{Color, Font, Pixels, Point};
pub use liken_iced::screen::{
    CANVAS_HEIGHT, DIM, LABEL, MARGIN_X, MARGIN_Y, SMALL, SMALL_BOX, SURFACE, TINY, TRACK_OPACITY,
    canvas_width, faded, fill, line_box, muted, rounded, text, track, type_size,
};

/// The color that every frame and every capture is cleared to. It is
/// black and not the brand's `--page`, because the idle screen shares an
/// output with a film, and a different black shows on the panel when one
/// replaces the other.
pub const BACKGROUND: Color = Color::BLACK;

/// The distance from the top of one line of the top-right column to the
/// next: one `SMALL_BOX` and 12 canvas pixels of space. From the top
/// margin down, the column is the clock, the activity line, and the
/// volume row.
pub const LINE_PITCH: f32 = SMALL_BOX + 12.0;

/// The font family of every line. `liken-iced` loads its font files
/// into iced before the first frame.
pub use liken_iced::font::FAMILY as FONT;

/// The corner of a line's box that its position gives, with the ASS
/// `\an` tag of the same corner.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Anchor {
    /// `\an1`. The identity block stacks its lines upward from the
    /// bottom margin.
    BottomLeft,
    /// `\an3`. The preview legend.
    BottomRight,
    /// `\an9`. The clock, the activity line, and the volume row.
    TopRight,
}

/// One line of text at a position in canvas units.
pub fn line(content: String, at: Point, anchor: Anchor, size: f32, color: Color) -> Text {
    Text {
        content,
        position: at,
        color,
        size: Pixels(size),
        line_height: LineHeight::Absolute(Pixels(line_box(size))),
        font: Font::with_name(FONT),
        align_x: match anchor {
            Anchor::BottomLeft => Alignment::Left,
            Anchor::BottomRight | Anchor::TopRight => Alignment::Right,
        },
        align_y: match anchor {
            Anchor::BottomLeft | Anchor::BottomRight => Vertical::Bottom,
            Anchor::TopRight => Vertical::Top,
        },
        ..Text::default()
    }
}

/// Returns `color` with its alpha scaled by the shade's `light`, which is
/// 1 at full brightness and 0 when the shade has darkened the screen.
///
/// Each element darkens its own colors this way, because a black
/// rectangle drawn over the frame would not cover the text: `iced_wgpu`
/// draws a layer's text after all its other primitives, and a canvas
/// frame is one layer. Over the black background, the scaled alpha gives
/// the same pixels as a black cover of opacity `1 - light`.
pub const fn under(color: Color, light: f32) -> Color {
    faded(color, color.a * light)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_ground_is_black() {
        assert_eq!(BACKGROUND, Color::from_rgb(0.0, 0.0, 0.0));
    }

    #[test]
    fn the_shade_scales_an_alpha_and_leaves_the_colour_alone() {
        let full = faded(text(), 1.0);

        assert_eq!(under(full, 1.0), full);
        assert_eq!(under(full, 0.0).a, 0.0);
        assert_eq!(under(full, 0.5).a, 0.5);
        assert_eq!(
            (under(full, 0.5).r, under(full, 0.5).g),
            (text().r, text().g)
        );
    }

    #[test]
    fn the_shade_scales_a_part_that_is_already_faded() {
        let dim = faded(text(), DIM);
        assert_eq!(under(dim, 0.5).a, DIM / 2.0);
    }

    #[test]
    fn a_line_uses_the_font_the_size_and_the_matching_line_box() {
        let drawn = line(
            "9:01 am".into(),
            Point::new(1780.0, 90.0),
            Anchor::TopRight,
            SMALL,
            text(),
        );

        assert_eq!(drawn.size, Pixels(SMALL));
        assert_eq!(
            drawn.line_height,
            LineHeight::Absolute(Pixels(line_box(SMALL)))
        );
        assert_eq!(drawn.font, Font::with_name(FONT));
    }

    #[test]
    fn each_anchor_places_a_line_by_the_corner_it_names() {
        let placed = |anchor| {
            let drawn = line(String::new(), Point::ORIGIN, anchor, SMALL, text());
            (drawn.align_x, drawn.align_y)
        };

        assert_eq!(
            placed(Anchor::BottomLeft),
            (Alignment::Left, Vertical::Bottom)
        );
        assert_eq!(
            placed(Anchor::BottomRight),
            (Alignment::Right, Vertical::Bottom)
        );
        assert_eq!(placed(Anchor::TopRight), (Alignment::Right, Vertical::Top));
    }
}
