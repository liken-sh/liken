//! Rows that a person moves through: how many of them there is room for, which
//! ones are in sight, and the list of songs.
use std::ops::Range;

use super::{
    Canvas, GAP, Layout, Sheet, grid, hints,
    lane::LEFT,
    pen::{self, Side::*},
};
use crate::{
    contract::Row,
    look::{self, muted, text},
};

/// The space between the rows and the baseline of the foot. The places of a song
/// are in it.
pub const BELOW: f32 = 104.;

/// The rows that are in sight when there is room for this many of them. The list
/// moves only as far as it must to show the lit one.
pub fn window(count: usize, lit: Option<usize>, room: usize, old: usize) -> Range<usize> {
    let mut first = old.min(count.saturating_sub(room));
    if let Some(lit) = lit {
        first = first.clamp((lit + 1).saturating_sub(room), lit);
    }
    first..count.min(first + room)
}

/// The words about the rows that aren't in sight.
pub fn hidden(window: &Range<usize>, count: usize) -> String {
    let sides = [(window.start, "above"), (count - window.end, "below")];
    let there = sides.iter().filter(|(count, _)| *count > 0);
    let words: Vec<_> = there
        .map(|(count, side)| format!("{count} {side}"))
        .collect();
    words.join(", ")
}

/// Where a list of rows begins and ends.
pub fn place(layout: &Layout) -> (f32, f32) {
    let top = grid::TUNER.0 + grid::TUNER.1;
    (top, hints::base(layout) - BELOW)
}

/// The height of a song in the list, and the size of its name.
const TALL: f32 = 58.;
const NAME: f32 = 33.;

/// The songs and the sessions.
#[derive(Debug, Clone, PartialEq)]
pub struct List {
    pub window: Range<usize>,
    count: usize,
    rows: Vec<Row>,
}

impl List {
    pub fn of(rows: &[Row], layout: &Layout, old: Option<&Self>) -> Self {
        let (top, bottom) = place(layout);
        let room = ((bottom - top) / TALL) as usize;
        let lit = rows.iter().position(|row| row.lit);
        let window = window(rows.len(), lit, room, old.map_or(0, |old| old.window.start));
        Self {
            count: rows.len(),
            rows: rows[window.clone()].to_vec(),
            window,
        }
    }
}

impl Sheet<'_> {
    pub fn list(&self, f: &mut Canvas, list: &List) {
        let (top, bottom) = place(&self.layout);
        let right = self.layout.right();
        for (i, row) in list.rows.iter().enumerate() {
            let y = top + i as f32 * TALL;
            if row.lit {
                self.band(f, (LEFT - 14., right + 14.), y, TALL);
            }
            let base = look::centered(y + TALL / 2., NAME);
            let note = row.note.as_deref().unwrap_or_default();
            self.text(f, (right, base), note, 26., muted(), Right);
            let room = right - LEFT - pen::width(note, 26.) - 40.;
            let color = if row.lit { text() } else { muted() };
            let end = if row.typing {
                self.typed(f, (LEFT, base), &row.name, NAME, room) - LEFT
            } else {
                self.name(f, (LEFT, base), &row.name, NAME, color, room);
                pen::width(&row.name, NAME)
            };
            let x = end + 2. * GAP;
            if let Some(small) = beginning(&row.print, 22., room - x) {
                self.text(f, (LEFT + x, base), small, 22., muted(), Left);
            }
            self.rect(f, LEFT, y + TALL - 1., right - LEFT, 1., look::RULE);
        }
        self.hidden(f, LEFT, bottom + 36., &hidden(&list.window, list.count));
    }

    pub fn hidden(&self, f: &mut Canvas, x: f32, base: f32, words: &str) {
        self.text(f, (x, base), words, 20., muted(), Left);
    }
}

/// As many of these pieces as fit into the room, without the last ones.
pub fn beginning(pieces: &[String], size: f32, room: f32) -> Option<String> {
    let mut counts = (1..=pieces.len()).rev();
    counts.find_map(|count| {
        let small = pieces[..count].join(" · ");
        (pen::width(&small, size) <= room).then_some(small)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_lit_row_is_in_sight_and_the_list_moves_no_further_than_that() {
        for (count, lit, room, old, want) in [
            (3, Some(2), 8, 0, 0..3),
            (20, None, 8, 0, 0..8),
            (20, Some(7), 8, 0, 0..8),
            (20, Some(8), 8, 0, 1..9),
            (20, Some(19), 8, 0, 12..20),
            (20, Some(12), 8, 12, 12..20),
            (20, Some(11), 8, 12, 11..19),
            (5, Some(4), 8, 12, 0..5),
            (5, None, 3, 12, 2..5),
        ] {
            assert_eq!(window(count, lit, room, old), want, "{count} {lit:?} {old}");
        }
    }

    #[test]
    fn the_page_says_how_many_rows_are_out_of_sight() {
        for (window, count, want) in [
            (0..5, 5, ""),
            (2..5, 5, "2 above"),
            (0..5, 9, "4 below"),
            (1..5, 7, "1 above, 2 below"),
        ] {
            assert_eq!(hidden(&window, count), want);
        }
    }
}
