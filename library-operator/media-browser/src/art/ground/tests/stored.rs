use std::path::PathBuf;

use image::{Rgb, RgbImage};

use super::super::{COMPOSITION, Shape};

const PAGES: [(&str, Shape, u32, u32); 3] = [
    ("film", Shape::Film, 192, 108),
    ("series", Shape::Series, 192, 108),
    ("card", Shape::Card, 216, 54),
];

// Two processors can round one color to two sides of a step, because the
// power function is not the same to the last bit on both. That moves one or
// two of a page's 60,000 values by one code. The smallest change to the
// composition so far moved 13 of them.
const ROUNDED: usize = 8;

// Art with a color at its edge that changes down the page and is more vivid
// than a page may be, hard bars under the end of the text, and a slope in
// every color at the right.
fn art(shape: Shape) -> RgbImage {
    let edge = match shape {
        Shape::Film => [250, 190, 30],
        Shape::Series => [20, 40, 200],
        Shape::Card => [120, 170, 255],
    };
    RgbImage::from_fn(160, 90, |x, y| {
        let slope = [x + y, 255 - x, 2 * y].map(|part| part as u8);
        let bar = [255 * (y / 6 % 2) as u8; 3];
        let [red, green, blue] = edge;
        Rgb(match x {
            0..=11 => [red, green - y as u8 / 3, blue],
            12..=40 => bar,
            _ => slope,
        })
    })
}

fn composed(shape: Shape, width: u32, height: u32) -> RgbImage {
    let page = shape.compose(&art(shape), width, height);
    RgbImage::from_fn(width, height, |x, y| {
        let [red, green, blue, _] = page.as_chunks::<4>().0[(y * width + x) as usize];
        Rgb([red, green, blue])
    })
}

fn path(name: &str) -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("src/art/ground/tests/stored")
        .join(format!("{name}-{COMPOSITION}.png"))
}

// The disk cache draws a page of the same version without a look at how it
// was composed. So a page that changed needs a new version, and a new version
// needs new files here, which the test under this one writes.
#[test]
fn a_page_is_the_one_this_version_of_the_composition_made() {
    for (name, shape, width, height) in PAGES {
        let stored = image::open(path(name))
            .expect("a new COMPOSITION needs the pages that write_the_pages makes")
            .into_rgb8();
        let page = composed(shape, width, height);
        assert_eq!(page.dimensions(), stored.dimensions(), "{name}");
        let apart = || page.iter().zip(stored.iter()).map(|(a, b)| a.abs_diff(*b));
        let most = apart().max().unwrap_or_default();
        let changed = apart().filter(|apart| *apart > 0).count();
        assert!(
            most <= 1 && changed <= ROUNDED,
            "{name}: {changed} values changed, by {most} at most. Raise COMPOSITION"
        );
    }
}

// Run this by name after COMPOSITION goes up, and delete the older files.
#[test]
#[ignore = "it writes the stored pages of a new version"]
fn write_the_pages() {
    for (name, shape, width, height) in PAGES {
        composed(shape, width, height).save(path(name)).unwrap();
    }
}
