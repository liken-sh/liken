//! The question `solve`: finds where a list of stars points.

use std::ops::RangeInclusive;

use celestial_coords::frames::icrs::ICRSPosition;
use celestial_solver::detect::DetectedStar;
use celestial_solver::error::SolveError;
use celestial_solver::fit_wcs::refine::RefineParams;
use celestial_solver::match_field::MatchParams;
use celestial_solver::metadata::image_metadata::ImageMetadata;
use celestial_solver::solve::{SolveParams, solve_stars};
use celestial_time::julian::JulianDate;
pub use plate_solver_questions::solve::{Answer, Question, Unsolved};
use rayon::prelude::*;

use crate::catalog::Catalog;
use crate::cones;
use crate::detections;
use crate::failure::{Failure, short};
use crate::fits::LONGEST_SIDE;
use crate::solution::{self, LEAST_MATCHED, Verdict};
use crate::stars::Star;

/// The most stars of a question. A longer list is not from `stars`.
pub const MOST_STARS: usize = 10_000;

/// The widest search, in degrees. A wider one doesn't finish within any
/// limit that a person would wait for.
const WIDEST_RADIUS: f64 = 20.0;

/// The largest ratio of the ends of the range of scales. The search takes
/// the middle of the range, and finds a scale within a factor of 2 of it.
const WIDEST_SCALES: f64 = 4.0;

/// The widest frame, corner to corner, in degrees. The solver compares
/// frames with a flat projection of the sky, which a wider one doesn't fit.
const WIDEST_FRAME: f64 = 30.0;

/// How far the center of the frame can be from the center of a cone, as a
/// part of the frame's half diagonal. The time of a cone grows faster than
/// its area, and small cones overlap more, so a middle size is fastest.
const REACH: f64 = 1.5;

/// The most cones of one search. A search of this many already takes hours,
/// and the list of their centers takes memory.
const MOST_CONES: f64 = 100_000.0;

/// How much farther than its reach a cone of catalog stars goes, as a part
/// of the frame's half diagonal. The cone then has every star of a frame
/// whose center is at the end of the reach.
const MARGIN: f64 = 1.2;

/// The answer of a search that ended without a match.
fn unsolved(reason: String) -> Answer {
    Answer::Unsolved(Unsolved {
        reason,
        limit_reached: false,
    })
}

/// A question that was checked.
struct Search {
    stars: Vec<DetectedStar>,
    size: (usize, usize),
    hint: (f64, f64),
    radius: f64,
    scales: RangeInclusive<f64>,
    time: JulianDate,
}

pub fn answer(catalog: &Catalog, question: &Question) -> Result<Answer, Failure> {
    let search = Search::of(question)?;
    let count = search.stars.len();
    if count < LEAST_MATCHED {
        let reason = format!("{count} stars are too few to match, which takes {LEAST_MATCHED}");
        return Ok(unsolved(reason));
    }
    let half_diagonal = search.half_diagonal();
    let cones = cones::around(search.hint, search.radius, REACH * half_diagonal);
    // Each batch is searched in parallel, and the next one starts only when
    // nothing in it matched. So the search still goes from the hint outwards,
    // and the memory is that of one batch.
    let batch = rayon::current_num_threads().div_ceil(2);
    for centers in cones.chunks(batch) {
        let found = centers
            .par_iter()
            .find_map_first(|center| search.cone(catalog, *center).transpose());
        if let Some(found) = found {
            return found;
        }
    }
    Ok(unsolved(format!(
        "no stars of the catalog within {} degrees match the {} stars",
        search.radius,
        question.stars.len()
    )))
}

impl Search {
    fn of(question: &Question) -> Result<Self, Failure> {
        let refused = |why: String| Err(Failure::Refused(why));
        for (name, value, range) in [
            ("raDegrees", question.ra_degrees, 0.0..=360.0),
            ("decDegrees", question.dec_degrees, -90.0..=90.0),
            (
                "radiusDegrees",
                question.radius_degrees,
                0.0..=WIDEST_RADIUS,
            ),
            ("scaleLow", question.scale_low, 0.01..=1000.0),
            (
                "scaleHigh",
                question.scale_high,
                question.scale_low..=question.scale_low * WIDEST_SCALES,
            ),
        ] {
            if !range.contains(&value) {
                let (from, to) = range.into_inner();
                return refused(format!("{name}: {value} is not from {from} to {to}"));
            }
        }
        for (name, value) in [("width", question.width), ("height", question.height)] {
            if !(16..=LONGEST_SIDE).contains(&value) {
                return refused(format!("{name}: {value} is not from 16 to {LONGEST_SIDE}"));
            }
        }
        if question.stars.len() > MOST_STARS {
            let length = question.stars.len();
            return refused(format!(
                "stars: a list of {length} is longer than {MOST_STARS}"
            ));
        }
        let (width, height) = (question.width as f64, question.height as f64);
        for (i, star) in question.stars.iter().enumerate() {
            let inside = (-1.0..=width).contains(&star.x) && (-1.0..=height).contains(&star.y);
            if !inside || !star.flux.is_finite() {
                let Star { x, y, flux } = star;
                return refused(format!(
                    "stars[{i}]: ({x}, {y}) with a flux of {flux} is not a star of a frame of {width} x {height} pixels"
                ));
            }
        }
        let search = Self {
            stars: detections::of(&question.stars),
            size: (question.width, question.height),
            hint: (question.ra_degrees, question.dec_degrees),
            radius: question.radius_degrees,
            scales: question.scale_low..=question.scale_high,
            time: time(&question.time)?,
        };
        let diagonal = 2.0 * search.half_diagonal();
        if diagonal > WIDEST_FRAME {
            let scale = question.scale_high;
            return refused(format!(
                "scaleHigh: at {scale} arcseconds per pixel, the frame is {diagonal:.1} degrees from corner to corner, over {WIDEST_FRAME}"
            ));
        }
        let widest = search.half_diagonal() * REACH * libm::sqrt(MOST_CONES / 1.21);
        if search.radius > widest {
            let radius = search.radius;
            return refused(format!(
                "radiusDegrees: {radius} is over {widest:.3}, the widest search for a frame this small"
            ));
        }
        Ok(search)
    }

    /// Half the diagonal of the frame at the largest scale, in degrees.
    fn half_diagonal(&self) -> f64 {
        let (width, height) = self.size;
        libm::hypot(width as f64, height as f64) / 2.0 * self.scales.end() / 3600.0
    }

    /// Matches the stars against the catalog's stars around one center.
    /// Returns nothing when the search has to go on.
    fn cone(&self, catalog: &Catalog, center: (f64, f64)) -> Result<Option<Answer>, Failure> {
        let internal = |error: &dyn std::fmt::Display| Failure::Internal(error.to_string());
        let metadata = ImageMetadata {
            hint: ICRSPosition::from_degrees(center.0, center.1).map_err(|e| internal(&e))?,
            scale_arcsec: libm::sqrt(self.scales.start() * self.scales.end()),
            epoch: self.time,
            focal_mm: None,
            pixel_um: None,
        };
        let params = SolveParams {
            matching: MatchParams {
                search_radius_deg: Some((REACH + MARGIN) * self.half_diagonal()),
                ..MatchParams::default()
            },
            refine: RefineParams {
                tolerance_px: detections::CLOSEST,
                ..RefineParams::default()
            },
            // A polynomial for the distortion has a value only between the
            // stars that it was fitted to. When the stars are in one part of
            // the frame, it puts the center of the frame anywhere. The odds
            // don't notice, because they are those of the fit without it.
            sip_order: None,
            // `solution::judge` compares the center with the hint, which is
            // not the center of this cone.
            max_center_offset_fov: f64::INFINITY,
            ..SolveParams::default()
        };
        let result = match solve_stars(&self.stars, self.size, catalog, &metadata, &params) {
            Ok(result) => result,
            Err(SolveError::NoMatch { .. } | SolveError::FitFailed { .. }) => return Ok(None),
            Err(error) => return Err(internal(&error)),
        };
        let verdict = solution::judge(&result, self.size, self.hint, self.radius, &self.scales)?;
        Ok(match verdict {
            Verdict::Accepted(solution) => Some(Answer::Solved(solution)),
            Verdict::Rejected => None,
            // The match is real, so no other place has a better one.
            Verdict::NoCenter(reason) => Some(unsolved(reason)),
        })
    }
}

/// Reads an RFC 3339 time. UTC starts in 1960, and the solver moves no
/// star to a time before it.
fn time(text: &str) -> Result<JulianDate, Failure> {
    let refused = |why: &str| Failure::Refused(format!("time: {:?} {why}", short(text)));
    let time: jiff::Timestamp = text
        .parse()
        .map_err(|_| refused("is not an RFC 3339 time"))?;
    let days = time.as_second() as f64 / 86400.0;
    // The Unix epoch is the Julian date 2440587.5.
    if !(-3653.0..=47_482.0).contains(&days) {
        return Err(refused("is not from 1960 to 2099"));
    }
    Ok(JulianDate::new(2_440_587.5, days))
}
