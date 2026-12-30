//! The three columns of a row: the name, the level beside it, and the trace,
//! which ends at now.
use iced_winit::core::Point;

use super::{Layout, grid::Grid};
use crate::history::SHOWN;

/// The left edge of the names.
pub const LEFT: f32 = 60.;

/// The right edge of the levels when the rows are all below each other. A row has
/// room for a key, a name with its number, a badge, and a level.
const NUMBER: f32 = FROM - 22.;

/// The start of the time axis on every page whose rows are all below each other.
pub const FROM: f32 = 560.;

/// The width of a label with its level when the rows are in two columns. The name of
/// most inputs fits in it beside a key and a badge.
const LABEL: f32 = 330.;

#[derive(Debug, Clone, Copy)]
pub struct Lane {
    unit: f32,
    pub left: f32,
    /// The right edge of the levels.
    pub number: f32,
    pub from: f32,
    pub to: f32,
    pub now: f64,
}

impl Lane {
    /// The columns of a page whose rows are all below each other.
    pub fn whole(layout: &Layout, now: f64) -> Self {
        Self {
            unit: layout.unit,
            left: LEFT,
            number: NUMBER,
            from: FROM,
            to: layout.right(),
            now,
        }
    }

    /// The columns for one column of rows.
    pub fn of(layout: &Layout, grid: &Grid, column: usize, now: f64) -> Self {
        let whole = Self::whole(layout, now);
        if grid.columns < 2 {
            return whole;
        }
        let width = (whole.to - whole.left - 60.) / 2.;
        let left = whole.left + column as f32 * (width + 60.);
        Self {
            left,
            number: left + LABEL,
            from: left + LABEL + 22.,
            to: left + width,
            ..whole
        }
    }

    /// The place of a second. It moves by whole pixels, so an edge is as
    /// sharp in motion as at rest.
    pub fn x(&self, t: f64) -> f32 {
        let scale = f64::from(self.to - self.from) / SHOWN * f64::from(self.unit);
        self.to - ((self.now - t) * scale).round() as f32 / self.unit
    }

    /// Like [`Lane::x`], but never outside of the trace.
    pub fn within(&self, t: f64) -> f32 {
        self.x(t).clamp(self.from, self.to)
    }

    /// The second at this place.
    pub fn time(&self, x: f32) -> f64 {
        self.now - f64::from((self.to - x) / (self.to - self.from)) * SHOWN
    }

    /// The second at the left edge.
    pub fn first(&self) -> f64 {
        self.now - SHOWN
    }

    pub fn point(&self, x: f32, y: f32) -> Point {
        Point::new(x * self.unit, y * self.unit)
    }
}
