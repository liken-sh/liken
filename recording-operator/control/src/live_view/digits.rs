//! The digit of each row of the live view.

use super::rows::MainRow;
use crate::facts::{Facts, RoomState};
use crate::pages::{Open, Pages};
use crate::time::{Span, Time};

/// How long the watches of a program that just began can take to show every row.
const ROWS_SETTLE: Span = Span::seconds(5);

/// The rows of the live view by their digits. A digit stays with its row while the page is
/// open: somebody has it in mind, and the wrong one mutes somebody else.
#[derive(Clone, Debug, Default)]
pub(crate) struct RowNumbers {
    /// It's missing until the rows have been the same for [`ROWS_SETTLE`].
    kept: Option<Vec<String>>,
    /// The rows before that, and when they last changed.
    latest: Vec<String>,
    since: Time,
}

/// The key of a row, such as 1, 0 for the tenth, and ⇧1 for the eleventh. A row after the
/// twentieth has none.
pub(crate) fn digit_cap(row: usize) -> Option<String> {
    let digit = (row + 1) % 10;
    match row {
        0..10 => Some(digit.to_string()),
        10..20 => Some(format!("⇧{digit}")),
        _ => None,
    }
}

/// The keys of some rows as the help prints them.
pub(crate) fn digit_caps(rows: &[usize]) -> String {
    match rows.last().copied().unwrap_or(0) {
        0 => "1".into(),
        last @ 1..10 => format!("1 – {}", (last + 1) % 10),
        10 => "1 – 0 shift 1".into(),
        last => format!("1 – 0 shift 1 – {}", (last + 1) % 10),
    }
}

impl Pages {
    /// The ids of the rows by their digits. A new row gets the next digit, and the one of a row
    /// that is gone stays free.
    pub(super) fn numbered(&self, f: &Facts) -> Vec<String> {
        let mut numbers = self.numbers.kept.clone().unwrap_or_default();
        for row in f.main_rows() {
            let id = row.id();
            if !numbers.contains(&id) {
                numbers.push(id);
            }
        }
        numbers
    }

    /// Remembers the digits while somebody can see them. A room that can't start a session has
    /// another page, but one that is being recorded keeps its rows without its mixer.
    pub(crate) fn keep_numbers(&mut self, f: &Facts) {
        let hidden =
            f.room.blocked && !matches!(f.room.state, RoomState::Starting | RoomState::Recording);
        if self.song.is_some() || self.open == Open::Songs || f.dark || hidden {
            self.numbers = RowNumbers::default();
            return;
        }
        let now = self.numbered(f);
        let numbers = &mut self.numbers;
        if numbers.kept.is_none() && numbers.latest != now {
            numbers.latest.clone_from(&now);
            numbers.since = f.now;
        }
        if numbers.kept.is_some() || f.now - numbers.since >= ROWS_SETTLE {
            // At the start, no row has been there yet, so there is nothing to keep.
            numbers.kept = (!now.is_empty()).then_some(now);
        }
    }

    /// The row with a digit, from 0, unless it is gone.
    pub(super) fn numbered_row<'a>(&self, f: &'a Facts, number: usize) -> Option<MainRow<'a>> {
        let id = self.numbered(f).into_iter().nth(number)?;
        f.main_rows().into_iter().find(|row| row.id() == id)
    }

    /// The digits, from 0, that have a row.
    pub(crate) fn numbers_on(&self, f: &Facts) -> Vec<usize> {
        let there: Vec<_> = f.main_rows().iter().map(MainRow::id).collect();
        let numbered = self.numbered(f);
        (0..numbered.len())
            .filter(|number| there.contains(&numbered[*number]))
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use std::sync::Arc;

    use recording::Sequencer;

    use super::*;
    use crate::inputs::{InputRow, InputTrack};

    /// The kinds of the rows, in the order in which the page has them.
    const INPUTS: &str = "inputs";
    const SEQUENCERS: &str = "Sequencers";

    fn learn(f: &mut Facts, kind: &str) {
        if kind == INPUTS {
            f.inputs = ["guitar", "vocal"].map(row).into();
        } else {
            let named = |name: &str| {
                let mut sequencer = Sequencer::default();
                sequencer.metadata.name = name.into();
                Arc::new(sequencer)
            };
            f.clock.sequencers = ["click", "drums"].map(named).into();
        }
    }

    fn row(name: &str) -> InputRow {
        InputRow {
            name: name.into(),
            tracks: vec![InputTrack {
                name: name.into(),
                input: format!("rack-{name}"),
                muted: Some(false),
                ..InputTrack::default()
            }],
            ..InputRow::default()
        }
    }

    /// The watches of a program that just began show the rows one after another. The digits are
    /// those of the page, from the top, whichever came first.
    #[test]
    fn the_caps_of_the_rows() {
        for (row, want) in [(0, "1"), (9, "0"), (10, "⇧1"), (19, "⇧0")] {
            assert_eq!(digit_cap(row).as_deref(), Some(want));
        }
        assert_eq!(digit_cap(20), None);
        for (last, want) in [
            (0, "1"),
            (3, "1 – 4"),
            (9, "1 – 0"),
            (10, "1 – 0 shift 1"),
            (13, "1 – 0 shift 1 – 4"),
        ] {
            assert_eq!(digit_caps(&[0, last]), want);
        }
    }

    #[test]
    fn the_digits_wait_for_every_row() {
        for order in [[INPUTS, SEQUENCERS], [SEQUENCERS, INPUTS]] {
            for first in [0, 1, 1000] {
                let (mut pages, mut f) = (Pages::default(), Facts::default());
                f.now = Time::from_nanoseconds(1_797_898_502_000_000_000);
                let began = f.now;
                pages.tick(&f);
                f.now = began + Span::millis(first);
                learn(&mut f, order[0]);
                pages.tick(&f);
                f.now = f.now + Span::seconds(4);
                learn(&mut f, order[1]);
                pages.tick(&f);
                let shown: Vec<_> = f.main_rows().iter().map(MainRow::id).collect();
                assert_eq!(shown.len(), 4);
                assert_eq!(pages.numbered(&f), shown, "{order:?} after {first} ms");
            }
        }
    }
}
