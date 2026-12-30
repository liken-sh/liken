//! Where the clock of the room is: the beat, its bar, and the tempo. They have the
//! place of the tuner's letter, where a player looks before a take too.
use super::{
    Canvas, Sheet,
    lane::{LEFT, Lane},
    pen::{self, Side::*},
};
use crate::{
    contract::Clock,
    look::{muted, text},
};
use iced_winit::core::Size;

/// The sizes of the beat, of the words beside it, and of the tempo, in a high tuner
/// and in a low one.
const SIZES: [f32; 3] = [260., 58., 33.];
const LOW_SIZES: [f32; 3] = [110., 40., 26.];

/// The smallest words, and the space before them.
const LEAST: f32 = 26.;
const GAP: f32 = 24.;

impl Sheet<'_> {
    /// Nothing moves or flashes here. A number takes the place of another one, and
    /// it is bright only while somebody waits for their turn.
    pub fn clock(&self, f: &mut Canvas, clock: &Clock) {
        let grid = &self.p.fixed.grid;
        let base = super::tuner::base(grid);
        let lane = Lane::whole(&self.layout, self.p.now);
        let [large, words, small] = if grid.dense { LOW_SIZES } else { SIZES };
        let tempo = if grid.dense {
            base + 40.
        } else {
            grid.tuner.0 + 22.
        };
        let width = lane.number - LEFT;
        let room = |width| Size::new(width, f32::INFINITY);
        let size = pen::fit(&clock.tempo, &[small, 0.8 * small], room(width));
        self.text(f, (LEFT, tempo), &*clock.tempo, size, text(), Left);

        let Some(beat) = clock.beat else {
            // Nobody knows the beat, so the words have its place.
            let sizes = [1.5 * words, words];
            let size = pen::fit(&clock.place, &sizes, room(width));
            self.text(f, (LEFT, base), &*clock.place, size, text(), Left);
            return;
        };
        let ink = if clock.count_in { text() } else { muted() };
        let beat = beat.to_string();
        let left = width - pen::width(&beat, large) - GAP;
        self.text(f, (LEFT, base), beat, large, ink, Left);
        let size = pen::fit(&clock.place, &[words, 33., LEAST], room(left));
        self.text(f, (lane.number, base), &*clock.place, size, text(), Right);
    }
}
