// One decode: guess the format from the file's bytes, scale the image
// into the drawn box the way the fit asks for, and return straight-alpha
// RGBA at the size the scale landed at.
//
// Triangle is the filter because its kernel widens with the downscale
// ratio, so an art shrink averages the source pixels like a box
// filter, at about a third of Lanczos3's cost. The decode runs once
// per drawn size, so the cheaper filter is enough.

use std::path::Path;

use image::imageops::{self, FilterType};
use image::{DynamicImage, ImageReader, Rgb, RgbImage};

use super::Fit;
use super::store::Scaled;

// A pixel under this alpha is part of the soft outer edge of a shadow or a
// glow, which nobody sees and which would push the letters off their place.
const SEEN: u8 = 24;

// A logo without its clear margins, or nothing for one that is all clear.
fn cut(logo: DynamicImage) -> Option<DynamicImage> {
    if !logo.color().has_alpha() {
        return Some(logo);
    }
    let rgba = logo.into_rgba8();
    let (mut left, mut right) = (rgba.width(), 0);
    let (mut top, mut foot) = (rgba.height(), 0);
    for (y, row) in rgba.rows().enumerate() {
        let mut row = row.map(|pixel| pixel[3] >= SEEN);
        let Some(first) = row.position(|seen| seen) else {
            continue;
        };
        let after = row.rposition(|seen| seen).map_or(0, |last| last + 1);
        left = left.min(first as u32);
        right = right.max((first + after) as u32 + 1);
        top = top.min(y as u32);
        foot = y as u32 + 1;
    }
    (foot > 0).then(|| {
        imageops::crop_imm(&rgba, left, top, right - left, foot - top)
            .to_image()
            .into()
    })
}

// The art as it looks on a black screen. A clear pixel can hold any color,
// which nobody has seen, and the page must not take its color from it.
fn on_black(art: DynamicImage) -> RgbImage {
    if !art.color().has_alpha() {
        return art.into_rgb8();
    }
    let rgba = art.into_rgba8();
    RgbImage::from_fn(rgba.width(), rgba.height(), |x, y| {
        let [red, green, blue, alpha] = rgba.get_pixel(x, y).0.map(u16::from);
        Rgb([red, green, blue].map(|part| ((part * alpha + 127) / 255) as u8))
    })
}

pub(crate) fn decode_art(path: &Path, width: u32, height: u32, fit: Fit) -> Option<Scaled> {
    let reader = ImageReader::open(path).ok()?.with_guessed_format().ok()?;
    let decoded = reader.decode().ok()?;
    let scaled = match fit {
        Fit::Cover => decoded.resize_to_fill(width, height, FilterType::Triangle),
        Fit::Contain => cut(decoded)?.resize(width, height, FilterType::Triangle),
        Fit::Ground(shape) => {
            let page = shape.compose(&on_black(decoded), width, height);
            return Some(Scaled::new(width, height, page));
        }
        // A frame is one part of its file, so `trickplay` decodes it.
        Fit::Frame(_) => return None,
    };
    Some(Scaled::new(
        scaled.width(),
        scaled.height(),
        scaled.to_rgba8().into_raw().into(),
    ))
}

#[cfg(test)]
mod tests {
    use image::{Rgba, RgbaImage};
    use tempfile::TempDir;

    use super::super::{PageColor, Shape};
    use super::*;

    // The left half is clear, and its hidden color is white.
    #[test]
    fn the_hidden_color_of_a_clear_pixel_does_not_set_the_page() {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("art.png");
        RgbaImage::from_fn(320, 180, |x, _| match x < 160 {
            true => Rgba([255, 255, 255, 0]),
            false => Rgba([200, 120, 40, 255]),
        })
        .save(&path)
        .unwrap();
        let page = decode_art(&path, 192, 108, Fit::Ground(Shape::Film)).unwrap();
        assert!(!PageColor::read(&page.rgba, 192, 108).pale);
        assert_eq!(page.rgba.as_chunks::<4>().0[191], [200, 120, 40, 255]);
    }
}
