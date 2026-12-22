//! The style that `liken`'s full-screen programs share: the canvas, the
//! margins, the type sizes, the opacities, and the colors.
//!
//! One program can replace another on the same panel, as the idle screen
//! and the media browser do. If they drew the clock at two places or sizes,
//! somebody who watches would see it jump. So a value that more than one
//! program draws with is here, and a value that belongs to one screen stays
//! with its program.
//!
//! Every length is in canvas pixels. The sizes and opacities equal ASS
//! values, because the player's display in `media-operator/display` states
//! its own in those units. ASS alpha counts transparency, so an alpha byte
//! `a` is the opacity `(255 - a) / 255`.

use iced_widget::canvas::Path;
use iced_widget::core::{Color, Rectangle};

use crate::palette;

/// The canvas is 1080 rows tall, and its width follows the aspect ratio of
/// the real surface, so a canvas pixel is square. A fixed width of 1920 on
/// a 21:9 surface would stretch every drawing and every margin
/// horizontally by a third.
pub const CANVAS_HEIGHT: f32 = 1080.0;

/// The canvas width for a surface size in pixels, or the 16:9 width when
/// either dimension is 0. The surface can change size while a program runs,
/// so take the width from the current size and not from one read at startup.
pub fn canvas_width(surface: (u32, u32)) -> f32 {
    if surface.0 == 0 || surface.1 == 0 {
        return CANVAS_HEIGHT * 16.0 / 9.0;
    }
    (CANVAS_HEIGHT * surface.0 as f32 / surface.1 as f32 + 0.5).floor()
}

/// The distance from the left and right edges to the elements placed
/// against them. It is 5 percent of a 16:9 canvas, the usual title-safe
/// inset for a screen that people read from across a room.
pub const MARGIN_X: f32 = 96.0;

/// The distance from the top and bottom edges to the elements placed
/// against them, such as the clock.
pub const MARGIN_Y: f32 = 90.0;

/// The bounding height of `SourceSans3-Regular.otf` divided by its em:
/// `usWinAscent` 1000 plus `usWinDescent` 326 from the `OS/2` table, over
/// `unitsPerEm` 1000 from the `head` table.
///
/// libass scales a font so that its bounding height equals the `\fs` size.
/// So an `\fs` number is the height of a line box in canvas pixels, and the
/// font size that iced takes is that height divided by this ratio.
pub const FACE_METRIC: f32 = 1326.0 / 1000.0;

/// The height of the line box of font size `size`, which is also the ASS
/// `\fs` of that size.
pub const fn line_box(size: f32) -> f32 {
    size * FACE_METRIC
}

/// The font size whose line box is `height` tall, the inverse of
/// [`line_box`].
pub const fn type_size(height: f32) -> f32 {
    height / FACE_METRIC
}

/// The font size of a name over a list. It is `type_size` of `\fs40`,
/// rounded to a whole pixel.
pub const LABEL: f32 = 30.0;

/// The font size of the clock and of the lines around it. It is
/// `type_size` of [`SMALL_BOX`], rounded to a whole pixel.
pub const SMALL: f32 = 26.0;

/// The smallest type of these screens. It is `type_size` of `\fs28`, rounded
/// to a whole pixel.
pub const TINY: f32 = 21.0;

/// The line box of the clock, `\fs34`. It is written out and not computed
/// as `line_box(SMALL)`, because `SMALL` is rounded to a whole pixel, so
/// its line box can differ from 34 by up to half of [`FACE_METRIC`].
pub const SMALL_BOX: f32 = 34.0;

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

/// The opacity of a dim part of the screen, low enough to tell apart at a
/// glance and high enough to read. ASS alpha 0xA8.
pub const DIM: f32 = 87.0 / 255.0;

/// The opacity of a bar's track. ASS alpha 0x50.
pub const TRACK_OPACITY: f32 = 175.0 / 255.0;

/// The opacity of a black panel behind text that draws over a picture. ASS
/// alpha 0x34.
pub const SURFACE: f32 = 203.0 / 255.0;

/// A rounded rectangle whose radius is capped at half the shape's width and
/// half its height, so a bar with only a few pixels of fill still draws as
/// a rounded shape.
pub fn rounded(shape: Rectangle, radius: f32) -> Path {
    let radius = radius.min(shape.width / 2.0).min(shape.height / 2.0);
    Path::rounded_rectangle(shape.position(), shape.size(), radius.into())
}
