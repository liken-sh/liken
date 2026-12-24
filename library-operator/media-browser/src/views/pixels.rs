// The panel's own pixels. The canvas lays out in logical pixels, and a
// small panel draws one of them on less than one of its own: at 768 lines
// a logical pixel is 0.71 of a panel pixel. A line one logical pixel thick
// would be a sharp pixel at some places and two dim ones at others, and
// the four sides of one outline would not match. So every thin line of the
// look goes through this module, which puts it on whole panel pixels.
//
// At a scale of 1 or 2, a line keeps the exact pixels the renderer fills
// without this module, because `grid` states the renderer's own rule: with
// no antialiasing, it fills a pixel where a shape covers its center.

use std::cell::Cell;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Color, Rectangle};

use super::{area, extent};

thread_local! {
    // The panel pixels one logical pixel spans. The canvas does not say
    // this, so the browser states it on every rescale. The frame loop
    // draws on one thread, so the value belongs to that thread.
    static DENSITY: Cell<f32> = const { Cell::new(1.0) };
}

/// State the panel pixels one logical pixel spans.
pub fn state(scale: f32) {
    if scale.is_finite() && scale > 0.0 {
        DENSITY.set(scale);
    }
}

/// The panel pixels one logical pixel spans.
pub fn density() -> f32 {
    DENSITY.get()
}

/// The panel pixel an edge at this place draws on, counted from the edge
/// of the frame: the first one whose center is at the edge or past it,
/// which is where the renderer starts to fill. Two shapes that share an
/// edge therefore share a panel pixel, with no gap and no overlap.
pub fn index(at: f32) -> f32 {
    (at * density() - 0.5).ceil()
}

/// The place of an edge moved to the panel pixel it draws on.
pub fn grid(at: f32) -> f32 {
    index(at) / density()
}

// The thickness of a line in whole panel pixels, and never less than one.
fn thickness(of: f32) -> f32 {
    (of * density()).round().max(1.0)
}

/// A line that runs across, on whole panel pixels. Its height is its
/// thickness.
pub fn level(line: Rectangle) -> Rectangle {
    let (left, top) = (grid(line.x), grid(line.y));
    area(
        left,
        top,
        grid(line.x + line.width) - left,
        thickness(line.height) / density(),
    )
}

/// A line that runs down, on whole panel pixels. Its width is its
/// thickness.
pub fn upright(line: Rectangle) -> Rectangle {
    let (left, top) = (grid(line.x), grid(line.y));
    area(
        left,
        top,
        thickness(line.width) / density(),
        grid(line.y + line.height) - top,
    )
}

/// The rectangle and the width of a stroke centered on `around`, moved so
/// that its outer edge is on whole panel pixels and its four sides are
/// one thickness. On a whole scale the sides are even wherever the stroke
/// is, so it stays where it was asked for.
pub fn stroked(around: Rectangle, width: f32) -> (Rectangle, f32) {
    if density().fract() == 0.0 {
        return (around, width);
    }
    let half = width / 2.0;
    let (left, top) = (grid(around.x - half), grid(around.y - half));
    let right = grid(around.x + around.width + half);
    let foot = grid(around.y + around.height + half);
    let width = thickness(width) / density();
    let around = area(
        left + width / 2.0,
        top + width / 2.0,
        right - left - width,
        foot - top - width,
    );
    (around, width)
}

/// Fill a line that is already on whole panel pixels.
pub fn fill(frame: &mut canvas::Frame<Renderer>, line: Rectangle, color: Color) {
    frame.fill_rectangle(line.position(), extent(line), color);
}

/// Stroke the outline of `around` with sides of one thickness.
pub fn outline(frame: &mut canvas::Frame<Renderer>, around: Rectangle, width: f32, color: Color) {
    let (around, width) = stroked(around, width);
    frame.stroke_rectangle(
        around.position(),
        extent(around),
        canvas::Stroke::default()
            .with_color(color)
            .with_width(width),
    );
}

#[cfg(test)]
mod tests {
    use super::*;

    // The scales of a 768, a 720, a 1080, and a 2160 line panel.
    const SCALES: [f32; 4] = [768.0 / 1080.0, 720.0 / 1080.0, 1.0, 2.0];

    // The places a scroll can leave a line at.
    fn places() -> impl Iterator<Item = f32> {
        (0..400).map(|step| 90.0 + step as f32 * 0.13)
    }

    // The panel pixels the renderer fills between two edges: every one
    // whose center is at the first or past it, and before the second.
    fn filled(from: f32, to: f32) -> Vec<i32> {
        (0..4000)
            .filter(|pixel| {
                let center = (*pixel as f32 + 0.5) / density();
                center > from - 1e-3 && center < to - 1e-3
            })
            .collect()
    }

    #[test]
    fn a_thin_line_draws_at_every_place_and_at_one_thickness() {
        for (scale, thick, expected) in [
            (SCALES[0], 1.0, 1),
            (SCALES[1], 1.0, 1),
            (SCALES[0], 2.0, 1),
            (SCALES[0], 4.0, 3),
            (SCALES[1], 4.0, 3),
            (SCALES[2], 1.0, 1),
            (SCALES[2], 4.0, 4),
            (SCALES[3], 1.0, 2),
        ] {
            state(scale);
            for at in places() {
                let across = level(area(96.0, at, 500.0, thick));
                let down = upright(area(at, 96.0, thick, 500.0));
                let rows = filled(across.y, across.y + across.height);
                let columns = filled(down.x, down.x + down.width);
                assert_eq!(rows.len(), expected, "{thick} at {at}, scale {scale}");
                assert_eq!(columns.len(), expected, "{thick} at {at}, scale {scale}");
            }
        }
    }

    #[test]
    fn a_line_on_a_whole_scale_keeps_the_pixels_the_renderer_fills() {
        for scale in [1.0, 2.0] {
            state(scale);
            for at in places() {
                let line = area(at, at, 300.0, 4.0);
                let moved = level(line);
                assert_eq!(
                    filled(moved.y, moved.y + moved.height),
                    filled(line.y, line.y + line.height),
                    "{at} at scale {scale}"
                );
                assert_eq!(
                    filled(moved.x, moved.x + moved.width),
                    filled(line.x, line.x + line.width),
                    "{at} at scale {scale}"
                );
            }
        }
    }

    #[test]
    fn the_four_sides_of_an_outline_are_one_thickness() {
        for scale in SCALES {
            state(scale);
            let expected = (4.0 * scale).round() as usize;
            for at in places() {
                let (around, width) = stroked(area(at, at + 0.4, 270.3, 405.7), 4.0);
                let half = width / 2.0;
                for edge in [
                    around.x,
                    around.x + around.width,
                    around.y,
                    around.y + around.height,
                ] {
                    let side = filled(edge - half, edge + half);
                    assert_eq!(side.len(), expected, "{edge} at scale {scale}");
                }
            }
        }
    }

    // A dashed stroke counts its dashes from the corner, so even a move of
    // half a pixel would shift every dash.
    #[test]
    fn an_outline_on_a_whole_scale_does_not_move() {
        for scale in [1.0, 2.0] {
            state(scale);
            for at in places() {
                let around = area(at, at + 0.4, 270.3, 405.7);
                assert_eq!(stroked(around, 1.0), (around, 1.0), "scale {scale}");
            }
        }
    }

    // An edge that is on a panel pixel already stays there, so a shape
    // that goes through the grid twice does not move.
    #[test]
    fn an_edge_on_the_grid_stays_there() {
        for scale in SCALES {
            state(scale);
            for at in places() {
                assert_eq!(index(grid(at)), index(at), "{at} at scale {scale}");
            }
        }
    }

    #[test]
    fn a_line_of_no_length_draws_nothing() {
        state(SCALES[0]);
        assert_eq!(level(area(96.3, 90.0, 0.0, 4.0)).width, 0.0);
        assert_eq!(upright(area(96.3, 90.0, 4.0, 0.0)).height, 0.0);
    }

    #[test]
    fn a_scale_that_is_no_scale_is_ignored() {
        state(2.0);
        for scale in [0.0, -1.0, f32::NAN, f32::INFINITY] {
            state(scale);
            assert_eq!(density(), 2.0);
        }
    }
}
