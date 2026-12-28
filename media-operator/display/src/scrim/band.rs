//! The shape of a band and its picture. The picture holds only the shape,
//! at full strength, and the renderer scales its alpha for each frame, so
//! a fade uploads nothing.

use iced::advanced::image::Handle;
use iced::{Point, Rectangle, Size};

use crate::canvas::{Brush, Canvas};
use crate::theme::CANVAS_HEIGHT;

/// The top band is whole down to 170 and gone at 420. The line under a title
/// ends near 220, and the line under a logo ends near 265.
const TOP_WHOLE: f32 = 170.0;
const TOP_END: f32 = 420.0;
/// The bottom band starts at 650 and is whole from 960, under the bar. The
/// time over the bar starts near 864.
pub const BOTTOM_START: f32 = 650.0;
const BOTTOM_WHOLE: f32 = 960.0;

/// One band, by the rows where it is clear and where it is whole.
#[derive(Debug, Clone, Copy)]
pub struct Band {
    clear: f32,
    whole: f32,
}

impl Band {
    pub fn top() -> Self {
        Self {
            clear: TOP_END,
            whole: TOP_WHOLE,
        }
    }

    pub fn bottom() -> Self {
        Self {
            clear: BOTTOM_START,
            whole: BOTTOM_WHOLE,
        }
    }

    /// How much of the band's strength is at `row`, from 0 to 1. Its first
    /// and second derivatives are 0 at both ends, so neither end shows as a
    /// line.
    fn share(&self, row: f32) -> f32 {
        let t = ((row - self.clear) / (self.whole - self.clear)).clamp(0.0, 1.0);
        t * t * t * (t * (6.0 * t - 15.0) + 10.0)
    }

    /// The rows that the band covers.
    fn rows(&self) -> (f32, f32) {
        match self.clear < self.whole {
            true => (self.clear, CANVAS_HEIGHT),
            false => (0.0, self.clear),
        }
    }

    /// The band's picture for an output, or `None` when the output has no
    /// pixels.
    pub fn picture(&self, canvas: &Canvas, density: f32) -> Option<Picture> {
        let scale = canvas.scale() * density;
        let (start, end) = self.rows();
        // Whole output rows from the band's own edge of the screen, so each
        // row of the picture lands on one row of the output.
        let height = ((end - start) * scale).ceil() as u32;
        if height == 0 {
            return None;
        }
        let top = match start > 0.0 {
            true => end - height as f32 / scale,
            false => 0.0,
        };
        let pixels = (0..height)
            .flat_map(|y| {
                let share = self.share(top + (y as f32 + 0.5) / scale);
                (0..TILE).flat_map(move |x| [0, 0, 0, dithered(share, x, y)])
            })
            .collect::<Vec<u8>>();
        Some(Picture {
            handle: Handle::from_rgba(TILE, height, pixels),
            tile: Rectangle::new(
                Point::new(0.0, top),
                Size::new(TILE as f32 / scale, height as f32 / scale),
            ),
            across: (canvas.width() * scale / TILE as f32).ceil() as u32,
        })
    }
}

/// The width of the picture in output pixels. It repeats across the screen,
/// because a picture of a whole band at 4K is 13 MB, and a column one pixel
/// wide cannot hold a dither.
const TILE: u32 = 64;

/// The alpha of one pixel. Over a flat bright scene, a slow ramp in 255
/// steps shows as thin stripes. The dither breaks each step up over an 8 by
/// 8 pattern, by up to a level either way, because the band draws the
/// picture at about half its strength.
fn dithered(share: f32, x: u32, y: u32) -> u8 {
    if share <= 0.0 {
        return 0;
    }
    let level = share * 255.0;
    // The dither grows from nothing with the ramp, so it draws no edge
    // where the band starts.
    let nudge = 2.0 * (bayer(x, y) - 0.5) * level.min(1.0);
    (level + nudge).round().clamp(0.0, 255.0) as u8
}

/// The place of `(x, y)` in an 8 by 8 ordered dither, from 0 to 1.
fn bayer(x: u32, y: u32) -> f32 {
    let place = (0..3).fold(0, |place, bit| {
        let (x, y) = (x >> bit & 1, y >> bit & 1);
        place << 2 | (x ^ y) << 1 | y
    });
    (place as f32 + 0.5) / 64.0
}

/// A band's picture, the place of its first tile in canvas units, and how
/// many tiles cross the screen.
#[derive(Debug, Clone)]
pub struct Picture {
    handle: Handle,
    tile: Rectangle,
    across: u32,
}

impl Picture {
    pub fn draw(&self, brush: &mut Brush<'_>) {
        for at in 0..self.across {
            let tile = Rectangle {
                x: at as f32 * self.tile.width,
                ..self.tile
            };
            brush.image(tile, &self.handle);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The alpha of each row, as the mean of the row's dither.
    fn rows(picture: &Picture) -> Vec<f32> {
        let Handle::Rgba { pixels, .. } = &picture.handle else {
            panic!("a band is RGBA");
        };
        pixels
            .chunks(TILE as usize * 4)
            .map(|row| row.chunks(4).map(|pixel| f32::from(pixel[3])).sum::<f32>() / TILE as f32)
            .collect()
    }

    /// On every output the pictures cover whole rows, start and end at the
    /// screen's edges, and leave the middle of the film clear.
    #[test]
    fn the_bands_reach_their_edges_and_never_meet() {
        for (width, height, density) in [
            (1920.0, 1080.0, 1.0),
            (3840.0, 2160.0, 1.0),
            (1920.0, 1080.0, 2.0),
            (1366.0, 768.0, 1.0),
            (2560.0, 1080.0, 1.0),
        ] {
            let canvas = Canvas::for_output(Size::new(width, height));
            let [top, bottom] = [Band::top(), Band::bottom()]
                .map(|band| band.picture(&canvas, density).expect("a picture"));
            assert_eq!(top.tile.y, 0.0);
            assert!((bottom.tile.y + bottom.tile.height - CANVAS_HEIGHT).abs() < 0.01);
            assert!(top.tile.height + 200.0 < bottom.tile.y);
            assert!(top.across as f32 * top.tile.width >= canvas.width());
        }
    }

    /// The dither spreads each row's alpha about its true value, so the mean
    /// moves by less than a level from row to row where the ramp is slow.
    #[test]
    fn a_band_starts_and_ends_with_no_step() {
        let picture = Band::top()
            .picture(&Canvas::default(), 1.0)
            .expect("a picture");
        let rows = rows(&picture);
        let near = |from: usize, to: usize| {
            rows[from..to]
                .windows(9)
                .map(|pair| (pair[0] - pair[8]).abs())
                .fold(0.0, f32::max)
        };
        assert!(near(165, 185) < 1.5, "{}", near(165, 185));
        assert!(near(400, 420) < 1.5, "{}", near(400, 420));
        assert_eq!(rows[419].round(), 0.0);
    }

    #[test]
    fn an_output_with_no_pixels_has_no_band() {
        assert!(Band::top().picture(&Canvas::default(), 0.0).is_none());
    }
}
