// The clock of every screen: the reading and the room it reserves. It is at
// the top right, and at the top left on a title's page (`strip::Side`).
//
// The clock is drawn by the strip, the browser's layer over every
// screen, through `reading` here. This module keeps the glyph, the room
// the reading reserves, and the box the reading draws in.
//
// Three programs draw a clock on one panel. They are this browser, the
// player's `mpv` display, and the idle screen between films. One
// replaces another while a person watches. The reading holds one box
// across all three, so the hour stays where it is when the screen
// changes. The idle screen takes the box from `liken-iced` too, and the
// player states the same numbers in `media-operator/display/src/theme.rs`.
//
// The box's height and type size are below. The top margin the box hangs
// from and the side margin the reading ends on are the margins every
// screen keeps, and `views::screen` states them.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::Alignment;
use iced_winit::core::{Point, Rectangle};

use super::{label, screen, text};
use crate::clock::Time;
use crate::look::Ink;

/// The line box the reading draws in, in logical pixels. `libass`
/// scales the face until its bounding height fills the size an ASS
/// `\fs` states. So the player's `\fs34` is 34 rows of canvas, and it
/// is not a 34-pixel glyph.
pub use liken_iced::screen::SMALL_BOX as BOX;

/// The type size that fills that box, rounded to a whole pixel.
pub use liken_iced::screen::SMALL as SIZE;

// The strip module: the browser's layer over every screen, which draws
// the search icon, the field it expands into, and the reading.
pub mod strip;

// The mark that shows how much of the catalog this screen has.
pub mod filling;

// The widest reading of the day. The clock reserves the room this one
// takes, so the controls beside it hold their place as the minute turns.
const WIDEST: &str = "12:00 pm";

// What the estimate in `text::width` is multiplied by. That estimate is
// the font's average advance, the digits of a reading are wider than the
// average, and a reading wider than the room it was given wraps to a
// second line.
const SLACK: f32 = 1.5;

/// The room the clock takes at the right edge of a frame.
pub fn room() -> f32 {
    text::width(WIDEST, SIZE) * SLACK
}

/// The width of the widest reading as the shaper sets it, which a clock at
/// the left of the frame reserves for the parts after it.
pub fn widest() -> f32 {
    text::measured(WIDEST, SIZE)
}

/// The right edge of the clock in a frame this wide. The reading is set
/// flush to it, so the hour ends on the side margin whatever it reads.
pub fn right(width: f32) -> f32 {
    width - screen::MARGIN_X
}

/// The left edge of the clock in a frame this wide. The strip's icon,
/// and the field it expands into, end a margin to the left of it.
pub fn left(width: f32) -> f32 {
    right(width) - room()
}

/// The middle of the reading's line. The player hangs its own line box
/// from the top margin by the box's top edge. This toolkit centres a
/// line on the point it is given. So the same line is half a box lower
/// here. The strip's other parts take this line as well.
pub fn middle() -> f32 {
    screen::MARGIN_Y + BOX / 2.0
}

// The reading at its side of the frame, in the room the clock reserves there.
pub(crate) fn reading(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    side: strip::Side,
    bounds: Rectangle,
    time: Time,
) {
    let (x, align, room) = match side {
        strip::Side::Left => (screen::MARGIN_X, Alignment::Left, f32::INFINITY),
        strip::Side::Right => (right(bounds.width), Alignment::Right, room()),
    };
    crate::views::ink::ink(
        frame,
        label(
            &time.twelve_hour(),
            Point::new(bounds.x + x, bounds.y + side.middle()),
            SIZE,
            ink.text,
            align,
            Vertical::Center,
            room,
        ),
    );
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_clock_hangs_off_the_right_edge() {
        assert_eq!(left(1920.0) + room(), right(1920.0));
        assert_eq!(left(1280.0) + room(), right(1280.0));
    }

    #[test]
    fn the_clock_ends_on_the_margin_the_player_keeps() {
        assert_eq!(right(1920.0), 1824.0);
        assert_eq!(right(2560.0), 2464.0);
    }

    #[test]
    fn the_clock_sits_on_the_line_the_player_hangs_its_reading_from() {
        assert_eq!(middle(), 107.0);
    }

    #[test]
    fn the_room_holds_every_reading_of_the_day() {
        for hour in 0..24 {
            for minute in [0, 59] {
                let reading = Time { hour, minute }.twelve_hour();
                assert!(text::width(&reading, SIZE) <= room(), "{reading}");
            }
        }
    }
}
