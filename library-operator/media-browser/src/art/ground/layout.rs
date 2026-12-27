// Where the art lies on a page of each shape, in physical pixels. The
// browser lays out in a frame 1080 logical rows high, so the height of the
// page alone gives the scale of every length.

use std::ops::Range;

use super::Shape;

// The rows of the frame, and of the home page's card, in logical pixels.
pub(super) const FRAME: f32 = 1080.0;
const CARD: f32 = 432.0;

// The logical columns at the left that the art never enters, so the text
// column stands on the page color.
const CLEAR: f32 = 576.0;
const CARD_CLEAR: f32 = 848.0;

// The rows the art takes, and its widest shape. A wider frame keeps the art
// at this shape, because a longer one would cut the picture to a strip.
const ROWS: f32 = 756.0;
const WIDEST: f32 = 21.0 / 8.0;

// The rows a series page keeps for its art, down to the first row of stills.
const SERIES_FOOT: f32 = 566.0;

#[derive(Debug, PartialEq)]
pub(super) struct Layout {
    /// The columns the art covers. They end at the right edge of the page.
    pub(super) columns: Range<usize>,
    /// The rows of the page that show art, from the top.
    pub(super) rows: usize,
    /// The size the whole art is scaled to, and the row of it that lies on
    /// the page's first row.
    pub(super) scaled: (f32, f32),
    pub(super) lifted: f32,
    /// The distances from the art's left edge at which it starts to show
    /// and shows in full.
    pub(super) left: (f32, f32),
    /// The rows at which the art is gone and at which it still shows in
    /// full. A card has no foot, because the art reaches its bottom edge.
    pub(super) foot: Option<(f32, f32)>,
}

pub(super) fn layout(width: u32, height: u32, shape: Shape) -> Layout {
    let (width, height) = (width as f32, height as f32);
    match shape {
        Shape::Card => card(width, height),
        Shape::Film | Shape::Series => page(width, height, shape),
    }
}

fn page(width: f32, height: f32, shape: Shape) -> Layout {
    let unit = height / FRAME;
    // A frame narrower than the browser is made for still shows some art.
    let clear = (CLEAR * unit).min(width / 2.0);
    let art = (width - clear).min(ROWS * unit * WIDEST).round();
    let rows = (ROWS * unit).min(art * 9.0 / 16.0).round();
    let gone = rows - 6.0 * unit;
    let foot = match shape {
        Shape::Series => {
            let gone = gone.min(SERIES_FOOT * unit);
            (gone, gone - 276.0 * unit)
        }
        Shape::Film | Shape::Card => (gone, gone - 300.0 * unit),
    };
    Layout {
        columns: (width - art) as usize..width as usize,
        rows: rows as usize,
        scaled: (art, rows),
        lifted: 0.0,
        left: (20.0 * unit, 384.0 * unit),
        foot: Some(foot),
    }
}

// The card keeps the art 880 wide on a card 432 high. The art is a little
// taller than the card, and most of what is cut comes off its bottom,
// because faces are nearer the top of a picture.
fn card(width: f32, height: f32) -> Layout {
    let unit = height / CARD;
    let clear = (CARD_CLEAR * unit).min(width / 2.0);
    let art = (width - clear).min(880.0 * unit).round();
    let rows = (art * 9.0 / 16.0).max(height).round();
    Layout {
        columns: (width - art) as usize..width as usize,
        rows: height as usize,
        scaled: (art, rows),
        lifted: ((rows - height) * 0.15).round(),
        left: (12.0 * unit, art * 0.45),
        foot: None,
    }
}

/// How much of the art shows between two points: 0 at the first, 1 at the
/// second, and level at both ends, so the fade has no line where it starts
/// or stops.
pub(super) fn ramp(at: f32, (gone, full): (f32, f32)) -> f32 {
    let share = ((at - gone) / (full - gone)).clamp(0.0, 1.0);
    share * share * share * (share * (6.0 * share - 15.0) + 10.0)
}
