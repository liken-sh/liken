//! The width of a star: its full width at half maximum (FWHM), in pixels.
//! For a star out of focus, that is the diameter of the outline at half of
//! its brightest part, with the dark center inside.

use crate::outline;
use crate::pixels::Pixels;

/// The widest star that this measures, in pixels from the center. The
/// margin around a tile is this wide, so every star of a tile fits.
pub const REACH: usize = 64;

/// Pixels of a star fainter than this part of its peak are mostly noise
/// and the wings of the star, so the fit leaves them out.
const FLOOR: f64 = 0.2;

/// The width of a star.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Width {
    /// A star whose light falls from its center outwards.
    Focused(f64),
    /// A disk or a ring, whose outline has this diameter.
    Defocused(f64),
}

impl Width {
    pub fn pixels(self) -> f64 {
        match self {
            Self::Focused(pixels) | Self::Defocused(pixels) => pixels,
        }
    }
}

/// Measures the star at (x, y), over a background and in noise with this
/// standard deviation.
///
/// The detector finds pieces of a ring, and noise on it, that are each as
/// narrow as a star in perfect focus. So a narrow width counts only when
/// the light around it, down to half of its brightest part, is about as
/// narrow. Otherwise the width is that of the whole outline.
pub fn measure(pixels: &Pixels, at: (f64, f64), background: f64, noise: f64) -> Option<Width> {
    let outline = outline::diameter(pixels, at, background, noise)?;
    // The outline is of the mean of nine pixels, and of whole pixels, so
    // it is up to three pixels wider than a narrow star. The fit to a disk
    // that is brighter on one side is much wider than its outline.
    let same = |fwhm: &f64| *fwhm < outline * 1.25 && outline < (fwhm * 1.5).max(fwhm + 3.0);
    let focused = fwhm(pixels, at, background).filter(same);
    Some(focused.map_or(Width::Defocused(outline), Width::Focused))
}

/// Measures a star in focus with its center at (x, y).
///
/// The logarithm of a Gaussian falls in a straight line with the square of
/// the distance from its center, and the slope of the line gives the
/// width. A fit of that line works for a star that covers a few pixels,
/// where counting the pixels above half maximum is off by a pixel or more.
/// It has no answer for light that doesn't fall from the center outwards,
/// and then the area above half maximum gives the width.
fn fwhm(pixels: &Pixels, (x, y): (f64, f64), background: f64) -> Option<f64> {
    let center = (libm::round(x) as i64, libm::round(y) as i64);
    let peak = (-1..=1)
        .flat_map(|dy| (-1..=1).map(move |dx| (dx, dy)))
        .filter_map(|(dx, dy)| pixels.at(center.0 + dx, center.1 + dy))
        .fold(f64::NEG_INFINITY, f64::max)
        - background;
    if peak.is_nan() || peak <= 0.0 {
        return None;
    }
    let half = background + peak / 2.0;
    let area = connected_above(pixels, center, half)?;
    let from_area = 2.0 * libm::sqrt(area as f64 / std::f64::consts::PI);
    let fitted = fit(pixels, (x, y), background, peak, from_area.max(2.0));
    // A fit far from the area is of a blend, or of noise.
    let agrees = |width: &f64| (0.5..2.0).contains(&(width / from_area));
    Some(fitted.filter(agrees).unwrap_or(from_area))
}

/// Counts the pixels above a level that are connected to the center. A
/// star that reaches the edge of the window has no answer.
fn connected_above(pixels: &Pixels, center: (i64, i64), level: f64) -> Option<usize> {
    let side = 2 * REACH as i64 + 1;
    let mut seen = vec![false; (side * side) as usize];
    let mut next = vec![(0_i64, 0_i64)];
    let mut area = 0;
    while let Some((dx, dy)) = next.pop() {
        if dx.abs() > REACH as i64 || dy.abs() > REACH as i64 {
            return None;
        }
        let index = ((dy + REACH as i64) * side + dx + REACH as i64) as usize;
        let above = pixels
            .at(center.0 + dx, center.1 + dy)
            .is_some_and(|value| value > level);
        // The center can be a little darker than half of the brightest pixel
        // next to it.
        if std::mem::replace(&mut seen[index], true) || !(above || (dx, dy) == (0, 0)) {
            continue;
        }
        area += 1;
        next.extend([(dx + 1, dy), (dx - 1, dy), (dx, dy + 1), (dx, dy - 1)]);
    }
    Some(area)
}

/// Fits a Gaussian to the pixels within `radius` of (x, y).
fn fit(
    pixels: &Pixels,
    (x, y): (f64, f64),
    background: f64,
    peak: f64,
    radius: f64,
) -> Option<f64> {
    let reach = libm::ceil(radius) as i64;
    let center = (libm::round(x) as i64, libm::round(y) as i64);
    let (mut n, mut sum_q, mut sum_v, mut sum_qq, mut sum_qv) = (0.0, 0.0, 0.0, 0.0, 0.0);
    for row in center.1 - reach..=center.1 + reach {
        for column in center.0 - reach..=center.0 + reach {
            let (dx, dy) = (column as f64 - x, row as f64 - y);
            let q = dx * dx + dy * dy;
            let Some(value) = pixels.at(column, row) else {
                continue;
            };
            let level = (value - background) / peak;
            if q > radius * radius || level < FLOOR {
                continue;
            }
            // The noise of the logarithm grows as the pixel gets fainter.
            let weight = level * level;
            let v = libm::log(level);
            n += weight;
            sum_q += weight * q;
            sum_v += weight * v;
            sum_qq += weight * q * q;
            sum_qv += weight * q * v;
        }
    }
    let slope = (n * sum_qv - sum_q * sum_v) / (n * sum_qq - sum_q * sum_q);
    // FWHM² = 8 ln 2 σ², and the slope is -1 / 2σ².
    let square = -4.0 * std::f64::consts::LN_2 / slope;
    (square.is_finite() && square > 0.0).then(|| libm::sqrt(square))
}

/// The median, or nothing for no values.
pub fn median(mut values: Vec<f64>) -> Option<f64> {
    values.sort_by(f64::total_cmp);
    let upper = *values.get(values.len() / 2)?;
    if values.len() % 2 == 1 {
        return Some(upper);
    }
    Some((values[values.len() / 2 - 1] + upper) / 2.0)
}
