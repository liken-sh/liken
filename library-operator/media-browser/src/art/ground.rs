// An item's page as one opaque picture. The art keeps its own colors at the
// right, and its left side fades into a page color taken from its own left
// edge. Text draws on the page color, so no screen lays a shade over art.

use std::sync::Arc;
use std::thread;

use iced_winit::core::Color;
use image::RgbImage;

use super::Image;

mod clear;
mod compose;
mod corner;
mod field;
mod layout;
mod readable;
mod scale;
mod tone;

pub(super) use readable::Lights;

/// The version of the composition. It is part of a page's key, so a change
/// to how a page is composed never draws a page an older release stored.
/// Raise it with every change to a pixel.
pub(super) const COMPOSITION: u8 = 4;

/// Where the art lies on the page, and how far down it reaches.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Shape {
    /// The page of a film. The art fades out over the first row.
    Film,
    /// The page of a series. The art fades out sooner, over the stills.
    Series,
    /// The banner of the home page. The art reaches the card's foot.
    Card,
}

impl Shape {
    /// Compose the page of this art as opaque RGBA rows.
    pub(super) fn compose(self, art: &RgbImage, width: u32, height: u32) -> Arc<[u8]> {
        compose::compose(art, width, height, self, thread::Builder::new())
    }
}

/// The color of a page, read back from the composed picture's left column.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct PageColor {
    /// Whether the page is light, so its text is dark.
    pub pale: bool,
    /// The color at the top of the page.
    pub top: Color,
    /// The color at the foot of the page, which fills the space under it.
    pub foot: Color,
    /// The `OKLCh` hue of the page, in radians.
    pub hue: f32,
    /// The `OKLCh` chroma of the page.
    pub chroma: f32,
}

// A page's lightness is at least 0.80 or at most 0.32, and the light limit of
// a card takes a white one to 0.84, so one number between them tells the two
// kinds apart with room either way.
const PALE: f32 = 0.56;

impl PageColor {
    /// Read the color back from a composed page's own left column, which
    /// holds no art. The colors of a page from the disk cache are then the
    /// colors of its pixels, and the cache stores nothing beside them.
    pub(super) fn read(rgba: &[u8], width: u32, height: u32) -> Self {
        let (width, height) = (width as usize, height as usize);
        let last = height.saturating_sub(BLOCK);
        let [top, foot] = [0, last].map(|row| block(rgba, width, row));
        let mut mean = [0.0; 3];
        for sample in 0..SAMPLES {
            let light = block(rgba, width, last * sample / (SAMPLES - 1)).map(tone::decoded);
            for (sum, part) in mean.iter_mut().zip(tone::lab(tone::roots(light))) {
                *sum += part / SAMPLES as f32;
            }
        }
        Self::of(top, foot, mean)
    }

    // The color of a page from its two ends and its mean `OKLab` color.
    fn of(top: [f32; 3], foot: [f32; 3], [lightness, a, b]: tone::Lab) -> Self {
        Self {
            pale: lightness > PALE,
            top: Color::from(top),
            foot: Color::from(foot),
            hue: b.atan2(a),
            chroma: a.hypot(b),
        }
    }

    /// A color of the page's own hue at this `OKLCh` lightness, with the
    /// page's chroma up to this much.
    pub fn shade(&self, lightness: f32, most: f32) -> Color {
        let chroma = self.chroma.min(most);
        let (sin, cos) = self.hue.sin_cos();
        let light = tone::shown(tone::from_lab([lightness, chroma * cos, chroma * sin]));
        let codes = tone::Codes::new();
        Color::from(light.map(|part| codes.of(part) / 255.0))
    }
}

// The side of the block one reading is the mean of. The dither repeats every
// four pixels, so the mean of a block is the color before the dither.
const BLOCK: usize = 4;

// The readings down the page that its hue is the mean of.
const SAMPLES: usize = 16;

fn block(rgba: &[u8], width: usize, top: usize) -> [f32; 3] {
    let mut sum = [0.0; 3];
    let mut count = 0.0;
    for row in rgba.chunks_exact(width * 4).skip(top).take(BLOCK) {
        for pixel in row.as_chunks::<4>().0.iter().take(BLOCK) {
            for (sum, code) in sum.iter_mut().zip(pixel) {
                *sum += f32::from(*code) / 255.0;
            }
            count += 1.0;
        }
    }
    sum.map(|part| part / count)
}

/// One composed page, ready to draw.
#[derive(Clone, Debug, PartialEq)]
pub struct Ground {
    pub image: Image,
    pub page: PageColor,
    /// Whether the browser's strip draws dark words over the art at the top
    /// right. The art there can be light on a dark page, and dark on a light
    /// one.
    pub strip_dark: bool,
}

impl Ground {
    /// The ground of these composed pixels, with every color read back from
    /// them.
    pub(super) fn read(image: Image, rgba: &[u8], width: u32, height: u32) -> Self {
        Self {
            image,
            page: PageColor::read(rgba, width, height),
            strip_dark: corner::pale(rgba, width, height),
        }
    }
}

#[cfg(test)]
mod tests;
