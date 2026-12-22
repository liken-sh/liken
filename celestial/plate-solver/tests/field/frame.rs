//! Draws frames, and writes them as FITS files.

use std::path::Path;

use plate_solver::stars::Star;

use super::random;

/// The level of the sky in a frame, and the noise around it.
pub const SKY: f64 = 1000.0;
pub const NOISE: f64 = 10.0;

pub struct Frame {
    pub width: usize,
    pub height: usize,
    pub pixels: Vec<f64>,
}

impl Frame {
    /// A frame of sky with no stars.
    pub fn new(width: usize, height: usize) -> Self {
        let mut next = random(7);
        // The sum of twelve uniform numbers is close to a normal one.
        let mut noise = move || (0..12).map(|_| next()).sum::<f64>() - 6.0;
        let pixels = (0..width * height).map(|_| SKY + NOISE * noise()).collect();
        Self {
            width,
            height,
            pixels,
        }
    }

    /// Adds round stars of one width. The flux of each is the sum of its
    /// pixels.
    pub fn with_stars(mut self, stars: &[Star], fwhm: f64) -> Self {
        let sigma = fwhm / 2.354_820;
        for star in stars {
            let peak = star.flux / (std::f64::consts::TAU * sigma * sigma);
            let reach = (5.0 * sigma).ceil() as i64;
            for y in star.y as i64 - reach..=star.y as i64 + reach {
                for x in star.x as i64 - reach..=star.x as i64 + reach {
                    if (0..self.width as i64).contains(&x) && (0..self.height as i64).contains(&y) {
                        let square = (x as f64 - star.x).powi(2) + (y as f64 - star.y).powi(2);
                        self.pixels[y as usize * self.width + x as usize] +=
                            peak * libm::exp(-square / (2.0 * sigma * sigma));
                    }
                }
            }
        }
        self
    }

    /// Adds stars that are out of focus: each is a ring with this radius,
    /// and a hole of 0.4 of the radius. `seeing` is the width of the blur of
    /// the air. The flux of each is the sum of its pixels.
    pub fn with_rings(mut self, stars: &[Star], radius: f64, seeing: f64) -> Self {
        // Many small stars, spread evenly over the ring.
        let (rounds, around) = (12, 90);
        let sigma = f64::max(seeing / 2.354_820, 0.4);
        let points: Vec<Star> = stars
            .iter()
            .flat_map(|star| {
                (0..rounds * around).map(move |i| {
                    let part = (f64::from(i / around) + 0.5) / f64::from(rounds);
                    let distance = radius * libm::sqrt(0.16 + 0.84 * part);
                    let angle = std::f64::consts::TAU * f64::from(i % around) / f64::from(around);
                    Star {
                        x: star.x + distance * libm::cos(angle),
                        y: star.y + distance * libm::sin(angle),
                        flux: star.flux / f64::from(rounds * around),
                    }
                })
            })
            .collect();
        self = self.with_stars(&points, sigma * 2.354_820);
        self
    }

    /// The FITS header of the frame with a BITPIX. An unsigned 16-bit frame
    /// is stored as FITS does it, with a BZERO of 32768.
    pub fn header(&self, bitpix: i64) -> Vec<u8> {
        let (width, height) = (self.width, self.height);
        let zero = if bitpix == 16 { 32768 } else { 0 };
        header(&[
            ("BITPIX", &bitpix.to_string()),
            ("NAXIS", "2"),
            ("NAXIS1", &width.to_string()),
            ("NAXIS2", &height.to_string()),
            ("BZERO", &zero.to_string()),
        ])
    }

    /// Writes the frame. Each value stops at the largest one of the format,
    /// as the pixels of a camera do.
    pub fn write(&self, path: &Path, bitpix: i64) {
        let mut file = self.header(bitpix);
        for value in &self.pixels {
            match bitpix {
                8 => file.push(value.clamp(0.0, 255.0) as u8),
                16 => {
                    let stored = value.clamp(0.0, 65535.0).round() - 32768.0;
                    file.extend((stored as i16).to_be_bytes());
                }
                32 => file.extend((*value as i32).to_be_bytes()),
                64 => file.extend((*value as i64).to_be_bytes()),
                -32 => file.extend((*value as f32).to_be_bytes()),
                _ => file.extend(value.to_be_bytes()),
            }
        }
        file.resize(file.len().next_multiple_of(2880), 0);
        std::fs::write(path, file).unwrap();
    }
}

/// A FITS header with SIMPLE, these cards, and END.
pub fn header(cards: &[(&str, &str)]) -> Vec<u8> {
    let mut text = format!(
        "{:<80}",
        format!("SIMPLE  = {:>20} / a frame of a test", "T")
    );
    for (key, value) in cards {
        text += &format!("{:<80}", format!("{key:<8}= {value:>20}"));
    }
    text += &format!("{:<80}", "END");
    let length = text.len().next_multiple_of(2880);
    format!("{text:<length$}").into_bytes()
}
