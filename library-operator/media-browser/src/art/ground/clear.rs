// Keeps the end of the text column readable. The art starts to show 20
// pixels into its own box, under the last words of a long line, and a hard
// bright or dark shape there can take the contrast away. For such art the
// fade starts later and ends in the same place, so the rest of the picture
// does not change. About two pictures in three move, most of them by little.

use std::ops::Range;

use image::RgbImage;

use super::Shape;
use super::field::Field;
use super::layout::{FRAME, Layout, ramp};
use super::readable::contrast;
use super::scale::{Part, Rows};
use super::tone::{self, Roots};
use crate::look::Ink;

// Where the text column ends, in logical pixels, and the rows text can
// stand on beside the art. The rails under them start below the art.
const END: f32 = 796.0;
const FILM: Range<usize> = 67..563;
const SERIES: Range<usize> = 65..520;

// The contrast the second ink needs, and the share of a column of pixels
// that may miss it. A pixel or two cannot hide a letter.
const CONTRAST: f32 = 4.5;
const MISSED: f32 = 0.01;

// How far the start moves at a time, and at most, in logical pixels.
const STEP: usize = 4;
const MOST: usize = 144;

/// How far right the fade of this art starts, in the page's pixels.
///
/// The check runs at the frame's logical size, so a title has one answer on
/// every panel, and it reads only the columns between the art's edge and the
/// end of the text.
pub(super) fn moved(
    art: &RgbImage,
    part: Part,
    layout: &Layout,
    field: &Field,
    page: (f32, Shape),
) -> f32 {
    let (height, shape) = page;
    let text = match shape {
        Shape::Film => FILM,
        Shape::Series => SERIES,
        // The art of a card starts past the end of its text.
        Shape::Card => return 0.0,
    };
    let unit = height / FRAME;
    let from = layout.columns.start as f32 / unit + layout.left.0 / unit;
    let columns = (END - from).max(0.0) as usize;
    let rows = (layout.rows as f32 / unit).round() as usize;
    if columns == 0 || rows == 0 {
        return 0.0;
    }
    let source = part.width * unit / layout.columns.len() as f32;
    let strip = Part {
        x: part.x + layout.left.0 / unit * source,
        width: columns as f32 * source,
        ..part
    };
    let mut scaled = Rows::new(art, strip, columns, rows);
    let lines: Vec<Line> = text
        .take_while(|row| *row < rows)
        .map(|row| Line {
            art: scaled
                .row(row)
                .as_chunks::<3>()
                .0
                .iter()
                .map(|light| tone::roots(*light))
                .collect(),
            page: tone::from_lab(field.at((row as f32 + 0.5) / FRAME)),
            down: layout.foot.map_or(1.0, |(gone, full)| {
                ramp(row as f32, (gone / unit, full / unit))
            }),
        })
        .collect();
    // The art keeps clear of the lighter ink that a card's words have. The
    // words of a page are darker, which leaves them a margin for the contrast
    // that the renderer takes from a thin stroke.
    let ink = Ink::card(&field.color()).muted.color;
    let ink = tone::luminance([ink.r, ink.g, ink.b].map(tone::decoded));
    let long = (layout.left.1 - layout.left.0) / unit;
    let reads = |start: usize| {
        // The art is strongest at the end of the text, so the columns are
        // read from there and most starts that fail do so at once.
        (0..columns).rev().all(|column| {
            let across = ramp(column as f32, (start as f32, long));
            let missed = lines
                .iter()
                .filter(|line| contrast(line.luminance(column, across), ink) < CONTRAST)
                .count();
            missed as f32 <= MISSED * lines.len() as f32
        })
    };
    let start = (0..=MOST).step_by(STEP).find(|start| reads(*start));
    start.unwrap_or(MOST) as f32 * unit
}

// One row of the strip, and the page color beside it.
struct Line {
    art: Vec<Roots>,
    page: Roots,
    down: f32,
}

impl Line {
    fn luminance(&self, column: usize, across: f32) -> f32 {
        let share = across * self.down;
        let art = self.art[column];
        let mixed =
            std::array::from_fn(|part| self.page[part] + (art[part] - self.page[part]) * share);
        tone::luminance(tone::light(mixed).map(|part| part.clamp(0.0, 1.0)))
    }
}
