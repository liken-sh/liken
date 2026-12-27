//! How dark each band must be over the scene on the screen, read from the
//! film's preview thumbnail nearest the current time. The display never
//! reads the film's own pixels, which are in mpv's surface.
//!
//! A sheet of thumbnails takes longer to decode than the overlay takes to
//! fade in. So the display reads each sheet when the film moves onto it,
//! about once in 17 minutes, whether or not the overlay is up, and keeps a
//! few kilobytes of brightness for each thumbnail. A summon then has its
//! answer at once.

use iced::Rectangle;
use image::DynamicImage;
use image::imageops;

use crate::art::trickplay::{self, Missing};
use crate::canvas::Canvas;
use crate::film::Screen;

/// The strength that each band needs, from 0 to 1.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Need {
    pub top: f32,
    pub bottom: f32,
}

/// The rows of the overlay's words at the top, from the title to the line
/// under a logo, and at the bottom, from the time to the strip.
const TOP_WORDS: (f32, f32) = (85.0, 265.0);
const BOTTOM_WORDS: (f32, f32) = (865.0, 1040.0);

/// The brightness, from 0 to 1, that the words read over with no shade. A
/// brighter scene is shaded down to it.
const READABLE: f32 = 0.36;

/// The share of a band's cells that may stay brighter than `READABLE`, so a
/// small lamp does not darken the whole width.
const BRIGHTEST: f32 = 0.95;

/// The thumbnail is read as cells of about 30 canvas units, close to the
/// height of a letter.
const COLUMNS: u32 = 64;
const ROW: f32 = 15.0;

/// The brightness of one thumbnail, as `COLUMNS` cells across and `rows`
/// down, each from 0 to 255.
#[derive(Debug, Clone, PartialEq)]
struct Tile {
    rows: u32,
    cells: Vec<u8>,
}

impl Tile {
    fn read(tile: &DynamicImage) -> Self {
        let rows = (COLUMNS * tile.height() / tile.width().max(1)).max(1);
        let cells = imageops::thumbnail(&tile.to_rgb8(), COLUMNS, rows)
            .pixels()
            .map(|pixel| brightness(pixel.0))
            .collect();
        Self { rows, cells }
    }

    /// The brightness, from 0 to 1, at a share of the way across and down.
    fn at(&self, across: f32, down: f32) -> f32 {
        // The black bars around the film need no shade.
        if !(0.0..1.0).contains(&across) || !(0.0..1.0).contains(&down) {
            return 0.0;
        }
        let column = (across * COLUMNS as f32) as usize;
        let row = (down * self.rows as f32) as usize;
        f32::from(self.cells[row * COLUMNS as usize + column]) / 255.0
    }
}

/// The brightness of every thumbnail on one sheet. `first` is the number of
/// its first thumbnail in the film.
#[derive(Debug, Clone, PartialEq)]
pub struct Sheet {
    first: i64,
    tiles: Vec<Tile>,
}

impl Sheet {
    /// Reads the sheet that holds the thumbnail numbered `index`. It decodes
    /// a large JPEG, so it runs on the blocking pool.
    pub fn read(dir: &str, index: i64) -> Result<Self, Missing> {
        let (first, tiles) = trickplay::read_sheet(dir, index, Tile::read)?;
        Ok(Self { first, tiles })
    }

    /// What the bands need over the thumbnail numbered `index`, or `None`
    /// when it is on another sheet. `screen` is the film's size and margins
    /// in the window, when mpv has reported them.
    pub fn need(&self, index: i64, canvas: &Canvas, screen: Option<&Screen>) -> Option<Need> {
        let tile = self.tiles.get(usize::try_from(index - self.first).ok()?)?;
        Some(measure(tile, place(canvas, screen, tile), canvas))
    }
}

/// Where the film is on the canvas: inside the margins that mpv reports, or
/// fitted by the thumbnail's own shape before it has.
fn place(canvas: &Canvas, screen: Option<&Screen>, tile: &Tile) -> Rectangle {
    let (width, height) = (canvas.width(), canvas.height());
    if let Some(screen) = screen {
        let (across, down) = (width / screen.width as f32, height / screen.height as f32);
        return Rectangle {
            x: screen.left as f32 * across,
            y: screen.top as f32 * down,
            width: (screen.width - screen.left - screen.right) as f32 * across,
            height: (screen.height - screen.top - screen.bottom) as f32 * down,
        };
    }
    let (columns, rows) = (COLUMNS as f32, tile.rows as f32);
    let scale = (width / columns).min(height / rows);
    let (wide, high) = (columns * scale, rows * scale);
    Rectangle {
        x: (width - wide) / 2.0,
        y: (height - high) / 2.0,
        width: wide,
        height: high,
    }
}

fn measure(tile: &Tile, film: Rectangle, canvas: &Canvas) -> Need {
    let need = |(from, to): (f32, f32)| {
        let mut cells: Vec<f32> = (0..((to - from) / ROW) as u32)
            .flat_map(|row| (0..COLUMNS).map(move |column| (column, row)))
            .map(|(column, row)| {
                let x = (column as f32 + 0.5) * canvas.width() / COLUMNS as f32;
                let y = from + (row as f32 + 0.5) * ROW;
                tile.at((x - film.x) / film.width, (y - film.y) / film.height)
            })
            .collect();
        cells.sort_by(f32::total_cmp);
        let brightest = cells[((cells.len() - 1) as f32 * BRIGHTEST) as usize];
        (1.0 - READABLE / brightest.max(READABLE)).max(0.0)
    };
    Need {
        top: need(TOP_WORDS),
        bottom: need(BOTTOM_WORDS),
    }
}

/// A colour's brightness, part luma and part its brightest channel, because
/// a saturated colour is harder to read over than its luma says.
fn brightness([red, green, blue]: [u8; 3]) -> u8 {
    let luma = 0.2126 * f32::from(red) + 0.7152 * f32::from(green) + 0.0722 * f32::from(blue);
    (0.65 * luma + 0.35 * f32::from(red.max(green).max(blue))).round() as u8
}

#[cfg(test)]
mod tests {
    use super::super::testing::trickplay;
    use super::*;
    use image::{Rgb, RgbImage};

    /// A 16:9 thumbnail of one grey, with `patch` painted over a share of
    /// its width and height, each a range from 0 to 1.
    fn scene(grey: u8, patch: Option<([f32; 2], [f32; 2])>) -> Tile {
        let ([x0, x1], [y0, y1]) = patch.unwrap_or_default();
        let inside = |at: f32, from: f32, to: f32| at >= from && at < to;
        let picture = RgbImage::from_fn(320, 180, |x, y| {
            let (x, y) = (x as f32 / 320.0, y as f32 / 180.0);
            match inside(x, x0, x1) && inside(y, y0, y1) {
                true => Rgb([255; 3]),
                false => Rgb([grey; 3]),
            }
        });
        Tile::read(&picture.into())
    }

    #[test]
    fn each_band_needs_what_is_under_its_own_words() {
        let white = 1.0 - READABLE;
        for (name, tile, top, bottom) in [
            ("dark", scene(40, None), 0.0, 0.0),
            ("white", scene(255, None), white, white),
            (
                "a bright sky",
                scene(20, Some(([0.0, 1.0], [0.0, 0.4]))),
                white,
                0.0,
            ),
            (
                "a bright floor",
                scene(20, Some(([0.0, 1.0], [0.75, 1.0]))),
                0.0,
                white,
            ),
            (
                "a bright middle",
                scene(20, Some(([0.0, 1.0], [0.35, 0.7]))),
                0.0,
                0.0,
            ),
            (
                "a small lamp",
                scene(20, Some(([0.5, 0.53], [0.05, 0.2]))),
                0.0,
                0.0,
            ),
        ] {
            let canvas = Canvas::default();
            let need = measure(&tile, place(&canvas, None, &tile), &canvas);
            assert!((need.top - top).abs() < 0.01, "{name}: {need:?}");
            assert!((need.bottom - bottom).abs() < 0.01, "{name}: {need:?}");
        }
    }

    /// The bars that mpv leaves around a wide film are black, so words that
    /// are over them need no shade.
    #[test]
    fn words_over_the_black_bars_need_no_shade() {
        let canvas = Canvas::default();
        for (bars, want) in [(0, 0.64), (280, 0.0)] {
            let screen = Screen {
                width: 3840,
                height: 2160,
                top: 2 * bars,
                bottom: 2 * bars,
                left: 0,
                right: 0,
            };
            let tile = scene(255, None);
            let need = measure(&tile, place(&canvas, Some(&screen), &tile), &canvas);
            assert!((need.top - want).abs() < 0.01, "{bars}: {need:?}");
        }
    }

    /// A sheet answers for its own thumbnails and no others, and a film with
    /// no sheets has none to give.
    #[test]
    fn a_sheet_answers_for_its_own_thumbnails() {
        let dir = trickplay("sheet");
        dir.fill(255);
        let canvas = Canvas::default();
        let sheet = Sheet::read(dir.path(), 122).expect("sheet 30, of four thumbnails");
        for (index, answers) in [(119, false), (120, true), (123, true), (124, false)] {
            let need = sheet.need(index, &canvas, None);
            assert_eq!(need.is_some(), answers, "thumbnail {index}");
        }
        for (path, index, missing) in [
            ("/nowhere", 0, trickplay::ALL),
            (dir.path(), 150, 144..i64::MAX),
        ] {
            assert_eq!(Sheet::read(path, index), Err(missing), "{path} {index}");
        }
    }
}
