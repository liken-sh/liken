//! Where every row is. The place of a row depends only on what a studio has,
//! and never on who plays.

/// What a row shows.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Kind {
    /// The sound of an input or an instrument, by its place in the list.
    Sound(usize),
    /// The notes of one part of an input that is an instrument.
    Notes(usize, usize),
}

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
const FOOT: f32 = 112.;

const TUNER: (f32, f32) = (122., 330.);
const LOW_TUNER: (f32, f32) = (112., 160.);

/// A row that is any lower needs small text.
const TALL: f32 = 36.;

/// The least height at which the smallest text of the page fits. Lower rows
/// go into two columns.
const LEAST: f32 = 26.;

/// With few inputs, higher rows make the levels easier to compare.
const HIGHEST: f32 = 80.;

/// The rows of the list, with their height in rows and the gap above them.
/// An input that is an instrument has the number of its parts.
fn list(inputs: &[Option<usize>]) -> Vec<(Kind, f32, f32)> {
    let mut list = Vec::new();
    for (i, parts) in inputs.iter().enumerate() {
        let parts = parts.unwrap_or(0);
        // The notes of a single sound have room for both hands.
        let height = if parts == 1 { 2. } else { 1. };
        for part in 0..parts {
            let gap = if part == 0 { 14. } else { 0. };
            list.push((Kind::Notes(i, part), height, gap));
        }
        list.push((Kind::Sound(i), 1., 0.));
    }
    list
}

/// Lays out these inputs on a page of this height.
pub fn lay(inputs: &[Option<usize>], height: f32) -> Grid {
    let list = list(inputs);
    let bottom = height - FOOT;
    // The height of a row when these rows go into one column.
    let fit = |rows: &[(Kind, f32, f32)], top: f32| {
        let gaps: f32 = rows.iter().map(|(.., gap)| gap).sum();
        let count: f32 = rows.iter().map(|(_, height, _)| height).sum();
        (bottom - top - gaps) / count.max(1.)
    };
    let usual = TUNER.0 + TUNER.1;
    let low = LOW_TUNER.0 + LOW_TUNER.1 + 8.;
    let (tuner, top, split) = if fit(&list, usual) >= TALL {
        (TUNER, usual, list.len())
    } else if fit(&list, low) >= LEAST {
        (LOW_TUNER, low, list.len())
    } else {
        let both = |at: usize| fit(&list[..at], low).min(fit(&list[at..], low));
        let best = (0..=list.len()).max_by(|a, b| both(*a).total_cmp(&both(*b)));
        (LOW_TUNER, low, best.unwrap_or_default())
    };
    let (left, right) = list.split_at(split);
    let unit = fit(left, top).min(fit(right, top)).min(HIGHEST);
    let (text, small) = if unit >= TALL { (36., 20.) } else { (26., 16.) };
    let mut grid = Grid {
        columns: if right.is_empty() { 1 } else { 2 },
        dense: tuner == LOW_TUNER,
        tuner,
        text,
        small,
        bottom: top,
        rows: Vec::new(),
    };
    for (column, rows) in [left, right].into_iter().enumerate() {
        let mut y = top;
        for (kind, height, gap) in rows {
            y += gap;
            grid.rows.push(Row {
                kind: *kind,
                column,
                top: y,
                height: height * unit,
            });
            y += height * unit;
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
        let grid = lay(&studio(7, Some(1)), 1080.);
        assert_eq!((grid.dense, grid.columns, grid.text), (false, 1, 36.));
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
        for (inputs, parts, columns) in cases {
            for height in [1080., 2240.] {
                let grid = lay(&studio(inputs, parts), height);
                let name = format!("{inputs} inputs and {parts:?} parts on {height}");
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

    #[test]
    fn rows_of_a_column_do_not_overlap() {
        let grid = lay(&studio(30, Some(16)), 1080.);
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
            let grid = lay(&studio(inputs, parts), 1080.);
            assert_eq!(grid.dense, dense, "{inputs} inputs and {parts:?} parts");
        }
    }

    #[test]
    fn a_studio_without_inputs_has_the_tuner_alone() {
        let grid = lay(&[], 1080.);
        assert!(grid.rows.is_empty());
        assert_eq!(grid.tuner, TUNER);
    }
}
