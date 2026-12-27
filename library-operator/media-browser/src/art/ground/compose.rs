// Draws one page into one buffer, row by row: the page color where there is
// no art, the art's own pixels where it shows in full, and a mix in the fade
// between them.

use std::sync::Arc;
use std::thread;

use image::RgbImage;

use super::corner::Corner;
use super::field::Field;
use super::layout::{Layout, layout, ramp};
use super::scale::{Part, Rows};
use super::tone::{self, Codes, LANES, Light, Roots};
use super::{Shape, clear};

// The most luminance the page color of a card has. The home page is black,
// and a white card on it is by far the brightest thing on the screen.
const CARD_LIGHT: f32 = 0.60;

// The order in which the pixels of each 4 by 4 block step up to the next
// 8-bit code. A page color changes by a few codes down the whole page, so
// without this it draws as wide bands.
const ORDER: [[u8; 4]; 4] = [[0, 8, 2, 10], [12, 4, 14, 6], [3, 11, 1, 9], [15, 7, 13, 5]];

/// Compose the page of this art as opaque RGBA rows. The buffer is made once
/// and never copied, because at 4K it is 33 MB.
///
/// A person waits for this page, and it is the only one being composed, so
/// it takes the thread of this builder too.
pub(super) fn compose(
    art: &RgbImage,
    width: u32,
    height: u32,
    shape: Shape,
    second: thread::Builder,
) -> Arc<[u8]> {
    let mut page: Arc<[u8]> =
        std::iter::repeat_n(u8::MAX, width as usize * height as usize * 4).collect();
    let mut layout = layout(width, height, shape);
    let field = Field::of(art);
    let part = part(art, &layout);
    layout.left.0 += clear::moved(art, part, &layout, &field, (height as f32, shape));
    let corner = Corner::of(art, part, &layout, (width as f32, height as f32), shape);
    let light = match shape {
        Shape::Card => (CARD_LIGHT / field.luminance()).min(1.0),
        Shape::Film | Shape::Series => 1.0,
    };
    let shows: Vec<f32> = (0..layout.columns.len())
        .map(|column| ramp(column as f32, layout.left))
        .collect();
    let painter = Painter {
        art,
        part,
        // From this column on, the art shows in full across.
        full: shows.partition_point(|share| *share < 1.0),
        shows,
        layout,
        field,
        corner,
        height: height as usize,
        pen: Pen {
            codes: Codes::new(),
            light,
        },
    };
    // The cut is at the middle of the art, because the rows under the art
    // cost almost nothing.
    let row = width as usize * 4;
    let cut = painter.layout.rows / 2;
    let into = Arc::get_mut(&mut page).expect("the buffer has one owner");
    let (top, rest) = into.split_at_mut(cut * row);
    let started = thread::scope(|scope| {
        let started = second.spawn_scoped(scope, || painter.paint(top, row, 0));
        painter.paint(rest, row, cut);
        started.is_ok()
    });
    // A system at its limit of threads refuses one more.
    if !started {
        painter.paint(top, row, 0);
    }
    page
}

struct Painter<'a> {
    art: &'a RgbImage,
    part: Part,
    layout: Layout,
    field: Field,
    // The change behind the clock, where the art needs one.
    corner: Option<Corner>,
    // How much of the art shows in each of its columns, and the first
    // column that shows all of it.
    shows: Vec<f32>,
    full: usize,
    height: usize,
    pen: Pen,
}

impl Painter<'_> {
    // Paint the rows of this buffer, which starts at this row of the page.
    fn paint(&self, into: &mut [u8], row: usize, first: usize) {
        let mut rows = Rows::new(self.art, self.part, self.shows.len(), self.layout.rows);
        let mut softened = vec![[0.0; 3]; self.shows.len()];
        for (y, out) in (first..).zip(into.chunks_exact_mut(row)) {
            let out = out.as_chunks_mut::<4>().0;
            let color = tone::from_lab(self.field.at((y as f32 + 0.5) / self.height as f32));
            self.flat(out, tone::shown(color), y);
            let down = self.layout.foot.map_or(1.0, |foot| ramp(y as f32, foot));
            if y < self.layout.rows && down > 0.0 {
                let out = &mut out[self.layout.columns.clone()];
                let mut row = rows.row(y).as_chunks::<3>().0;
                if let Some(corner) = &self.corner {
                    softened.copy_from_slice(row);
                    corner.soften(&mut softened, self.layout.columns.start, y);
                    row = &softened;
                }
                self.art(out, row, color, down, y);
            }
        }
    }

    // One row of the page color. The dither repeats every four pixels, so the
    // row is one block of four, drawn again and again.
    fn flat(&self, out: &mut [[u8; 4]], light: Light, y: usize) {
        let tile: [[u8; 4]; 4] = std::array::from_fn(|x| self.pen.drawn(light, x, y));
        let (blocks, rest) = out.as_chunks_mut::<4>();
        blocks.fill(tile);
        rest.copy_from_slice(&tile[..rest.len()]);
    }

    // One row of the art over the page color, at this share of the way into
    // the fade at its foot.
    fn art(&self, out: &mut [[u8; 4]], row: &[Light], color: Roots, down: f32, y: usize) {
        let start = self.layout.columns.start;
        let fading = if down < 1.0 { row.len() } else { self.full };
        let (fade, whole) = row.split_at(fading);
        for (at, art) in (0..).step_by(LANES).zip(fade.chunks(LANES)) {
            let mut lights = [[0.0; 3]; LANES];
            lights[..art.len()].copy_from_slice(art);
            let mut shares = [0.0; LANES];
            for (share, across) in shares.iter_mut().zip(&self.shows[at..]) {
                *share = across * down;
            }
            let mixed = tone::mixed(&lights, &shares, color);
            for (x, light) in (at..).zip(&mixed[..art.len()]) {
                out[x] = self.pen.drawn(*light, start + x, y);
            }
        }
        for (x, light) in (fading..).zip(whole) {
            out[x] = self.pen.drawn(*light, start + x, y);
        }
    }
}

// The part of the art the page shows: the art covers its box, cut evenly at
// both sides, and the page shows the box from the lifted row down.
fn part(art: &RgbImage, layout: &Layout) -> Part {
    let (across, down) = layout.scaled;
    let whole = Part::centered(art, across / down);
    let row = whole.height / down;
    Part {
        y: whole.y + layout.lifted * row,
        height: layout.rows as f32 * row,
        ..whole
    }
}

// Linear light to the pixel at one place.
#[derive(Clone, Copy)]
struct Pen {
    codes: Codes,
    light: f32,
}

impl Pen {
    #[inline]
    fn drawn(self, light: Light, x: usize, y: usize) -> [u8; 4] {
        let step = (f32::from(ORDER[y & 3][x & 3]) + 0.5) / 16.0;
        let [red, green, blue] = light.map(|part| (self.codes.of(part * self.light) + step) as u8);
        [red, green, blue, u8::MAX]
    }
}
