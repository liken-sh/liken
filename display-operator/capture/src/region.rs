//! The part of the screen that a capture shows.

use crate::failure::{Failure, Reason};
use serde::Deserialize;

/// A rectangle of the screen, as the xywh= of W3C Media Fragments 1.0 (section 4.2.2) has it.
/// In pixels it counts the pixels of the frame, not those of a scaled output.
#[derive(Clone, Copy, Debug, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Region {
    unit: Unit,
    x: f64,
    y: f64,
    width: f64,
    height: f64,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
enum Unit {
    Pixel,
    Percent,
}

/// Whole pixels of a frame.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Crop {
    /// The first column.
    pub x: u32,
    /// The first row.
    pub y: u32,
    /// How many columns.
    pub width: u32,
    /// How many rows.
    pub height: u32,
}

impl Region {
    /// Checks what needs no screen.
    pub fn check(&self) -> Result<(), Failure> {
        let numbers = [self.x, self.y, self.width, self.height];
        let refuse = |why: &str| Err(Failure::new(Reason::Invalid, why));
        if !numbers.iter().all(|number| *number >= 0.0) {
            return refuse("the region's numbers are not all 0 or more");
        }
        if self.width == 0.0 || self.height == 0.0 {
            return refuse("the region has no pixels");
        }
        if self.unit == Unit::Percent && numbers.iter().any(|number| *number > 100.0) {
            return refuse("the region is over 100 percent");
        }
        Ok(())
    }

    /// Converts the region to whole pixels of a frame. A region that runs past the edge ends at
    /// the edge (section 6.1.2). One that begins outside the frame has none of its pixels and is
    /// refused.
    pub fn of(&self, width: u32, height: u32) -> Result<Crop, Failure> {
        let across = self.axis(self.x, self.width, width);
        let down = self.axis(self.y, self.height, height);
        if across.0 >= width || down.0 >= height {
            return Err(Failure::new(
                Reason::Invalid,
                format!(
                    "xywh= begins at {},{}, outside the screen's {width}x{height}",
                    across.0, down.0
                ),
            ));
        }
        let (x, width) = fit(across, width);
        let (y, height) = fit(down, height);
        Ok(Crop {
            x,
            y,
            width,
            height,
        })
    }

    /// The origin rounds down and the size rounds up, so the region never loses a pixel that the
    /// client asked for. `as` keeps a number that is too large at the largest integer.
    fn axis(&self, origin: f64, size: f64, frame: u32) -> (u32, u32) {
        match self.unit {
            Unit::Pixel => (origin as u32, size as u32),
            Unit::Percent => {
                let frame = f64::from(frame);
                let pixels = |share: f64| share / 100.0 * frame;
                (pixels(origin).floor() as u32, pixels(size).ceil() as u32)
            }
        }
    }
}

/// Ends an axis at the edge of the frame, with an even size, because the encoders refuse an odd
/// one. The size rounds up, and the origin moves back when that no longer fits. In a frame of an
/// odd size, a region over all of it rounds down.
fn fit((origin, size): (u32, u32), frame: u32) -> (u32, u32) {
    let origin = origin.min(frame.saturating_sub(2));
    let size = size.min(frame - origin);
    let size = size + size % 2;
    if size > frame {
        return (0, frame - frame % 2);
    }
    (origin.min(frame - size), size)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn region(unit: Unit, [x, y, width, height]: [f64; 4]) -> Region {
        Region {
            unit,
            x,
            y,
            width,
            height,
        }
    }

    /// The files of ../testdata/capture have the usual cases.
    #[test]
    fn a_region_ends_at_the_edge_with_an_even_size() {
        for (unit, asked, frame, [x, y, width, height]) in [
            (
                Unit::Pixel,
                [1800.0, 100.0, 300.0, 200.0],
                (1920, 1080),
                [1800, 100, 120, 200],
            ),
            (
                Unit::Pixel,
                [100.0, 1000.0, 200.0, 200.0],
                (1920, 1080),
                [100, 1000, 200, 80],
            ),
            (
                Unit::Percent,
                [0.0, 0.0, 100.0, 100.0],
                (1920, 1080),
                [0, 0, 1920, 1080],
            ),
            (
                Unit::Percent,
                [25.0, 25.0, 50.0, 50.0],
                (1920, 1080),
                [480, 270, 960, 540],
            ),
            (
                Unit::Pixel,
                [0.0, 0.0, 101.0, 100.0],
                (1920, 1080),
                [0, 0, 102, 100],
            ),
            (
                Unit::Pixel,
                [0.0, 0.0, 100.0, 101.0],
                (1920, 1080),
                [0, 0, 100, 102],
            ),
            (
                Unit::Pixel,
                [1919.0, 1079.0, 1.0, 1.0],
                (1920, 1080),
                [1918, 1078, 2, 2],
            ),
            (
                Unit::Pixel,
                [1917.0, 0.0, 9.0, 10.0],
                (1920, 1080),
                [1916, 0, 4, 10],
            ),
            (
                Unit::Pixel,
                [0.0, 0.0, 1e30, 1e30],
                (1919, 1081),
                [0, 0, 1918, 1080],
            ),
            (Unit::Pixel, [0.0, 0.0, 1.0, 1.0], (1, 1), [0, 0, 0, 0]),
        ] {
            let crop = region(unit, asked).of(frame.0, frame.1);
            assert_eq!(
                crop,
                Ok(Crop {
                    x,
                    y,
                    width,
                    height
                }),
                "{asked:?} of {frame:?}"
            );
        }
    }

    #[test]
    fn a_number_that_is_no_number_is_refused() {
        let broken = region(Unit::Pixel, [f64::NAN, 0.0, 1.0, 1.0]);
        assert!(broken.check().is_err());
    }
}
