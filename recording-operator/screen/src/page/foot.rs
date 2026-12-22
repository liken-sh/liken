//! The bottom line of the page: what the space bar does, and one fact.

use iced_wgpu::Renderer;
use iced_widget::canvas::Frame;
use iced_winit::core::{Point, Rectangle};

use super::pen::{self, Side};
use super::{Layout, snapped};
use crate::look;
use crate::studio::Status;
use crate::words::{Tone, Words};

/// The height of the line.
pub const HEIGHT: f32 = 48.0;

const KEY: &str = "space";

pub fn draw(frame: &mut Frame<Renderer>, layout: &Layout, words: &Words) {
    let inside = layout.inside();
    let height = layout.text(HEIGHT);
    let room = Rectangle {
        y: inside.y + inside.height - height,
        height,
        ..inside
    };
    let size = layout.text(look::SMALL);
    let quiet = match words.status {
        Status::Ready => look::quiet(),
        _ => look::muted(),
    };
    let y = room.y + (height - look::line_box(size)) / 2.0;

    let mut left = room.x;
    if let Some(action) = words.action {
        left += key(frame, layout, words.status, room) + layout.text(14.0);
        pen::write(
            frame,
            action,
            Point::new(left, y),
            Side::Left,
            size,
            f32::INFINITY,
            quiet,
        );
        left += pen::measure(action, size, f32::INFINITY).width + layout.of(40.0);
    }
    if let Some(fact) = &words.fact {
        let right = room.x + room.width;
        pen::write(
            frame,
            pen::cut(&fact.text, size, right - left),
            Point::new(right, y),
            Side::Right,
            size,
            f32::INFINITY,
            match fact.tone {
                Tone::Warning => look::amber(),
                _ => quiet,
            },
        );
    }
}

/// The key cap. Returns its width.
fn key(frame: &mut Frame<Renderer>, layout: &Layout, status: Status, room: Rectangle) -> f32 {
    let size = layout.text(look::SMALL);
    let around = layout.text(20.0);
    let width = pen::measure(KEY, size, f32::INFINITY).width + 2.0 * around;
    let cap = Rectangle { width, ..room };
    let line = layout.of(2.0).max(1.0).round();

    // The outline is a filled shape with the background on top of it,
    // because a stroke lies half on each side of its path and blurs.
    let (at, whole) = snapped(cap);
    let radius = layout.of(8.0);
    let outer = Rectangle::new(at, whole);
    let color = look::faded(look::muted(), look::DIM);
    frame.fill(&look::rounded(outer, radius), color);
    frame.fill(
        &look::rounded(outer.shrink(line), radius - line),
        look::background(status),
    );
    pen::write(
        frame,
        KEY,
        Point::new(
            cap.x + around,
            cap.y + (cap.height - look::line_box(size)) / 2.0,
        ),
        Side::Left,
        size,
        f32::INFINITY,
        look::text(),
    );
    width
}
