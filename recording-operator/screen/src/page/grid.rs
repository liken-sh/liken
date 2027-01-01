//! Where every row is. The place of a row depends only on what a studio has,
//! and never on who plays.

/// What a row shows.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Kind {
    /// The sound of an input or an instrument, by its place in the list.
    Sound(usize),
    /// Some inputs together, by the place of their row in the page of `control`. Each of
    /// them has a row of its own below it.
    Group(usize),
    /// The notes of one part of an input that is an instrument.
    Notes(usize, usize),
    /// A `Sequencer`, by its place among them.
    Sequencer(usize),
}

/// One row of the list, before it has its place.
#[derive(Debug, Clone, PartialEq)]
pub struct Item {
    pub kind: Kind,
    /// It belongs to the last row above it that is no child.
    pub child: bool,
    /// It has twice the height, for the notes of both hands.
    pub tall: bool,
    /// The parts of a song are on a line below it.
    pub strip: bool,
}

impl Item {
    pub fn of(kind: Kind) -> Self {
        Self {
            kind,
            child: false,
            tall: false,
            strip: false,
        }
    }

    pub fn below(kind: Kind) -> Self {
        Self {
            child: true,
            ..Self::of(kind)
        }
    }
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
const LOW_STRIP: (f32, f32) = (34., 26.);

#[derive(Debug, Clone, PartialEq)]
pub struct Row {
    pub kind: Kind,
    pub column: usize,
    pub top: f32,
    pub height: f32,
    /// It belongs to the last row above it that is no child.
    pub child: bool,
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
    /// The size of the text in the rows, in the rows that are children, and of the small
    /// print after a name.
    pub text: f32,
    pub child_text: f32,
    pub small: f32,
    pub bottom: f32,
}

impl Grid {
    /// Where the rows begin.
    pub fn top(&self) -> f32 {
        self.tuner.0 + self.tuner.1 + if self.dense { BELOW } else { 0. }
    }

    /// The size of the name in this row.
    pub fn size(&self, row: &Row) -> f32 {
        if row.child {
            self.child_text
        } else {
            self.text
        }
    }
}

/// The place under the rows for the numbers of the time axis and a sentence.
pub const FOOT: f32 = 112.;

/// The same with the keys of the page in it.
pub const KEYS: f32 = 132.;

pub const TUNER: (f32, f32) = (122., 330.);
const LOW_TUNER: (f32, f32) = (112., 160.);

/// The line of the clock and the chords needs this below a low tuner. The rows begin there
/// also without chords, so nothing moves when they come.
const BELOW: f32 = 41.;

/// A row that is any lower needs small text.
const TALL: f32 = 36.;

/// The least height at which the smallest text of the page fits. Lower rows
/// go into two columns.
const LEAST: f32 = 25.;

/// With few inputs, higher rows make the levels easier to compare.
const HIGHEST: f32 = 80.;

/// The space above a row that has children.
const FAMILY: f32 = 12.;

/// The height of a child, in rows. It is lower only while it stays higher than [`TALL`].
const CHILD: f32 = 0.86;

/// The sizes of the text for rows of this height, from the highest ones: the name, the
/// name of a child, and the small print.
const SIZES: [(f32, [f32; 3]); 3] = [
    (44., [36., 32., 22.]),
    (TALL, [33., 29., 20.]),
    (0., [26., 26., 16.]),
];

fn begins_a_family(items: &[Item], i: usize) -> bool {
    !items[i].child && items.get(i + 1).is_some_and(|next| next.child)
}

/// The rows of one column between a top and a bottom.
struct Column<'a> {
    items: &'a [Item],
    room: f32,
    strip: f32,
}

impl Column<'_> {
    /// The space above and below a row that doesn't change with the height of the rows.
    fn around(&self, i: usize) -> (f32, f32) {
        let above = i > 0 && begins_a_family(self.items, i);
        let strip = self.items[i].strip;
        (
            if above { FAMILY } else { 0. },
            if strip { self.strip } else { 0. },
        )
    }

    /// The height of a row when the children have this part of it.
    fn unit(&self, child: f32) -> f32 {
        let around = (0..self.items.len()).map(|i| self.around(i));
        let gaps: f32 = around.map(|(above, below)| above + below).sum();
        let count: f32 = self.items.iter().map(|item| share(item, child)).sum();
        (self.room - gaps) / count.max(1.)
    }

    /// The height of a row, and the part of it that a child has.
    fn heights(&self) -> (f32, f32) {
        let unit = self.unit(CHILD).min(HIGHEST);
        if unit * CHILD >= TALL {
            (unit, CHILD)
        } else {
            (self.unit(1.).min(HIGHEST), 1.)
        }
    }
}

/// The height of a row in rows.
fn share(item: &Item, child: f32) -> f32 {
    (if item.child { child } else { 1. }) * if item.tall { 2. } else { 1. }
}

/// Lays out these rows above `bottom`.
pub fn lay(items: &[Item], bottom: f32) -> Grid {
    let column = |items, top: f32, strip: (f32, f32)| Column {
        items,
        room: bottom - top,
        strip: strip.0,
    };
    let usual = TUNER.0 + TUNER.1;
    let low = LOW_TUNER.0 + LOW_TUNER.1 + BELOW;
    let roomy = column(items, usual, STRIP).heights();
    let (tuner, top, strip, (unit, child), split) = if roomy.0 >= TALL {
        (TUNER, usual, STRIP, roomy, items.len())
    } else {
        let one = column(items, low, LOW_STRIP).heights();
        if one.0 >= LEAST {
            (LOW_TUNER, low, LOW_STRIP, one, items.len())
        } else {
            let both = |at: usize| {
                let (left, right) = items.split_at(at);
                let unit = |items| column(items, low, LOW_STRIP).unit(1.);
                unit(left).min(unit(right)).min(HIGHEST)
            };
            let best = |ends: &mut dyn Iterator<Item = usize>| {
                let best = ends.max_by(|a, b| both(*a).total_cmp(&both(*b)));
                best.unwrap_or_default()
            };
            // A family stays together when the rows are high enough then.
            let whole = |at: &usize| items.get(*at).is_none_or(|item| !item.child);
            let mut split = best(&mut (0..=items.len()).filter(whole));
            if both(split) < LEAST {
                split = best(&mut (0..=items.len()));
            }
            (LOW_TUNER, low, LOW_STRIP, (both(split), 1.), split)
        }
    };
    let (left, right) = items.split_at(split);
    let sizes = SIZES.iter().find(|(least, _)| unit >= *least);
    let [text, child_text, small] = sizes.unwrap_or(&SIZES[2]).1;
    let mut grid = Grid {
        columns: if right.is_empty() { 1 } else { 2 },
        dense: tuner == LOW_TUNER,
        tuner,
        text,
        child_text,
        small,
        bottom: top,
        rows: Vec::new(),
        strip: None,
    };
    for (i, items) in [left, right].into_iter().enumerate() {
        let place = column(items, top, strip);
        let mut y = top;
        for (at, item) in items.iter().enumerate() {
            let (above, below) = place.around(at);
            y += above;
            let height = share(item, child) * unit;
            grid.rows.push(Row {
                kind: item.kind,
                column: i,
                top: y,
                height,
                child: item.child,
            });
            y += height;
            if below > 0. {
                grid.strip = Some(Strip {
                    column: i,
                    top: y,
                    height: below,
                    text: strip.1,
                });
            }
            y += below;
        }
        grid.bottom = grid.bottom.max(y);
    }
    grid
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The rows of this many inputs, and of an instrument with its parts. The input at
    /// `backing` is a song.
    fn studio(inputs: usize, parts: Option<usize>, backing: Option<usize>) -> Vec<Item> {
        let sounds = inputs + usize::from(parts.is_some());
        let mut studio: Vec<_> = (0..sounds)
            .map(|i| Item {
                strip: backing == Some(i),
                ..Item::of(Kind::Sound(i))
            })
            .collect();
        studio.extend((0..parts.unwrap_or(0)).map(|part| Item {
            tall: parts == Some(1),
            ..Item::below(Kind::Notes(inputs, part))
        }));
        studio
    }

    #[test]
    fn seven_inputs_and_a_synthesizer_fill_the_usual_page() {
        let grid = lay(&studio(7, Some(1), None), 1080. - FOOT);
        assert_eq!((grid.dense, grid.columns, grid.text), (false, 1, 36.));
        assert_eq!(grid.rows[0].top, 452.);
        assert_eq!(grid.rows[8].height, 2. * CHILD * grid.rows[0].height);
        assert!((grid.bottom - 968.).abs() < 5., "{}", grid.bottom);
    }

    #[test]
    fn a_studio_with_many_rows_below_others_has_names_that_stay_legible() {
        for below in [7, 8, 11, 14] {
            let mut items: Vec<_> = (0..4).map(|i| Item::of(Kind::Sound(i))).collect();
            items.extend((0..3).map(|i| Item::below(Kind::Sound(5 + i))));
            items.push(Item {
                strip: true,
                ..Item::of(Kind::Sound(8))
            });
            items.push(Item::of(Kind::Sound(9)));
            items.extend((3..below).map(|i| Item::below(Kind::Sound(10 + i))));
            let grid = lay(&items, 1080. - FOOT);
            assert_eq!(grid.columns, 1, "{below} rows below others");
            assert!(grid.child_text >= 26. && grid.text >= grid.child_text);
            assert!(grid.rows.iter().all(|row| row.height >= LEAST), "{below}");
        }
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
                let grid = lay(&studio(inputs, parts, backing), height - FOOT);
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

    /// Six inputs with three microphones below one and five parts below another leave the
    /// line of the chords its height, and the names their size.
    #[test]
    fn a_full_studio_has_room_for_large_chords() {
        let sound = |i| Item::of(Kind::Sound(i));
        let mut items: Vec<_> = (0..4).map(sound).collect();
        items.extend((4..7).map(|i| Item::below(Kind::Sound(i))));
        items.push(Item {
            strip: true,
            ..sound(7)
        });
        items.push(sound(8));
        items.extend((9..14).map(|i| Item::below(Kind::Sound(i))));
        let grid = lay(&items, 1080. - KEYS);
        assert_eq!((grid.rows.len(), grid.columns, grid.dense), (14, 1, true));
        assert_eq!((grid.text, grid.child_text), (36., 32.));
        assert_eq!(grid.rows[0].top, 313.);
    }

    /// The strip is under the row of the song, and nothing else is there.
    #[test]
    fn the_parts_of_a_song_have_a_strip_under_its_row() {
        for (inputs, parts, backing, height) in [
            (6, Some(1), 5, 46.),
            (4, None, 0, 46.),
            (14, Some(5), 13, 34.),
            (18, Some(16), 17, 34.),
            (30, Some(16), 3, 34.),
        ] {
            let name = format!("{inputs} inputs and {parts:?} parts");
            let grid = lay(&studio(inputs, parts, Some(backing)), 1080. - FOOT);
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
            let without = lay(&studio(inputs, parts, None), 1080. - FOOT);
            assert_eq!(without.strip, None);
            assert!(row.height <= without.rows[backing].height, "{name}");
        }
    }

    #[test]
    fn rows_of_a_column_do_not_overlap() {
        let grid = lay(&studio(30, Some(16), None), 1080. - FOOT);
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
            let grid = lay(&studio(inputs, parts, None), 1080. - FOOT);
            assert_eq!(grid.dense, dense, "{inputs} inputs and {parts:?} parts");
        }
    }

    /// A name in the second column says nothing without the one that it belongs to.
    #[test]
    fn a_second_column_begins_with_a_new_family() {
        for (inputs, parts) in [(20, 8), (30, 6), (12, 16)] {
            let mut items = studio(0, Some(parts), None);
            items.extend(studio(inputs, None, None));
            let grid = lay(&items, 1080. - KEYS);
            assert_eq!(grid.columns, 2);
            let first = grid.rows.iter().find(|row| row.column == 1).unwrap();
            assert!(!first.child, "{inputs} inputs and {parts} parts");
            assert!(grid.bottom <= 1080. - KEYS + 0.1);
        }
    }

    #[test]
    fn a_child_is_lower_only_where_it_stays_legible() {
        for (inputs, parts, share) in [(4, 5, CHILD), (7, 5, 1.), (12, 5, 1.), (30, 16, 1.)] {
            let grid = lay(&studio(inputs, Some(parts), None), 1080. - KEYS);
            let (first, last) = (&grid.rows[0], &grid.rows[grid.rows.len() - 1]);
            assert!(last.child && !first.child);
            let got = last.height / first.height;
            assert!((got - share).abs() < 0.01, "{got} of {inputs} inputs");
        }
    }

    #[test]
    fn a_studio_without_inputs_has_the_tuner_alone() {
        let grid = lay(&[], 1080. - FOOT);
        assert!(grid.rows.is_empty());
        assert_eq!(grid.tuner, TUNER);
    }
}
