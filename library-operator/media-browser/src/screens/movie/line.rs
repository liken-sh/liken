// The button that plays a work from a line of dialogue. A search that
// found the work by the line opens its page with this button in the row
// and the focus on it.
//
// The play starts a few seconds before the line, so the first words are
// not lost. It is recorded against the screen alone, as a trailer is: it
// moves no one's place in the work, finishes nothing, and puts nothing in
// the continue-watching row. A person who wants to watch the whole work
// has Play or Resume beside it.

use super::{Focus, Movie, row};

/// How many seconds before the line the play starts.
const LEAD: i64 = 5;

/// The second a play from this line starts at.
pub fn start(at: i64) -> i64 {
    (at - LEAD).max(0)
}

/// The row with the line's button in it. It stands after the buttons that
/// play the work, which stay where they are on every page. It takes the
/// place of the trailer and of "Pick up here", because the text column has
/// no room for a fourth button.
pub fn joined(mut row: Vec<row::Button>, line: Option<i64>) -> Vec<row::Button> {
    if let Some(at) = line {
        row.retain(|button| {
            matches!(
                button,
                row::Button::Play | row::Button::Resume | row::Button::StartOver
            )
        });
        row.push(row::Button::From(at));
    }
    row
}

/// Where the line's button is in a row, or nothing where it holds none.
pub fn place(row: &[row::Button]) -> Option<usize> {
    row.iter()
        .position(|button| matches!(button, row::Button::From(_)))
}

impl Movie {
    /// The same page, opened by a line of the film said at this second,
    /// with focus on the button that plays from it.
    pub fn at_line(mut self, at: i64) -> Self {
        self.line = Some(at);
        self.focus = Focus::Buttons(place(&self.buttons()).unwrap_or(0));
        self
    }

    // Whether focus is on the line's button. A read of the progress can
    // put Resume and Start over in the place of Play, which moves it.
    pub(super) fn on_line(&self) -> bool {
        matches!(self.focus, Focus::Buttons(index) if place(&self.buttons()) == Some(index))
    }

    pub(super) fn hold_line(&mut self, held: bool) {
        if let (true, Some(index)) = (held, place(&self.buttons())) {
            self.focus = Focus::Buttons(index);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::screens::movie::row::Button;

    #[test]
    fn a_play_starts_a_little_before_the_line_and_never_before_the_work() {
        for (at, starts) in [(3_437, 3_432), (5, 0), (2, 0)] {
            assert_eq!(start(at), starts);
        }
    }

    #[test]
    fn the_button_stands_after_the_ones_that_play_the_work_and_ends_the_row() {
        let cases = [
            (vec![Button::Play], 1),
            (vec![Button::Play, Button::Trailer], 1),
            (vec![Button::Resume, Button::StartOver, Button::Trailer], 2),
            (vec![Button::Resume, Button::StartOver, Button::PickUp], 2),
        ];
        for (row, at) in cases {
            let joined = joined(row.clone(), Some(3_437));
            assert_eq!(place(&joined), Some(at));
            assert_eq!(joined.len(), at + 1);
            assert_eq!(super::joined(row.clone(), None), row);
        }
    }
}
