//! The state, the clock and the key, and the frame that they belong to.
//!
//! A closed solid frame means that sound is being saved. No other state has
//! one, so the frame alone answers that from across the room.
use iced_winit::core::{Color, Rectangle};

use super::{
    Canvas, Sheet,
    lane::LEFT,
    pen::{self, Side::*},
};
use crate::{
    look::{self, amber, muted, text},
    studio::Status,
    words::{Tile, Tone},
};

/// The height of the header, and the width of the frame's other sides.
const BAND: f32 = 96.;
const SIDE: f32 = 28.;

/// The length of a dash with the gap after it, and the part that is filled.
const DASH: f32 = 160.;
const FILLED: f32 = 0.6;

/// The left edge of the clock, over the start of the time axis.
const CLOCK: f32 = 520.;

/// The dashes along a side of this length. Both ends have one, so that the
/// corners are filled.
fn dashes(length: f32) -> Vec<(f32, f32)> {
    let count = (length / DASH).round().max(1.);
    let step = length / (count - 1. + FILLED);
    (0..count as usize)
        .map(|i| (i as f32 * step, step * FILLED))
        .collect()
}

impl Sheet<'_> {
    pub fn frame(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        let (width, height) = (self.layout.size.width / u, self.layout.size.height / u);
        match self.p.status() {
            Status::Ready | Status::Starting => {}
            Status::Recording => {
                let red = look::RED;
                self.rect(f, 0., 0., width, BAND, red);
                self.rect(f, 0., height - SIDE, width, SIDE, red);
                for x in [0., width - SIDE] {
                    self.rect(f, x, BAND, SIDE, height - BAND - SIDE, red);
                }
            }
            Status::Interrupted => self.rect(f, 0., 0., width, BAND, amber()),
            Status::Stopping => self.dashed(f, (width, height), look::RED),
            Status::Unknown(_) => self.dashed(f, (width, height), amber()),
        }
    }

    fn dashed(&self, f: &mut Canvas, (width, height): (f32, f32), color: Color) {
        for (x, long) in dashes(width) {
            self.rect(f, x, 0., long, SIDE, color);
            self.rect(f, x, height - SIDE, long, SIDE, color);
        }
        for (y, long) in dashes(height) {
            self.rect(f, 0., y, SIDE, long, color);
            self.rect(f, width - SIDE, y, SIDE, long, color);
        }
    }

    pub fn header(&self, f: &mut Canvas) {
        let fixed = &self.p.fixed;
        let words = &fixed.words;
        // The ground of the header, and the colors of its text.
        let (ground, ink, soft) = match words.status {
            Status::Recording => (look::RED, Color::WHITE, Color::WHITE),
            Status::Interrupted => (amber(), self.ground, self.ground),
            _ => (self.ground, text(), muted()),
        };
        let dashed = matches!(words.status, Status::Stopping | Status::Unknown(_));
        let base = if dashed { 88. } else { 72. };
        let mut left = LEFT;
        if words.status == Status::Recording {
            let u = self.layout.unit;
            let dot = Rectangle {
                x: LEFT * u,
                y: (base - 37.) * u,
                width: 30. * u,
                height: 30. * u,
            };
            f.fill(&look::rounded(dot, 15. * u), ink);
            left += 44.;
        }
        let state = if words.status == Status::Ready && words.action.is_none() {
            amber()
        } else {
            ink
        };
        self.text(f, (left, base), words.state, 64., state, Left);

        let right = match words.action {
            Some(action) => self.key(f, action, base - 12., (ground, ink, soft)) - 40.,
            None => self.layout.right(),
        };
        let mut x = CLOCK;
        if let Some(clock) = &fixed.clock {
            self.text(f, (x, base), clock, 64., ink, Left);
            x += pen::width(clock, 64.) + 40.;
        }
        let end = self.tiles(f, (x, right), &words.tiles);
        if let Some(fact) = &words.fact {
            let color = match fact.tone {
                Tone::Warning => amber(),
                Tone::Quiet => soft,
                _ => ink,
            };
            self.name(f, (x, base), &fact.text, 36., color, end - x);
        }
    }

    /// Draws the space bar with what it does, and gives its left edge.
    fn key(
        &self,
        f: &mut Canvas,
        action: &str,
        base: f32,
        (ground, ink, soft): (Color, Color, Color),
    ) -> f32 {
        let u = self.layout.unit;
        let label = self.layout.right() - pen::width(action, 36.);
        self.text(f, (label, base), action, 36., soft, Left);
        let width = pen::width("space", 36.) + 32.;
        let x = label - width - 16.;
        let cap = Rectangle {
            x: x * u,
            y: (base - 37.) * u,
            width: width * u,
            height: 52. * u,
        };
        let line = (2.5 * u).max(1.);
        f.fill(&look::rounded(cap, 8. * u), soft);
        f.fill(&look::rounded(cap.shrink(line), 6. * u), ground);
        self.text(f, (x + 16., base), "space", 36., ink, Left);
        x
    }

    /// Draws as many tiles as fit before the key, and gives the left edge of
    /// the first. The most important one is at the right.
    fn tiles(&self, f: &mut Canvas, (left, right): (f32, f32), tiles: &[Tile]) -> f32 {
        let width = |tile: &Tile, size: f32| pen::width(&tile.text, size) + 40.;
        let all = |size: f32| {
            tiles
                .iter()
                .map(|tile| width(tile, size) + 16.)
                .sum::<f32>()
        };
        let size = if all(36.) <= right - left { 36. } else { 26. };
        let mut x = right;
        for tile in tiles {
            let width = width(tile, size);
            if x - width < left {
                break;
            }
            let u = self.layout.unit;
            let shape = Rectangle {
                x: (x - width) * u,
                y: 16. * u,
                width: width * u,
                height: (BAND - 32.) * u,
            };
            let (ground, ink) = if tile.over {
                (look::background(Status::Recording), amber())
            } else {
                (amber(), look::background(Status::Recording))
            };
            f.fill(&look::rounded(shape, 6. * u), ground);
            let base = 48. + size / 3.;
            self.text(f, (x - width / 2., base), &tile.text, size, ink, Center);
            x -= width + 16.;
        }
        x
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_dashed_side_reaches_both_of_its_ends() {
        for length in [1080., 1600., 1920., 3456.] {
            let dashes = dashes(length);
            let (at, long) = dashes[dashes.len() - 1];
            assert_eq!(dashes[0].0, 0.);
            assert!((at + long - length).abs() < 0.01, "{length}");
            assert!(dashes.len() > 2);
        }
    }
}
