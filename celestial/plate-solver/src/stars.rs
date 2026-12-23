//! The question `stars`: finds the stars of a frame, and measures their
//! width.

use std::io::ErrorKind;
use std::path::Path;
use std::sync::atomic::{AtomicUsize, Ordering};

use celestial_solver::detect::{DetectedStar, DetectionParams, find_bright_stars};
use celestial_solver::error::SolveError;
use rayon::prelude::*;
use serde::{Deserialize, Serialize};

use crate::center::center;
use crate::failure::{Failure, short};
use crate::fits::{Image, Window};
use crate::frames;
use crate::pixels::Pixels;
use crate::rounding::{rounded, significant};
use crate::saturation;
use crate::width::{self, REACH, Width};

/// The most stars of an answer, the brightest ones. A solve reads the
/// brightest few hundred, and a frame of the Milky Way can have 100,000.
pub const MOST_STARS: usize = 5000;

/// The side of a tile, in pixels, without its margin. `celestial-solver`
/// needs several times the memory of the pixels that it searches. So this
/// searches a few tiles at a time, and the memory is the same for every
/// frame. The noise is also measured in each tile, so a bright nebula hides
/// only the faint stars near it.
const TILE: usize = 1024;

/// How many tiles are searched in parallel, each with its own memory.
const TILES_AT_ONCE: usize = 4;

/// How many stars the median width is of: the ones with the most signal,
/// because the width of a faint star is mostly noise.
const MOST_WIDTHS: usize = 500;

#[derive(Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Question {
    /// The path of the frame, relative to the directory of the frames.
    pub frame: String,
}

/// Where a star is, in pixels. The center of the first pixel of the file
/// is (0, 0), x is along `NAXIS1`, and y is along `NAXIS2`.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Star {
    pub x: f64,
    pub y: f64,
    /// The sum, above the background, of the pixels that stand out from it,
    /// in the units of the frame. It leaves out the faint edge of the star,
    /// so it puts stars in order of brightness and measures none.
    pub flux: f64,
}

#[derive(Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Answer {
    /// The size of the frame, in pixels.
    pub width: usize,
    pub height: usize,
    /// How many stars the frame has, which can be more than `stars` lists.
    pub found: usize,
    /// The brightest stars, brightest first.
    pub stars: Vec<Star>,
    /// The median full width at half maximum of the stars, in pixels, and
    /// null when no star has a width. The width of a star out of focus
    /// includes its dark center.
    #[serde(rename = "medianFWHM")]
    pub median_fwhm: Option<f64>,
}

/// Finds the stars of the frame that the question names.
pub fn answer(directory: &Path, question: &Question) -> Result<Answer, Failure> {
    let image = frames::open(directory, &question.frame)?;
    let frame = short(&question.frame);
    let found = find(&image).map_err(|error| match error {
        // The file had its whole length when it was opened. A program that
        // writes it again cut it since then.
        Error::Read(error) if error.kind() == ErrorKind::UnexpectedEof => {
            Failure::Unfinished(format!("frame: {frame:?}: the file became shorter"))
        }
        Error::Read(error) => Failure::Internal(format!("reading {frame:?}: {error}")),
        Error::Find(error) => Failure::Refused(format!("frame: {frame:?}: {error}")),
    })?;
    let stars = found.stars.iter().take(MOST_STARS).map(|star| Star {
        x: rounded(star.x, 3),
        y: rounded(star.y, 3),
        flux: significant(star.flux, 6),
    });
    Ok(Answer {
        width: image.width,
        height: image.height,
        found: found.stars.len(),
        stars: stars.collect(),
        median_fwhm: found.median_fwhm.map(|fwhm| rounded(fwhm, 3)),
    })
}

#[derive(Debug)]
enum Error {
    Read(std::io::Error),
    Find(SolveError),
}

struct Found {
    /// Brightest first.
    stars: Vec<DetectedStar>,
    median_fwhm: Option<f64>,
}

/// A star, and its width when it has one.
type Measured = (DetectedStar, Option<Width>);

fn find(image: &Image) -> Result<Found, Error> {
    let settings = settings(saturation::level(image).map_err(Error::Read)?);
    let tiles: Vec<Window> = (0..image.height)
        .step_by(TILE)
        .flat_map(|top| (0..image.width).step_by(TILE).map(move |left| (left, top)))
        .map(|(left, top)| Window {
            left,
            top,
            right: (left + TILE).min(image.width),
            bottom: (top + TILE).min(image.height),
        })
        .collect();
    let next = AtomicUsize::new(0);
    let searched: Result<Vec<_>, Error> = (0..TILES_AT_ONCE)
        .into_par_iter()
        .map(|_| {
            let mut found = Vec::new();
            let mut values = Vec::new();
            loop {
                let at = next.fetch_add(1, Ordering::Relaxed);
                let Some(tile) = tiles.get(at) else {
                    return Ok(found);
                };
                found.push((at, search(image, *tile, &settings, &mut values)?));
            }
        })
        .collect();
    // The order of the tiles decides between stars with the same signal.
    let mut found: Vec<_> = searched?.into_iter().flatten().collect();
    found.sort_by_key(|(at, _)| *at);
    let mut measured: Vec<Measured> = found.into_iter().flat_map(|(_, stars)| stars).collect();
    measured.sort_by(|a, b| b.0.snr.total_cmp(&a.0.snr));
    let widths = measured.iter().filter_map(|(_, width)| *width);
    let widths = widths.map(Width::pixels);
    let median_fwhm = width::median(widths.take(MOST_WIDTHS).collect());
    let mut stars: Vec<DetectedStar> = measured.into_iter().map(|(star, _)| star).collect();
    stars.sort_by(|a, b| b.flux.total_cmp(&a.flux));
    Ok(Found { stars, median_fwhm })
}

/// Finds the stars of a tile.
fn search(
    image: &Image,
    tile: Window,
    settings: &DetectionParams,
    values: &mut Vec<f32>,
) -> Result<Vec<Measured>, Error> {
    let window = Window {
        left: tile.left.saturating_sub(REACH),
        top: tile.top.saturating_sub(REACH),
        right: (tile.right + REACH).min(image.width),
        bottom: (tile.bottom + REACH).min(image.height),
    };
    image.read(window, values).map_err(Error::Read)?;
    let stars = match find_bright_stars(values, window.width(), window.height(), settings) {
        Ok(stars) => stars,
        // A part of the frame with no data has no stars.
        Err(SolveError::NoFinitePixels) => return Ok(Vec::new()),
        Err(error) => return Err(Error::Find(error)),
    };
    let pixels = Pixels {
        values,
        width: window.width(),
    };
    let noise = pixels.noise();
    let mut measured = Vec::new();
    for mut star in stars {
        let mut width = None;
        if !star.saturated {
            width = width::measure(&pixels, (star.x, star.y), star.background, noise);
        }
        // The detection of a star out of focus can be a piece of its ring, so
        // nothing says where the center is.
        if let Some(Width::Focused(fwhm)) = width {
            (star.x, star.y) = center(&pixels, (star.x, star.y), star.background, fwhm);
            width = width::measure(&pixels, (star.x, star.y), star.background, noise);
        }
        star.x += window.left as f64;
        star.y += window.top as f64;
        // Two tiles find a star in the margin between them. The tile that
        // contains its center keeps it.
        let (column, row) = (star.x as usize, star.y as usize);
        if (tile.left..tile.right).contains(&column) && (tile.top..tile.bottom).contains(&row) {
            measured.push((star, width));
        }
    }
    Ok(measured)
}

fn settings(saturation: f64) -> DetectionParams {
    DetectionParams {
        // The default drops a star within 20 pixels of a brighter one, and a
        // star whose light overlaps a neighbor's. Both leave too few stars in
        // the Milky Way: with the defaults, survey plates of M27, the Veil,
        // and Cassiopeia don't solve.
        min_spacing: 5.0,
        allow_clustered: true,
        saturation_adu: Some(saturation),
        ..DetectionParams::default()
    }
}
