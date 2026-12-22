//! The border around the screen, which shows the kind of state from the
//! corner of an eye.
//!
//! Red means that the room is being recorded, or may be. Amber means that
//! something is wrong. A solid border is certain and a dashed one isn't. A
//! thin line is a session that has saved nothing yet, and Ready has none.

use iced_wgpu::Renderer;
use iced_widget::canvas::Frame;
use iced_winit::core::{Color, Rectangle};

use super::{Layout, snapped};
use crate::look;
use crate::studio::Status;

/// The length of a dash and the gap after it, in canvas pixels.
const DASH: f32 = 160.0;

/// The part of [`DASH`] that is filled.
const FILLED: f32 = 0.6;

#[derive(Debug, Clone, Copy, PartialEq)]
struct Border {
    color: Color,
    width: f32,
    dashed: bool,
}

fn border(status: Status) -> Option<Border> {
    let (color, width, dashed) = match status {
        Status::Ready => return None,
        Status::Starting => (look::muted(), look::BORDER / 4.0, false),
        Status::Recording => (look::RED, look::BORDER, false),
        Status::Stopping => (look::RED, look::BORDER, true),
        Status::Interrupted => (look::amber(), look::BORDER, false),
        Status::Unknown(_) => (look::amber(), look::BORDER, true),
    };
    Some(Border {
        color,
        width,
        dashed,
    })
}

pub fn draw(frame: &mut Frame<Renderer>, layout: &Layout, status: Status) {
    let Some(border) = border(status) else {
        return;
    };
    let width = layout.of(border.width);
    let dash = border.dashed.then(|| layout.of(DASH));
    for side in sides(layout, width) {
        for piece in pieces(side, dash) {
            let (at, size) = snapped(piece);
            frame.fill_rectangle(at, size, border.color);
        }
    }
}

/// The four sides of the surface. The corners belong to the top and the
/// bottom.
fn sides(layout: &Layout, width: f32) -> [Rectangle; 4] {
    let size = layout.size;
    let across = |y| Rectangle {
        x: 0.0,
        y,
        width: size.width,
        height: width,
    };
    let down = |x| Rectangle {
        x,
        y: width,
        width,
        height: (size.height - 2.0 * width).max(0.0),
    };
    [
        across(0.0),
        across(size.height - width),
        down(0.0),
        down(size.width - width),
    ]
}

/// The filled pieces of one side. A dashed side starts and ends with a
/// piece, so the corners are always filled.
fn pieces(side: Rectangle, dash: Option<f32>) -> Vec<Rectangle> {
    let Some(dash) = dash else {
        return vec![side];
    };
    let along = side.width.max(side.height);
    let count = (along / dash).round().max(1.0);
    // The last piece has no gap after it.
    let step = along / (count - 1.0 + FILLED);
    (0..count as usize)
        .map(|index| {
            let start = index as f32 * step;
            match side.width > side.height {
                true => Rectangle {
                    x: side.x + start,
                    width: step * FILLED,
                    ..side
                },
                false => Rectangle {
                    y: side.y + start,
                    height: step * FILLED,
                    ..side
                },
            }
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::studio::Doubt;
    use iced_winit::core::Size;

    #[test]
    fn no_two_states_have_the_same_border() {
        let states = [
            Status::Ready,
            Status::Starting,
            Status::Recording,
            Status::Interrupted,
            Status::Stopping,
            Status::Unknown(Doubt::Lost),
        ];
        for (index, state) in states.iter().enumerate() {
            for other in &states[index + 1..] {
                assert_ne!(border(*state), border(*other), "{state:?} and {other:?}");
            }
        }
    }

    #[test]
    fn a_dashed_side_reaches_both_of_its_ends() {
        let side = sides(&Layout::new(Size::new(1920.0, 1080.0)), 36.0)[0];
        let pieces = pieces(side, Some(160.0));
        let last = pieces.last().unwrap();

        assert_eq!(pieces[0].x, 0.0);
        assert!((last.x + last.width - 1920.0).abs() < 0.01);
        assert!(pieces.len() > 2);
    }

    #[test]
    fn a_solid_side_is_one_piece() {
        let side = sides(&Layout::new(Size::new(1920.0, 1080.0)), 36.0)[2];
        assert_eq!(pieces(side, None), [side]);
    }
}
