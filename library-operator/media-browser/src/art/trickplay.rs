// One frame of a video, cut out of the preview images beside it. Jellyfin
// writes them ahead of time as sheets of small frames: a directory named
// for its layout, `320 - 10x10` for frames 320 pixels wide and 100 of them
// to a sheet, and in it `0.jpg`, `1.jpg`, and on. The player shows the same
// frames while a person seeks, so a card's frame is the one the film shows
// at that moment.

use std::path::{Path, PathBuf};

use image::imageops::FilterType;
use image::{GrayImage, ImageReader, imageops};

use super::store::Scaled;

/// The seconds between two frames, which is Jellyfin's default and the
/// value media-operator's player reads the sheets by.
const INTERVAL: u32 = 10;

/// The frame at this second of the video or the last one before it, by its
/// number.
pub fn before(second: u32) -> u32 {
    second / INTERVAL
}

/// One frame's place: the sheet that holds it, and where in the sheet.
#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct Tile {
    pub sheet: PathBuf,
    width: u32,
    columns: u32,
    rows: u32,
    place: u32,
}

/// The place of one frame in the sheets of this directory, or nothing
/// where the directory holds no sheets. A frame past the last sheet is
/// read from the last one, because a line can stand after the last frame
/// the sheets were cut from.
pub(crate) fn tile(directory: &Path, frame: u32) -> Option<Tile> {
    let (layout, (width, columns, rows)) = names(directory)?
        .into_iter()
        .filter_map(|name| Some((directory.join(&name), layout(&name)?)))
        .min()?;
    let last = names(&layout)?
        .iter()
        .filter_map(|name| name.strip_suffix(".jpg")?.parse::<u32>().ok())
        .max()?;
    let each = columns * rows;
    Some(Tile {
        sheet: layout.join(format!("{}.jpg", (frame / each).min(last))),
        width,
        columns,
        rows,
        place: frame % each,
    })
}

/// The frame itself, scaled to cover this box. Nothing where the sheet does
/// not decode or is too small for the place.
///
/// A moment stands between two frames, and one of them is often a cut to
/// black or a blur. The card takes the one with more to see, which is the
/// one whose light and dark are further apart.
pub(crate) fn decode(tile: &Tile, width: u32, height: u32) -> Option<Scaled> {
    let reader = ImageReader::open(&tile.sheet).ok()?;
    let sheet = reader.with_guessed_format().ok()?.decode().ok()?;
    // The layout names a frame's width alone. Its height is a share of the
    // sheet's, which follows the shape of the film.
    let tall = sheet.height() / tile.rows;
    if tall == 0 || tile.columns * tile.width > sheet.width() {
        return None;
    }
    let frame = [tile.place, tile.place + 1]
        .into_iter()
        .filter(|place| *place < tile.columns * tile.rows)
        .map(|place| {
            let (left, top) = (
                place % tile.columns * tile.width,
                place / tile.columns * tall,
            );
            sheet.crop_imm(left, top, tile.width, tall)
        })
        // The first of equals is the frame before the moment.
        .rev()
        .max_by_key(|frame| spread(&frame.to_luma8()))?;
    drop(sheet);
    // A frame is drawn larger than it is stored, and CatmullRom keeps an
    // enlarged edge firmer than the filter a poster is reduced with.
    let frame = frame.resize_to_fill(width, height, FilterType::CatmullRom);
    let pixels = imageops::crop_imm(&frame, 0, 0, frame.width(), frame.height()).to_image();
    Some(Scaled::new(
        frame.width(),
        frame.height(),
        pixels.into_raw().into(),
    ))
}

// How far a picture's shades stand from their middle, as a variance.
fn spread(shades: &GrayImage) -> u64 {
    let count = shades.len().max(1) as u64;
    let (sum, squares) = shades.iter().fold((0, 0), |(sum, squares), shade| {
        let shade = u64::from(*shade);
        (sum + shade, squares + shade * shade)
    });
    (squares / count).saturating_sub((sum / count).pow(2))
}

fn names(directory: &Path) -> Option<Vec<String>> {
    Some(
        std::fs::read_dir(directory)
            .ok()?
            .flatten()
            .map(|entry| entry.file_name().to_string_lossy().into_owned())
            .collect(),
    )
}

// A layout's name as the frame width, the columns, and the rows.
fn layout(name: &str) -> Option<(u32, u32, u32)> {
    let (width, grid) = name.split_once(" - ")?;
    let (columns, rows) = grid.split_once('x')?;
    let number = |text: &str| {
        text.parse::<u32>()
            .ok()
            .filter(|value| (1..=4_096).contains(value))
    };
    Some((number(width)?, number(columns)?, number(rows)?))
}

#[cfg(test)]
mod tests {
    use std::fs;

    use image::{Rgb, RgbImage};
    use tempfile::TempDir;

    use super::*;

    // Two sheets of two by two frames. Each frame is a shade of its own over
    // black, so a later one has more to see, but for the last of each sheet,
    // which is black.
    fn sheets() -> TempDir {
        let dir = TempDir::new().unwrap();
        let layout = dir.path().join("16 - 2x2");
        fs::create_dir(&layout).unwrap();
        for sheet in 0..2_u32 {
            let image = RgbImage::from_fn(32, 16, |x, y| {
                let frame = sheet * 4 + (y / 8) * 2 + x / 16;
                let lit = x % 16 < 8 && frame % 4 != 3;
                Rgb([if lit { 60 + frame as u8 * 25 } else { 0 }; 3])
            });
            image.save(layout.join(format!("{sheet}.jpg"))).unwrap();
        }
        dir
    }

    #[test]
    fn a_second_is_in_the_ten_that_follow_its_frame() {
        for (second, frame) in [(0, 0), (9, 0), (10, 1), (3_437, 343)] {
            assert_eq!(before(second), frame, "{second}");
        }
    }

    #[test]
    fn a_moment_shows_the_frame_beside_it_with_more_to_see() {
        let dir = sheets();
        // The frame asked for, and the one that is drawn.
        for (asked, drawn) in [(0, 1), (1, 2), (2, 2), (4, 5), (6, 6)] {
            let tile = tile(dir.path(), asked).unwrap();
            let scaled = decode(&tile, 32, 16).unwrap();
            assert_eq!((scaled.width, scaled.height), (32, 16));
            let lit = i32::from(scaled.rgba[(8 * 32 + 6) * 4]);
            assert!((lit - (60 + drawn * 25)).abs() < 12, "{asked} {lit}");
        }
    }

    #[test]
    fn a_frame_past_the_end_is_read_from_the_last_sheet() {
        let dir = sheets();
        let last = tile(dir.path(), 99).unwrap();
        assert!(last.sheet.ends_with("16 - 2x2/1.jpg"));
    }

    #[test]
    fn a_directory_with_no_sheets_holds_no_frame() {
        let dir = TempDir::new().unwrap();
        assert_eq!(tile(&dir.path().join("missing"), 0), None);
        assert_eq!(tile(dir.path(), 0), None);
        for name in ["320", "320 - 10", "320 - 0x10", "wide - 10x10"] {
            fs::create_dir_all(dir.path().join(name)).unwrap();
        }
        assert_eq!(tile(dir.path(), 0), None);
        fs::create_dir(dir.path().join("320 - 10x10")).unwrap();
        assert_eq!(tile(dir.path(), 0), None);
    }

    #[test]
    fn a_sheet_smaller_than_its_layout_says_holds_no_frame() {
        let dir = TempDir::new().unwrap();
        let layout = dir.path().join("320 - 10x10");
        fs::create_dir(&layout).unwrap();
        RgbImage::new(32, 16).save(layout.join("0.jpg")).unwrap();
        assert!(decode(&tile(dir.path(), 0).unwrap(), 32, 16).is_none());
    }
}
