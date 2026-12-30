//! The clock of the room, on a line below the letter of the tuner: the bar with its beat,
//! and the tempo with the meter.
use super::{
    Canvas, Sheet,
    lane::{LEFT, Lane},
    pen::{self, Side::*},
    tuner,
};
use crate::{
    contract::Clock,
    look::{muted, text},
};
use iced_winit::core::Size;

/// The sizes of the bar and the beat, and of the tempo.
const PLACE: [f32; 3] = [40., 33., 26.];
const TEMPO: f32 = 26.;

/// The least space between the two.
const GAP: f32 = 24.;

impl Sheet<'_> {
    /// Nothing moves or flashes here. A number takes the place of another one. Only a
    /// count-in has a large number, because somebody waits for their turn then.
    pub fn clock(&self, f: &mut Canvas, clock: &Clock) {
        let left = self.tempo(f, &clock.tempo);
        let place = match clock.beat {
            Some(beat) if clock.count_in => {
                self.large(f, beat);
                clock.place.clone()
            }
            Some(beat) => format!("{} · beat {beat}", clock.place),
            None => clock.place.clone(),
        };
        let room = left - GAP - LEFT;
        let size = pen::fit(&place, &PLACE, Size::new(room, f32::INFINITY));
        let base = tuner::line(&self.p.fixed.grid);
        self.name(f, (LEFT, base), &place, size, text(), room);
    }

    /// The tempo and the meter, also while the clock stands. Gives their left edge.
    pub fn tempo(&self, f: &mut Canvas, tempo: &str) -> f32 {
        let lane = Lane::whole(&self.layout, self.p.now);
        let base = tuner::line(&self.p.fixed.grid);
        self.text(f, (lane.number, base), tempo, TEMPO, muted(), Right);
        lane.number - pen::width(tempo, TEMPO)
    }
}
