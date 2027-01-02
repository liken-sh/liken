//! Whether one picture has color.
//!
//! A picture has none when its color follows from its lightness alone. That covers a gray picture,
//! and also a sepia print and a blue night tint, where every gray has one tint everywhere in the
//! picture. The amount of color alone would put such a print beside a color film that was drained
//! until little is left.

use super::jpeg::{Colors, Picture};

/// Each picture is averaged down to this many cells before it is measured, which removes the noise
/// of the grain and of the JPEG blocks.
pub const CELLS_WIDE: usize = 64;
pub const CELLS_HIGH: usize = 36;

/// The mean lightness, of 100, that a picture needs to count. A fade and the empty end of the last
/// sheet are below it.
const LIT_PICTURE: f64 = 4.0;
/// The lightness below which one cell is black, as the bars of a wide film are. A black cell has no
/// color to measure in any film.
const BLACK_CELL: f64 = 2.0;
/// The mean distance from the picture's own tint under which the picture has no color. The distance
/// is in the Lab color space, where about 2 is the smallest difference that a person sees. A strong
/// tint is less even than a weak one, because the JPEG stores color at half the resolution of
/// light, so the distance may also be this share of the tint's own strength.
const COLORLESS_DISTANCE: f64 = 1.0;
const COLORLESS_SHARE: f64 = 0.18;

/// A rectangle of pixels.
#[derive(Clone, Copy)]
pub struct Area {
    pub x: usize,
    pub y: usize,
    pub width: usize,
    pub height: usize,
}

impl Area {
    fn cell(self, column: usize, row: usize) -> Area {
        let (x, y) = (
            column * self.width / CELLS_WIDE,
            row * self.height / CELLS_HIGH,
        );
        Area {
            x: self.x + x,
            y: self.y + y,
            width: (column + 1) * self.width / CELLS_WIDE - x,
            height: (row + 1) * self.height / CELLS_HIGH - y,
        }
    }
}

/// What the mean colors of a picture show.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Tint {
    /// The mean distance of the cells from the picture's own tint.
    pub distance: f64,
    /// The distance under which the picture has no color.
    pub allowed: f64,
}

impl Tint {
    pub fn is_colorless(self) -> bool {
        self.distance < self.allowed
    }
}

/// Fits the picture's tint as a curve over its lightness. `None` is a picture too dark to say.
pub fn tint_of(sheet: &Picture, area: Area) -> Option<Tint> {
    let mut cells = Vec::with_capacity(CELLS_WIDE * CELLS_HIGH);
    let mut total = 0.0;
    for row in 0..CELLS_HIGH {
        for column in 0..CELLS_WIDE {
            let cell = lab_of(mean_of(sheet, area.cell(column, row)));
            total += cell.lightness;
            if cell.lightness >= BLACK_CELL {
                cells.push(cell);
            }
        }
    }
    if total / ((CELLS_WIDE * CELLS_HIGH) as f64) < LIT_PICTURE {
        return None;
    }
    let (a, b) = fitted(&cells);
    let (mut distance, mut tint_a, mut tint_b) = (0.0, 0.0, 0.0);
    for cell in &cells {
        distance += (cell.a - a.at(cell.lightness)).hypot(cell.b - b.at(cell.lightness));
        tint_a += cell.a;
        tint_b += cell.b;
    }
    let count = cells.len() as f64;
    let allowed = f64::max(
        COLORLESS_DISTANCE,
        COLORLESS_SHARE * tint_a.hypot(tint_b) / count,
    );
    Some(Tint {
        distance: distance / count,
        allowed,
    })
}

/// The mean of one cell as red, green, and blue from 0 to 255. A mean of the JPEG's own components
/// is the mean of the colors, because the one is a linear change of the other.
fn mean_of(sheet: &Picture, area: Area) -> [f64; 3] {
    let mean = |plane| {
        let mut sum = 0_u32;
        for y in area.y..area.y + area.height {
            for x in area.x..area.x + area.width {
                sum += u32::from(sheet.sample(plane, x, y));
            }
        }
        f64::from(sum) / ((area.width * area.height) as f64)
    };
    match sheet.colors {
        Colors::Gray => [mean(0); 3],
        Colors::Rgb => [mean(0), mean(1), mean(2)],
        Colors::YCbCr => {
            let (light, blue, red) = (mean(0), mean(1) - 128.0, mean(2) - 128.0);
            [
                light + 1.402 * red,
                light - 0.344136 * blue - 0.714136 * red,
                light + 1.772 * blue,
            ]
        }
    }
}

/// A color in the Lab color space.
#[derive(Clone, Copy)]
struct Lab {
    lightness: f64,
    a: f64,
    b: f64,
}

/// The Lab color of one sRGB color, with the white point D65.
fn lab_of([red, green, blue]: [f64; 3]) -> Lab {
    let (red, green, blue) = (linear_light(red), linear_light(green), linear_light(blue));
    let x = lab_curve((0.4124 * red + 0.3576 * green + 0.1805 * blue) / 0.9505);
    let y = lab_curve(0.2126 * red + 0.7152 * green + 0.0722 * blue);
    let z = lab_curve((0.0193 * red + 0.1192 * green + 0.9505 * blue) / 1.089);
    Lab {
        lightness: 116.0 * y - 16.0,
        a: 500.0 * (x - y),
        b: 200.0 * (y - z),
    }
}

fn linear_light(value: f64) -> f64 {
    let value = (value / 255.0).clamp(0.0, 1.0);
    if value <= 0.04045 {
        value / 12.92
    } else {
        ((value + 0.055) / 1.055).powf(2.4)
    }
}

fn lab_curve(value: f64) -> f64 {
    if value <= 0.008856 {
        7.787 * value + 16.0 / 116.0
    } else {
        value.cbrt()
    }
}

/// A tint as a square curve over the lightness.
#[derive(Clone, Copy, Default)]
struct Curve([f64; 3]);

impl Curve {
    fn at(self, lightness: f64) -> f64 {
        let x = centered(lightness);
        self.0[0] + x * (self.0[1] + x * self.0[2])
    }
}

/// The lightness from -1 to 1, which keeps the sums of the fit of one size.
fn centered(lightness: f64) -> f64 {
    lightness / 50.0 - 1.0
}

/// The least squares fit of both parts of the tint. The small number on the diagonal answers a
/// picture of one lightness, which has no one curve.
fn fitted(cells: &[Lab]) -> (Curve, Curve) {
    let mut powers = [0.0; 5];
    let (mut sum_a, mut sum_b) = ([0.0; 3], [0.0; 3]);
    for cell in cells {
        let (x, mut power) = (centered(cell.lightness), 1.0);
        for (at, sum) in powers.iter_mut().enumerate() {
            if at < 3 {
                sum_a[at] += power * cell.a;
                sum_b[at] += power * cell.b;
            }
            *sum += power;
            power *= x;
        }
    }
    let mut system: [[f64; 5]; 3] = std::array::from_fn(|row| {
        [
            powers[row],
            powers[row + 1],
            powers[row + 2],
            sum_a[row],
            sum_b[row],
        ]
    });
    for (at, row) in system.iter_mut().enumerate() {
        row[at] += 1e-3;
    }
    for pivot in 0..3 {
        let from = system[pivot];
        for (_, row) in system.iter_mut().enumerate().filter(|(at, _)| *at != pivot) {
            let factor = row[pivot] / from[pivot];
            for column in pivot..5 {
                row[column] -= factor * from[column];
            }
        }
    }
    let solved = |column: usize| {
        Curve(std::array::from_fn(|row| {
            system[row][column] / system[row][row]
        }))
    };
    (solved(3), solved(4))
}
