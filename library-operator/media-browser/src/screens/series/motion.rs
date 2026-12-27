// A series' page in motion. The wall under the header scrolls down to
// keep the focused still or row in view, and every row under the seasons
// scrolls across to keep its anchor in view. Each scroll eases from where
// it is drawn to where a press puts it, and the browser's focus outline
// travels to the focused still, bar, button, mark, poster, or headshot at
// the place those scrolls come to rest. The header holds while focus is
// on the wall or on the header's own row, so a press between the two
// moves the outline and no scroll. A press from the wall to a row under
// the seasons eases the header up out of the frame and the wall up with
// it, on the same curve and over the same time, and a press back eases
// both back.

use iced_winit::core::Rectangle;

use super::page::{
    Placed, RAIL, marked, marks, placed, row_at, rows, status, status_line, stills, studio_box,
    under,
};
use super::{Focus, Series, layout, row};
use crate::clock::Time;
use crate::look;
use crate::views::across::Across;
use crate::views::{self, buttons, rail, wall, watch as line};

impl Series {
    /// The rectangle the focus outline goes to on this page at these
    /// bounds: around the focused button, mark, still, bar, member,
    /// heading, headshot, or studio, at the place every scroll comes to
    /// rest.
    pub fn marked(&self, bounds: Rectangle) -> Option<Rectangle> {
        let placed = placed(self, bounds);
        let around = match self.focus {
            Focus::Buttons(_) | Focus::Episode(..) | Focus::EpisodeMark(..) => self.row_box(bounds),
            Focus::Still(index) => self.still_box(&placed, index),
            Focus::Rail(bar) => {
                let (side, fit) = RAIL;
                rail::focused(layout::rail(placed.whole), &self.bars, Some(bar), side, fit)
            }
            Focus::Franchise(..) | Focus::Stripe(..) | Focus::More(..) => {
                rows(self, &placed, placed.offset, Some(self.focus))
                    .iter()
                    .find_map(Across::focused)
            }
            Focus::Studio(index) => studio_box(self, &placed, index),
        };
        around.map(views::marked)
    }

    // The box of the focused button or mark of the playback row.
    fn row_box(&self, bounds: Rectangle) -> Option<Rectangle> {
        let at = row_at(self, bounds);
        if let Some(place) = marked(self, self.focus) {
            let (status, marks) = (status(self), marks(self));
            // The row keeps one width for the time a play ends, so the marks
            // stand at one place at any time of the day.
            let ends = self.ends(Time::default());
            let line = status_line(self, &status, &marks, Some(place), &ends);
            return line::focused(&line, under(at));
        }
        let Focus::Episode(_, index) = self.focus else {
            return None;
        };
        let words = row::Button::drawn(&self.buttons());
        let names: Vec<&str> = words.iter().map(|(_, name)| name.as_ref()).collect();
        (index < names.len()).then(|| buttons::button(&names, index, at))
    }

    // The box of one still in the grid of its season, where the wall
    // comes to rest.
    fn still_box(&self, placed: &Placed, index: usize) -> Option<Rectangle> {
        let season = self.seasons.iter().position(|season| {
            index >= season.run.first && index < season.run.first + season.run.count
        })?;
        let grid = stills(self, placed, season, placed.offset, Some(self.focus));
        wall::focused(&grid)
    }

    /// Follow the places the header, the wall, and every row under the
    /// seasons scroll to at these bounds: ease there on the pace of a
    /// press, or snap there where nothing pressed. The answer is the
    /// second the last scroll comes to rest.
    pub fn follow(&mut self, bounds: Rectangle, at: f64, pace: Option<f64>) -> f64 {
        let placed = placed(self, bounds);
        let across: Vec<f32> = rows(self, &placed, placed.offset, Some(self.focus))
            .iter()
            .map(Across::scrolled)
            .collect();
        let down = self.scroll.follow(placed.offset, at, pace, look::SCROLL);
        let lift = self.lift.follow(placed.lift, at, pace, look::SCROLL);
        down.max(lift).max(self.rows.follow(&across, at, pace))
    }
}

#[cfg(test)]
mod tests;
