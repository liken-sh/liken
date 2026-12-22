//! The black screen of a studio where nothing happens. `control` decides
//! when, because it knows the settings and the key, and says so in the line.

use iced_winit::core::Color;

use crate::studio::{Status, Studio};

/// The only color of a dark screen, so that a panel gives as little light as
/// it can.
pub const BLACK: Color = Color::BLACK;

/// Whether the screen is black at second `at`. A black screen says nothing,
/// so each doubt lights it: a stream that ended or went silent, and a line
/// that asks for a dark screen although it has something else to say.
pub fn covers(studio: &Studio, at: f64) -> bool {
    let line = studio.line();
    line.dark && line.message.is_none() && studio.status(at) == Status::Ready
}
