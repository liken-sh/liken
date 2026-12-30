//! Where every row is. The place of a row depends only on what a studio has,
//! and never on who plays.

/// What a row shows.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Kind {
    /// The sound of an input or an instrument, by its place in the list.
    Sound(usize),
    /// The notes of one part of an input that is an instrument.
    Notes(usize, usize),
    /// A `Sequencer`, by its place among them.
    Sequencer(usize),
}

/// The place of the line with the parts of a song. It is no row, because it
/// keeps its height when the rows get lower.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Strip {
    pub column: usize,
    pub top: f32,
    pub height: f32,
    /// The size of its text.
    pub text: f32,
}

/// Its height and text on the usual page, and on a page with low rows.
const STRIP: (f32, f32) = (46., 28.);
const LOW_STRIP: (f32, f32) = (30., 20.);

#[derive(Debug, Clone, PartialEq)]
pub struct Row {
    pub kind: Kind,
    pub column: usize,
    pub top: f32,
    pub height: f32,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Grid {
    pub rows: Vec<Row>,
    /// Only a studio with a song that is split has it.
    pub strip: Option<Strip>,
    /// How many columns the rows are in.
    pub columns: usize,
    /// The tuner is low, to give the rows its height.
    pub dense: bool,
    /// The top and the height of the tuner.
    pub tuner: (f32, f32),
    /// The size of the text in the rows, and of the small print after a name.
    pub text: f32,
    pub small: f32,
    pub bottom: f32,
}

/// The place under the rows for the numbers of the time axis and a sentence.
pub const FOOT: f32 = 112.;

/// The same with the keys of the page in it.
pub const KEYS: f32 = 132.;

pub const TUNER: (f32, f32) = (122., 330.);
const LOW_TUNER: (f32, f32) = (112., 160.);

/// A row that is any lower needs small text.
const TALL: f32 = 36.;

/// The least height at which the smallest text of the page fits. Lower rows
/// go into two columns.
const LEAST: f32 = 26.;

/// With few inputs, higher rows make the levels easier to compare.
const HIGHEST: f32 = 80.;

/// One row of the list, and the space around it that doesn't change with the
/// height of the rows.
struct Item {
    kind: Kind,
    /// Its height in rows.
    rows: f32,
    above: f32,
    below: f32,
}

/// The rows of these inputs. An input that is an instrument has the number of
/// its parts. The input at `song` has a strip of this height under its row.
fn list(inputs: &[Option<usize>], backing: Option<usize>, strip: f32) -> Vec<Item> {
    let mut list = Vec::new();
    for (i, parts) in inputs.iter().enumerate() {
        let parts = parts.unwrap_or(0);
        // The notes of a single sound have room for both hands.
        let rows = if parts == 1 { 2. } else { 1. };
        for part in 0..parts {
            list.push(Item {
                kind: Kind::Notes(i, part),
                rows,
                above: if part == 0 { 14. } else { 0. },
                below: 0.,
            });
        }
        list.push(Item {
            kind: Kind::Sound(i),
            rows: 1.,
            above: 0.,
            below: if backing == Some(i) { strip } else { 0. },
        });
    }
    list
}

/// Lays out these inputs above `bottom`. `backing` is the place in the list of the
/// input whose parts have a line under it.
///
/// The `Sequencer`s are below everything that makes a sound.
pub fn lay(
    inputs: &[Option<usize>],
    backing: Option<usize>,
    sequencers: usize,
    bottom: f32,
) -> Grid {
    let list = |strip: f32| {
        let mut list = list(inputs, backing, strip);
        list.extend((0..sequencers).map(|i| Item {
            kind: Kind::Sequencer(i),
            rows: 1.,
            above: if i == 0 { 14. } else { 0. },
            below: 0.,
        }));
        list
    };
    // The height of a row when these rows go into one column.
    let fit = |items: &[Item], top: f32| {
        let gaps: f32 = items.iter().map(|item| item.above + item.below).sum();
        let count: f32 = items.iter().map(|item| item.rows).sum();
        (bottom - top - gaps) / count.max(1.)
    };
    let mut strip = STRIP;
    let mut items = list(strip.0);
    let usual = TUNER.0 + TUNER.1;
    let low = LOW_TUNER.0 + LOW_TUNER.1 + 8.;
    let roomy = fit(&items, usual) >= TALL;
    if !roomy {
        strip = LOW_STRIP;
        items = list(strip.0);
    }
    let (tuner, top, split) = if roomy {
        (TUNER, usual, items.len())
    } else if fit(&items, low) >= LEAST {
        (LOW_TUNER, low, items.len())
    } else {
        let both = |at: usize| fit(&items[..at], low).min(fit(&items[at..], low));
        let best = (0..=items.len()).max_by(|a, b| both(*a).total_cmp(&both(*b)));
        (LOW_TUNER, low, best.unwrap_or_default())
    };
    let (left, right) = items.split_at(split);
    let unit = fit(left, top).min(fit(right, top)).min(HIGHEST);
    let (text, small) = if unit >= TALL { (33., 20.) } else { (26., 16.) };
    let mut grid = Grid {
        columns: if right.is_empty() { 1 } else { 2 },
        dense: tuner == LOW_TUNER,
        tuner,
        text,
        small,
        bottom: top,
        rows: Vec::new(),
        strip: None,
    };
    for (column, items) in [left, right].into_iter().enumerate() {
        let mut y = top;
        for item in items {
            y += item.above;
            grid.rows.push(Row {
                kind: item.kind,
                column,
                top: y,
                height: item.rows * unit,
            });
            y += item.rows * unit;
            if item.below > 0. {
                grid.strip = Some(Strip {
                    column,
                    top: y,
                    height: item.below,
                    text: strip.1,
                });
            }
            y += item.below;
        }
        grid.bottom = grid.bottom.max(y);
    }
    grid
}

#[cfg(test)]
mod tests {
    use super::*;

    fn studio(inputs: usize, parts: Option<usize>) -> Vec<Option<usize>> {
        let mut studio = vec![None; inputs];
        studio.extend(parts.map(Some));
        studio
    }

    #[test]
    fn seven_inputs_and_a_synthesizer_fill_the_usual_page() {
        let grid = lay(&studio(7, Some(1)), None, 0, 1080. - FOOT);
        assert_eq!((grid.dense, grid.columns, grid.text), (false, 1, 33.));
        assert_eq!(grid.rows[0].top, 452.);
        assert_eq!(grid.rows[7].height, 2. * grid.rows[0].height);
        assert!((grid.bottom - 968.).abs() < 5., "{}", grid.bottom);
    }

    #[test]
    fn every_studio_fits_with_legible_rows() {
        let cases = [
            (1, None, 1),
            (4, None, 1),
            (18, None, 1),
            (7, Some(5), 1),
            (14, Some(8), 1),
            (32, None, 2),
            (30, Some(16), 2),
            (31, Some(16), 2),
        ];
        let backings = |inputs: usize| [None, Some(0), Some(inputs - 1)];
        let cases = cases
            .iter()
            .flat_map(|case| backings(case.0).map(|backing| (case, backing)));
        for (&(inputs, parts, columns), backing) in cases {
            for height in [1080., 2240.] {
                let grid = lay(&studio(inputs, parts), backing, 0, height - FOOT);
                let name = format!("{inputs} inputs and {parts:?} parts on {height}, {backing:?}");
                if height == 1080. {
                    assert_eq!(grid.columns, columns, "{name}");
                }
                assert_eq!(grid.rows.len(), inputs + parts.map_or(0, |n| n + 1));
                assert!(
                    grid.bottom <= height - FOOT + 0.1,
                    "{name}: {}",
                    grid.bottom
                );
                assert!(grid.rows.iter().all(|row| row.height >= LEAST), "{name}");
            }
        }
    }

    /// The strip is under the row of the song, and nothing else is there.
    #[test]
    fn the_parts_of_a_song_have_a_strip_under_its_row() {
        for (inputs, parts, backing, height) in [
            (7, Some(2), 6, 46.),
            (4, None, 0, 46.),
            (18, Some(5), 17, 30.),
            (18, Some(16), 17, 30.),
            (30, Some(16), 3, 30.),
        ] {
            let name = format!("{inputs} inputs and {parts:?} parts");
            let grid = lay(&studio(inputs, parts), Some(backing), 0, 1080. - FOOT);
            let strip = grid.strip.unwrap();
            assert_eq!(strip.height, height, "{name}");
            let row = &grid.rows[backing];
            assert_eq!(row.kind, Kind::Sound(backing));
            assert_eq!(
                (row.column, row.top + row.height),
                (strip.column, strip.top)
            );
            let next = grid.rows.get(backing + 1);
            let next = next.filter(|next| next.column == strip.column);
            let end = strip.top + strip.height;
            assert!(next.is_none_or(|next| next.top >= end), "{name}");
            assert!(end <= grid.bottom, "{name}");
            let without = lay(&studio(inputs, parts), None, 0, 1080. - FOOT);
            assert_eq!(without.strip, None);
            assert!(row.height <= without.rows[backing].height, "{name}");
        }
    }

    #[test]
    fn rows_of_a_column_do_not_overlap() {
        let grid = lay(&studio(30, Some(16)), None, 0, 1080. - FOOT);
        for [above, below] in grid.rows.array_windows() {
            assert!(
                above.column < below.column || above.top + above.height <= below.top + 0.01,
                "{above:?} {below:?}"
            );
        }
    }

    #[test]
    fn only_a_crowded_page_has_a_low_tuner() {
        for (inputs, parts, dense) in [
            (7, Some(1), false),
            (7, Some(5), false),
            (14, None, false),
            (15, None, true),
            (14, Some(8), true),
        ] {
            let grid = lay(&studio(inputs, parts), None, 0, 1080. - FOOT);
            assert_eq!(grid.dense, dense, "{inputs} inputs and {parts:?} parts");
        }
    }

    /// They take their room from the others, and a page with none is as before.
    #[test]
    fn the_sequencers_are_below_everything_that_sounds() {
        for (inputs, sequencers) in [(4, 2), (14, 3), (30, 4), (0, 2)] {
            let grid = lay(&studio(inputs, Some(2)), None, sequencers, 1080. - KEYS);
            let last = &grid.rows[grid.rows.len() - sequencers..];
            for (i, row) in last.iter().enumerate() {
                assert_eq!(row.kind, Kind::Sequencer(i));
                assert!(row.height >= LEAST);
            }
            assert!(grid.bottom <= 1080. - KEYS + 0.1, "{}", grid.bottom);
        }
    }

    #[test]
    fn a_studio_without_inputs_has_the_tuner_alone() {
        let grid = lay(&[], None, 0, 1080. - FOOT);
        assert!(grid.rows.is_empty());
        assert_eq!(grid.tuner, TUNER);
    }
}
