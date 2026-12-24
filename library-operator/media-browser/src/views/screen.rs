// The frame: the side margin every screen keeps, the top margin a page's
// title and the clock hang from, and the region a screen's content draws
// in. A page, a wall, and the home rows all take their region from here,
// so no screen states a margin of its own and the screens cannot drift
// apart.

use iced_winit::core::Rectangle;
use liken_iced::screen::CANVAS_HEIGHT;

use super::area;

/// The margins in logical pixels. Every flush edge of every screen is
/// `MARGIN_X` inside the panel. `MARGIN_Y` is the top of the clock's line box
/// and of the first block of a page's head, such as a movie's logo or a
/// person's headshot, so the title and the clock start on one line.
///
/// Three programs draw on one panel and keep one margin: this browser,
/// the player's `mpv` display, and the idle screen between films. One
/// replaces another while a person watches, so a different margin would
/// show as a jump. The browser and the idle screen take the margins from
/// `liken-iced`, and the player states the same numbers in
/// `media-operator/display/src/theme.rs`. Their canvas is 1080 rows tall,
/// and so is this frame on every output the compositor leaves 1080 rows
/// or fewer (`scale` in `harness/frame.rs`).
pub use liken_iced::screen::{MARGIN_X, MARGIN_Y};

/// The frame the browser is drawn for: a 1920 by 1080 panel in logical
/// pixels. A read lays its cards and rail bars out on this frame, because
/// the read runs before any frame exists, and every read takes the
/// region it cuts to from the same function its draw uses, at this frame.
pub const FRAME: Rectangle = Rectangle {
    x: 0.0,
    y: 0.0,
    width: 1920.0,
    height: CANVAS_HEIGHT,
};

/// The part of a frame a screen's content draws in: the frame less the
/// margin at each side. A screen reads `x` and `width` from the answer
/// and never reads the margin. The vertical extent is the frame's own,
/// because what a screen keeps off the top and the bottom differs from
/// screen to screen and is not one measure.
pub fn region(bounds: Rectangle) -> Rectangle {
    area(
        bounds.x + MARGIN_X,
        bounds.y,
        (bounds.width - 2.0 * MARGIN_X).max(0.0),
        bounds.height,
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_region_keeps_the_margin_at_both_sides() {
        let region = region(area(0.0, 0.0, 1920.0, 1080.0));

        assert_eq!(region.x, MARGIN_X);
        assert_eq!(region.x + region.width, 1920.0 - MARGIN_X);
        assert_eq!(region.y, 0.0);
        assert_eq!(region.height, 1080.0);
    }

    #[test]
    fn a_frame_narrower_than_two_margins_leaves_no_width() {
        let region = region(area(0.0, 0.0, 100.0, 1080.0));

        assert_eq!(region.width, 0.0);
    }
}
