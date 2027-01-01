//! The pads of a keyboard as they lie, each with what a hit of it does now, and the keys that no
//! pad has beside them. They are the foot of a page, and a larger picture of them is under the
//! list of all keys, with what is printed on each pad.
use iced_widget::canvas::Stroke;
use iced_winit::core::{Color, Rectangle, Size};

use super::{
    Canvas, Layout, Sheet, caps,
    foot::{self, Written},
    hints::{LIST, Placed},
    lane::LEFT,
    pen::{self, Side::*},
};
use crate::{
    contract::{Hint, Pads, Square},
    look::{self, muted, text},
    studio::Status,
    words::{Sentence, Tone},
};

/// The top of the upper row of squares, from the bottom of the page. The rows of the inputs end
/// above it, and the frame of a session is below the lower one.
pub const TOP: f32 = 120.;

/// A square on a page that is 1920 wide, and the space between two of them.
const SQUARE: Size = Size::new(322., 39.);
const APART: Size = Size::new(8., 6.);

/// The space between the edge of a square and its words.
const INSET: f32 = 14.;

/// The foot has room for this many rows, and for this many pads in each of them.
const ROWS: usize = 2;
const COLUMNS: usize = 4;

/// The sizes of the words on a square, and of its key.
const WORDS: [f32; 4] = [30., 26., 22., 20.];
const KEY: f32 = 20.;

/// The sizes of what a key beside the squares does.
const BESIDE: [f32; 3] = [foot::SIZE, 22., 20.];

/// The distance between two columns of keys beside the squares.
const COLUMN: f32 = 259.;

/// Whether the foot has room for all pads.
pub fn at_the_foot(pads: &Pads) -> bool {
    pads.rows.len() <= ROWS && pads.rows.iter().all(|row| row.len() <= COLUMNS)
}

/// Whether a pad in the picture is this key.
pub fn has(pads: &Pads, key: &str) -> bool {
    pads.rows.iter().flatten().any(|square| square.key == key)
}

/// The places of the squares.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Board {
    top: f32,
    square: Size,
    apart: Size,
    columns: usize,
}

impl Board {
    fn foot(layout: &Layout, columns: usize) -> Self {
        let narrow = narrow(layout);
        Self {
            top: layout.height() - TOP,
            square: Size::new(SQUARE.width * narrow, SQUARE.height),
            apart: Size::new(APART.width * narrow, APART.height),
            columns,
        }
    }

    fn place(&self, row: usize, column: usize) -> Rectangle {
        Rectangle {
            x: LEFT + column as f32 * (self.square.width + self.apart.width),
            y: self.line(row),
            width: self.square.width,
            height: self.square.height,
        }
    }

    fn line(&self, row: usize) -> f32 {
        self.top + row as f32 * (self.square.height + self.apart.height)
    }

    /// The right edge of the last column.
    fn right(&self) -> f32 {
        let last = self.place(0, self.columns.max(1) - 1);
        last.x + last.width
    }
}

/// A page that is narrower than 1920 has the same places closer together.
fn narrow(layout: &Layout) -> f32 {
    ((layout.right() - LEFT) / 1800.).min(1.)
}

/// The column and the line of a key beside the squares. Two keys with one place never come
/// together, and another key has a place that is free.
fn place(keys: &str, last: usize) -> Option<(usize, usize)> {
    Some(match keys {
        LIST => (last, 1),
        "↑ ↓" | "← →" | "− =" | "c" | "enter" => (0, 0),
        // The wider column has room for the widest key.
        "s" | "k" | "delete" | "backspace" => (0, 1),
        "r" | "m" | "f" | "g" | "esc" => (1.min(last), 0),
        _ => return None,
    })
}

/// The keys that stay when there are more than places. The list of all keys has the others.
const FIRST: [&str; 6] = ["/", "enter", "esc", "j", "l", "backspace"];

/// Gives the keys beside the squares their places. Each line of squares has a line of them.
fn beside(others: &[Hint], board: &Board, layout: &Layout) -> Vec<(usize, Placed)> {
    let (left, right) = (board.right() + 40., layout.right());
    let wide = COLUMN * narrow(layout);
    let columns = (((right - left + 70.) / wide) as usize).max(1);
    let mut free: Vec<_> = (0..columns).flat_map(|x| [(x, 0), (x, 1)]).collect();
    let mut order: Vec<&Hint> = others.iter().collect();
    order.sort_by_key(|hint| {
        let first = FIRST.iter().position(|keys| *keys == hint.keys);
        first.unwrap_or(FIRST.len())
    });
    order.truncate(free.len());
    // A key that has a place of its own comes first.
    order.sort_by_key(|hint| place(&hint.keys, columns - 1).is_none());
    let mut placed = Vec::new();
    for hint in order {
        let own = place(&hint.keys, columns - 1);
        let Some(own) = own
            .filter(|own| free.contains(own))
            .or(free.first().copied())
        else {
            break;
        };
        free.retain(|one| *one != own);
        placed.push((own, hint));
    }
    let lay = |((column, line), hint): &((usize, usize), &Hint)| {
        let after = placed.iter().filter(|(own, _)| own.1 == *line);
        let next = after.map(|(own, _)| own.0).filter(|one| one > column).min();
        let end = next.map_or(right, |next| left + next as f32 * wide - 20.);
        let x = left + *column as f32 * wide;
        (*line, Placed::fit(hint, x, end - x, &BESIDE))
    };
    placed.iter().map(lay).collect()
}

/// What the foot of a page with pads has.
#[derive(Debug, Clone, PartialEq)]
pub struct Shown {
    board: Board,
    /// `None` for a row that a sentence has the place of.
    rows: Vec<Option<Vec<Square>>>,
    /// Each one with the number of its line.
    others: Vec<(usize, Placed)>,
    /// The squares have what is printed on the pads.
    labeled: bool,
}

/// Where the list of all keys ends above the picture of the pads: when its lines are as close as
/// they can be, and with its usual distances.
#[derive(Debug, Clone, Copy)]
pub struct Above {
    pub least: f32,
    pub usual: f32,
}

/// The squares under the list of all keys. They are larger when the list leaves room for that, and
/// lower for a keyboard with many pads.
fn map(pads: &Pads, layout: &Layout, above: Above) -> Board {
    const HIGHEST: f32 = 78.;
    const LOWEST: f32 = 22.;
    let rows = pads.rows.len().max(1) as f32;
    let mut board = Board::foot(layout, columns(pads));
    let bottom = layout.height() - TOP + 2. * SQUARE.height + APART.height;
    let high = |above: f32| (bottom - above + APART.height) / rows - APART.height;
    let usual = high(above.usual);
    board.square.height = if usual >= SQUARE.height {
        usual.min(HIGHEST)
    } else {
        high(above.least).clamp(LOWEST, SQUARE.height)
    };
    if board.columns > COLUMNS {
        // The pad for esc closes the list, so few keys are beside them.
        let all = layout.right() - LEFT - 190.;
        let count = board.columns as f32;
        board.square.width = (all - (count - 1.) * board.apart.width) / count;
    }
    board.top = bottom - rows * board.square.height - (rows - 1.) * APART.height;
    board
}

/// The top of the squares under the list of all keys.
pub fn top(pads: &Pads, layout: &Layout, above: Above) -> f32 {
    map(pads, layout, above).top
}

fn columns(pads: &Pads) -> usize {
    pads.rows.iter().map(Vec::len).max().unwrap_or_default()
}

/// The squares with the sentences. What is wrong has the place of the other keys. When it's too
/// long for that, it also has the lowest line of squares, but never one with a pad that ends a
/// recording. Everything else is only on the page while nobody plays, above the rows.
///
/// `above` is there while the list of all keys is.
pub fn share(
    sentences: &[Sentence],
    pads: &Pads,
    layout: &Layout,
    above: Option<Above>,
) -> (Shown, Vec<Written>) {
    let board = match above {
        Some(above) => map(pads, layout, above),
        None => Board::foot(layout, columns(pads)),
    };
    let mut shown = Shown {
        others: beside(&pads.others, &board, layout),
        rows: pads.rows.iter().cloned().map(Some).collect(),
        labeled: above.is_some(),
        board,
    };
    if !sentences.iter().any(|one| one.tone == Tone::Warning) {
        return (shown, Vec::new());
    }
    shown.others.retain(|(_, hint)| hint.keys == LIST);
    let edges = (board.right() + 40., layout.right());
    let short = foot::line(sentences, edges, base(layout, 0), 1);
    if foot::whole(&short, sentences) {
        return (shown, short);
    }
    let ends = |line: &usize| {
        let row = pads.rows.get(*line);
        row.is_some_and(|row| row.iter().any(|square| square.ends))
    };
    // Two lines of keys are beside the squares, also when there is only one row of pads.
    let lines = pads.rows.len().max(ROWS);
    let Some(line) = (0..lines).rev().find(|line| !ends(line)) else {
        return (shown, short);
    };
    if let Some(row) = shown.rows.get_mut(line) {
        *row = None;
    }
    let middle = board.line(line) + board.square.height / 2.;
    let list = shown.others.first().map(|(_, list)| list.x - 40.);
    let right = list.unwrap_or(layout.right());
    let base = look::centered(middle, foot::SIZE);
    let long = foot::line(sentences, (LEFT, right), base, 2);
    (shown, long)
}

/// The baseline of a line of keys beside the squares.
fn base(layout: &Layout, line: usize) -> f32 {
    let middle = Board::foot(layout, 0).line(line) + SQUARE.height / 2.;
    look::centered(middle, foot::SIZE)
}

/// The colors of a square, its words, and its key.
fn colors(square: &Square, ground: Color) -> (Color, Color, Color) {
    if square.ends {
        let key = look::mix(Color::WHITE, look::RED, 0.78);
        (look::RED, Color::WHITE, key)
    } else {
        (look::lit(ground), text(), muted())
    }
}

/// The size of the words on a square, and whether its key has room beside them. The words say more
/// than the key does, so they get its place before they get smaller.
fn fit(does: &str, sizes: [f32; 4], room: f32, key: f32) -> (f32, bool) {
    let fits = |size: f32| {
        let wide = pen::width(does, size);
        (wide <= room).then_some((size, wide + key <= room))
    };
    let found = sizes.into_iter().find_map(fits);
    found.unwrap_or((sizes[3], false))
}

impl Sheet<'_> {
    /// The squares, and the keys beside them.
    pub fn pads(&self, f: &mut Canvas, shown: &Shown) {
        for (y, row) in shown.rows.iter().enumerate() {
            for (x, square) in row.iter().flatten().enumerate() {
                self.square(f, shown.board.place(y, x), square, shown.labeled);
            }
        }
        for (line, hint) in &shown.others {
            self.hint(f, hint, base(&self.layout, *line));
        }
    }

    fn square(&self, f: &mut Canvas, place: Rectangle, square: &Square, labeled: bool) {
        let u = self.layout.unit;
        let middle = place.y + place.height / 2.;
        let edge = Rectangle {
            x: place.x * u,
            y: place.y * u,
            width: place.width * u,
            height: place.height * u,
        };
        let inset = INSET.min(0.05 * place.width);
        let mut left = place.x + inset;
        let mut right = place.x + place.width - inset;
        let does_something = !square.does.is_empty();
        let (ground, ink, soft) = colors(square, self.ground);
        if does_something {
            f.fill(&look::rounded(edge, 5. * u), ground);
        } else {
            // A page has up to six of them, and none of them matters now.
            let line = look::mix(muted(), self.ground, 0.16);
            let inner = edge.shrink(0.75 * u);
            let width = (1.5 * u).max(1.);
            let stroke = Stroke::default().with_color(line).with_width(width);
            f.stroke(&look::rounded(inner, 5. * u), stroke);
        }
        let most = 0.77 * place.height;
        if labeled && !square.label.is_empty() {
            let size = WORDS[0].min(most);
            let ink = if does_something { soft } else { look::DIM };
            let base = look::centered(middle, size);
            self.text(f, (left, base), &*square.label, size, ink, Left);
            left += pen::width(&square.label, size).max(0.6 * size) + inset;
        }
        if !does_something {
            return;
        }
        let key = KEY.min(most);
        let wide = caps::bare(&square.key, key);
        let sizes = WORDS.map(|size| size.min(most));
        let (size, has_key) = fit(&square.does, sizes, right - left, wide + inset);
        if has_key && !square.key.is_empty() {
            let base = look::centered(middle, key);
            self.bare_key(f, (right - wide, base), &square.key, key, soft);
            right -= wide + inset;
        }
        let words = pen::cut(&square.does, size, right - left);
        self.text(
            f,
            (left, look::centered(middle, size)),
            words,
            size,
            ink,
            Left,
        );
    }
}

/// On the live view, a pad for the space bar does what the corner says. A session that stops and
/// one that nobody sees have nothing there, and `control` can't know that.
pub fn agree(pads: &mut Pads, action: Option<&str>, status: Status) {
    let squares = pads.rows.iter_mut().flatten();
    for square in squares.filter(|square| square.key == "space") {
        square.does = action.unwrap_or_default().into();
        let goes_on = !matches!(status, Status::Ready);
        square.ends = action.is_some() && goes_on;
    }
}

#[cfg(test)]
mod tests;
