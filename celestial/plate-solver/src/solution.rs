//! The solution of a list of stars, and the checks that it must pass.

use std::ops::RangeInclusive;

use celestial_core::math::angular_separation;
use celestial_solver::fit_wcs::solution::WcsSolution;
use celestial_solver::match_field::StarPair;
use celestial_solver::solve::SolveResult;
use serde::{Deserialize, Serialize};

use crate::failure::Failure;
use crate::rounding::rounded;

/// How much a camera's pixels can differ from squares. Refraction near the
/// horizon stretches a frame by less than 1 percent.
const MOST_STRETCH: f64 = 0.05;

/// The fewest stars of a real match. Chance matches a few stars of a list
/// that isn't random, such as the pieces of rings or the images of a mount
/// that jumped.
pub const LEAST_MATCHED: usize = 15;

/// The largest standard error of the frame's center, in pixels, when each
/// star's position has one of a pixel. The error grows with the distance
/// between the center and the stars, so stars in one corner need to be many.
const MOST_ERROR: f64 = 1.0;

/// The farthest that the center of the frame can be from the middle of the
/// matched stars, as a multiple of their standard deviation in that
/// direction. Stars that fill the frame have 0, and stars that fill one half
/// have 1.7. Between the stars and a center farther out, the distortion of
/// the optics is unknown.
const FARTHEST: f64 = 5.0;

/// The solution has no terms for the distortion of the optics, so with a
/// wide lens only the stars of one part of the frame fit it. Within this
/// distance of their middle, in the unit of `FARTHEST`, the fit places the
/// center well with larger residuals.
const NEAR: f64 = 0.5;

/// The largest root mean square of the residuals, in pixels, when the center
/// is within `NEAR`, and when it is farther. `celestial-solver` drops a star
/// that is 3 pixels off, so the residuals of a frame with a strong
/// distortion stay near 2 pixels and don't show how strong it is. When few
/// stars match, they are the ones that fit by chance, and their residuals
/// are smaller. The stars of a good lens have less than 0.6.
const MOST_RESIDUAL_NEAR: f64 = 1.5;
const MOST_RESIDUAL_FAR: f64 = 0.6;

/// The largest error of the center from distortion, in pixels. Distortion
/// bends the frame like a parabola near the stars. When the residuals of a
/// straight fit to a parabola are r, the fit is off by about r · d² at the
/// distance d, in the unit of `FARTHEST`.
const MOST_BEND: f64 = 4.0;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Solution {
    /// The center of the frame, ICRS.
    pub ra_degrees: f64,
    pub dec_degrees: f64,
    /// The plate scale, in arcseconds per pixel.
    pub scale: f64,
    /// The direction of the frame's y axis on the sky, from 0 up to 360: 0
    /// is north, and 90 is east. It is astrometry.net's orientation.
    pub rotation_degrees: f64,
    pub parity: Parity,
    /// How many stars of the list the solution places on a star of the
    /// catalog.
    pub matched: usize,
    /// The natural logarithm of how much better a real match explains the
    /// stars than chance does. The least that `celestial-solver` accepts is
    /// 20.7, or a billion to one.
    pub log_odds: f64,
}

/// Which way around the frame shows the sky, by the names of
/// astrometry.net. The x axis is along a row of the file, and the y axis
/// goes from the first row to the last.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Parity {
    /// With the y axis up, the frame shows the sky as the eye does: east is
    /// 90 degrees to the left of north.
    Positive,
    /// With the y axis up, the frame is a mirror image of the sky.
    Negative,
}

/// What a match is.
pub enum Verdict {
    Accepted(Solution),
    /// Chance, or a match of another camera or another place.
    Rejected,
    /// A real match of stars that don't say where the center of the frame
    /// is, and what a person can do about it.
    NoCenter(String),
}

/// Judges a match of a camera with this scale near this position.
///
/// `celestial-solver` accepts a match when a billion to one odds are
/// against chance, with the assumption that false stars are spread evenly
/// over the frame. The false stars of a nebula are not: they follow its
/// edges, and such a list can pass by chance. A chance match has few stars
/// and a random scale and shape, so these checks reject it.
pub fn judge(
    result: &SolveResult,
    (width, height): (usize, usize),
    hint: (f64, f64),
    radius: f64,
    scales: &RangeInclusive<f64>,
) -> Result<Verdict, Failure> {
    let wcs = &result.wcs;
    let scale = scale(wcs);
    let matched = result.pairs.len();
    if !scales.contains(&scale) || stretch(wcs) > MOST_STRETCH || matched < LEAST_MATCHED {
        return Ok(Verdict::Rejected);
    }
    let middle = ((width as f64 - 1.0) / 2.0, (height as f64 - 1.0) / 2.0);
    let (ra, dec) = result
        .pixel_to_sky(middle.0, middle.1)
        .map_err(|error| Failure::Internal(format!("placing the center of the frame: {error}")))?;
    if separation(hint, (ra, dec)) > radius {
        return Ok(Verdict::Rejected);
    }
    let distance = distance(&result.pairs, middle);
    let residual = wcs.rms_px;
    let most_residual = if distance > NEAR {
        MOST_RESIDUAL_FAR
    } else {
        MOST_RESIDUAL_NEAR
    };
    if residual > most_residual {
        return Ok(Verdict::NoCenter(format!(
            "the {matched} stars that match are {residual:.1} pixels off their places, so the distortion of the optics can move the center of the frame: use the middle of the sensor, or a field flattener"
        )));
    }
    let error = libm::sqrt((1.0 + distance * distance) / matched as f64);
    let bend = residual * distance * distance;
    // Stars on a line have no distance, which is NaN.
    if !(distance <= FARTHEST && error <= MOST_ERROR && bend <= MOST_BEND) {
        return Ok(Verdict::NoCenter(format!(
            "the {matched} stars that match are too far to one side of the frame to place its center: look for clouds, a tree, or a dome in front of the rest"
        )));
    }
    let (rotation_degrees, parity) = orientation(wcs);
    Ok(Verdict::Accepted(Solution {
        ra_degrees: rounded(ra, 7).rem_euclid(360.0),
        dec_degrees: rounded(dec, 7),
        scale: rounded(scale, 6),
        rotation_degrees: rounded(rotation_degrees, 4).rem_euclid(360.0),
        parity,
        matched,
        log_odds: rounded(result.log_odds, 1),
    }))
}

/// How far a pixel is from the middle of the stars, as a multiple of their
/// standard deviation in its direction (the Mahalanobis distance).
fn distance(pairs: &[StarPair], (x, y): (f64, f64)) -> f64 {
    let mean =
        |of: &dyn Fn(&StarPair) -> f64| pairs.iter().map(of).sum::<f64>() / pairs.len() as f64;
    let (mean_x, mean_y) = (mean(&|p| p.px_x), mean(&|p| p.px_y));
    let xx = mean(&|p| (p.px_x - mean_x) * (p.px_x - mean_x));
    let yy = mean(&|p| (p.px_y - mean_y) * (p.px_y - mean_y));
    let xy = mean(&|p| (p.px_x - mean_x) * (p.px_y - mean_y));
    let (dx, dy) = (x - mean_x, y - mean_y);
    let square = (yy * dx * dx - 2.0 * xy * dx * dy + xx * dy * dy) / (xx * yy - xy * xy);
    libm::sqrt(square)
}

fn determinant(wcs: &WcsSolution) -> f64 {
    wcs.cd1_1 * wcs.cd2_2 - wcs.cd1_2 * wcs.cd2_1
}

/// The plate scale in arcseconds per pixel, from the area of a pixel.
fn scale(wcs: &WcsSolution) -> f64 {
    libm::sqrt(determinant(wcs).abs()) * 3600.0
}

/// How far the pixels are from squares: 0 for a square, and 1 for a
/// rectangle that is twice as long as it is wide, or as skewed.
fn stretch(wcs: &WcsSolution) -> f64 {
    let sum = [wcs.cd1_1, wcs.cd1_2, wcs.cd2_1, wcs.cd2_2]
        .iter()
        .map(|term| term * term)
        .sum::<f64>();
    // For the longest and shortest scale a and b, this is (a - b)² / 2ab.
    let square = sum / (2.0 * determinant(wcs).abs()) - 1.0;
    libm::sqrt((2.0 * square).max(0.0))
}

/// The rotation, as astrometry.net computes it in `tan_get_orientation` of
/// `util/sip.c`, and the parity.
fn orientation(wcs: &WcsSolution) -> (f64, Parity) {
    let (parity, sign) = match determinant(wcs) < 0.0 {
        true => (Parity::Positive, -1.0),
        false => (Parity::Negative, 1.0),
    };
    let toward = sign * wcs.cd2_1 - wcs.cd1_2;
    let along = sign * wcs.cd1_1 + wcs.cd2_2;
    (-libm::atan2(toward, along).to_degrees(), parity)
}

fn separation(a: (f64, f64), b: (f64, f64)) -> f64 {
    let [ra, dec, other_ra, other_dec] = [a.0, a.1, b.0, b.1].map(f64::to_radians);
    angular_separation(ra, dec, other_ra, other_dec).to_degrees()
}
