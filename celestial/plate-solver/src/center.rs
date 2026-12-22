//! The center of a star, to a small part of a pixel.

use crate::pixels::Pixels;

/// Moves the position of a star to the center of its light, over a
/// background.
///
/// `celestial-solver` gives the center of the pixels that stand out from the
/// sky. One more pixel on one side moves it by a part of a pixel, also for a
/// bright star. This weighs each pixel by a round Gaussian as wide as the
/// star, so a pixel at the edge counts for little. SourceExtractor's
/// `XWIN_IMAGE` is computed the same way.
pub fn center(pixels: &Pixels, start: (f64, f64), background: f64, fwhm: f64) -> (f64, f64) {
    // FWHM² = 8 ln 2 σ², and this is 1 / 2σ².
    let slope = 4.0 * std::f64::consts::LN_2 / (fwhm * fwhm);
    let reach = libm::ceil(fwhm * 1.5) as i64;
    let (mut x, mut y) = start;
    // Each step leaves a small part of the error of the one before.
    for _ in 0..5 {
        let middle = (libm::round(x) as i64, libm::round(y) as i64);
        let (mut sum, mut sum_x, mut sum_y) = (0.0, 0.0, 0.0);
        for row in middle.1 - reach..=middle.1 + reach {
            for column in middle.0 - reach..=middle.0 + reach {
                let Some(value) = pixels.at(column, row) else {
                    continue;
                };
                let (dx, dy) = (column as f64 - x, row as f64 - y);
                let weight = libm::exp(-(dx * dx + dy * dy) * slope);
                let light = (value - background) * weight;
                sum += light;
                sum_x += light * dx;
                sum_y += light * dy;
            }
        }
        // The window pulls the mean halfway back to where it started, for a
        // star as wide as the window, so the step is twice the mean.
        x += 2.0 * sum_x / sum;
        y += 2.0 * sum_y / sum;
        // A star doesn't move this far. A neighbor or noise pulled it.
        let moved = libm::hypot(x - start.0, y - start.1);
        if moved.is_nan() || moved > 1.0 {
            return start;
        }
    }
    (x, y)
}
