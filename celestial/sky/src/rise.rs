//! When targets rise and set against a horizon.

use celestial_coords::frames::icrs::ICRSPosition;
use celestial_core::location::Location;
use celestial_core::matrix::Vector3;

use crate::crossing::{self, Passage};
use crate::horizon::Horizon;
use crate::instant::Instant;
use crate::observer::Observer;
use crate::orientation::Orientation;
use crate::site::Frame;
use crate::sky::Failure;

/// The most targets of a question, and its longest span. A star passes the
/// same way every 23 hours and 56 minutes, so a day shows whether it rises
/// at all.
pub const MOST_POSITIONS: usize = 1000;
pub const LONGEST_SPAN_HOURS: f64 = 48.0;

/// The time between two looks at a target. A target that passes behind a
/// tree for less than a minute, or shows between two trees for less, can
/// go unseen. The sky turns by a quarter of a degree in a minute.
const STEP: usize = 60;

/// Finds the passage of each target from `from` to `to`, in seconds of
/// Unix time.
///
/// Each target's direction is computed once, at the start. The Earth's
/// orbit and the precession change it by less than an arcsecond a day,
/// which the sky turns through in a fifteenth of a second.
pub fn passages(
    targets: &[ICRSPosition],
    site: &Location,
    horizon: &Horizon,
    (from, to): (i64, i64),
    earth: &Orientation,
) -> Result<Vec<Passage>, Failure> {
    let observer = Observer::new(site, Instant::from_seconds(from), earth)?;
    let frame = |seconds| -> Result<Frame, Failure> {
        let when = Instant::from_seconds(seconds);
        Frame::new(site, when.tt()?, &earth.at(when)?)
    };
    // Every target needs the same frames, one for each look.
    let looks: Vec<i64> = crossing::looks(from, to, STEP).collect();
    let frames: Vec<Frame> = looks
        .iter()
        .map(|look| frame(*look))
        .collect::<Result<_, _>>()?;
    let clears = |frame: &Frame, toward: &Vector3| {
        frame.altitude(toward) > horizon.altitude(frame.azimuth(toward))
    };
    let passage = |target: &ICRSPosition| {
        let toward = observer.apparent(target)?;
        crossing::passage(looks.iter().copied(), |seconds| {
            Ok(match looks.binary_search(&seconds) {
                Ok(look) => clears(&frames[look], &toward),
                Err(_) => clears(&frame(seconds)?, &toward),
            })
        })
    };
    targets.iter().map(passage).collect()
}
