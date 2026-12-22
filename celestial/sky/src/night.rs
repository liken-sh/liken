//! The night at a site: when the sun crosses each twilight's limit, and
//! when the moon is up.
//!
//! A day here goes from one noon to the next, and its night is around the
//! midnight between them. Noon and midnight are the moments the sun crosses
//! the site's meridian, so each comes about 24 hours apart at every
//! latitude, also where the sun doesn't rise or set.
//!
//! The sun's altitude at midnight decides whether a night reaches a limit,
//! and not its lowest altitude. Close to a pole, the season moves the sun
//! more in a day than the Earth's rotation does, so the sun can be lowest
//! at a noon.

use celestial_core::location::Location;

use crate::bodies::Body;
use crate::crossing::{self, Passage};
use crate::instant::DAY;
use crate::orientation::Orientation;
use crate::sky::Failure;
use crate::track::Track;

/// The time between two looks at the sun or the moon, in seconds. A body
/// that is up for less than this can go unseen.
const STEP: usize = 300;

/// The altitudes of the sun's center, in degrees, at which the day and the
/// twilights end: the horizon, and the civil, nautical, and astronomical
/// twilights.
///
/// An almanac's sunrise is when the upper edge of the sun is on the horizon
/// in a standard refraction. That is 34 arcminutes of refraction and 16 of
/// the sun's radius, which makes 0.833 degrees. dawn.go in
/// observatory-operator has the same number.
pub const LIMITS: [f64; 4] = [-0.833, -6.0, -12.0, -18.0];

/// When the sun is under one of the [`LIMITS`] around a midnight.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Under {
    /// Whether the sun is below the limit at midnight. When it isn't, it
    /// neither sets nor rises.
    pub at_midnight: bool,
    /// The first second below the limit, the last time before midnight.
    /// None when the sun is below from the noon before.
    pub sets: Option<i64>,
    /// The first second back at the limit after midnight. None when the sun
    /// is below up to the noon after.
    pub rises: Option<i64>,
}

pub struct Night {
    pub noon_before: i64,
    pub midnight: i64,
    pub noon_after: i64,
    /// Sunset and sunrise, or a noon where the sun is down at that noon.
    /// Both are midnight when the sun is up at midnight.
    pub start: i64,
    pub end: i64,
    pub lowest: i64,
    pub lowest_altitude: f64,
    /// One for each of the [`LIMITS`].
    pub sun: [Under; 4],
}

/// The night that contains a moment, or the next one when the sun is up.
/// So a moment in the morning's twilight is in the night that ends, and a
/// moment at sunrise or later gets the night of the coming evening. Without
/// a sunrise, the next night's turn comes at the noon after.
pub fn night(seconds: i64, sun: &Track, site: &Location) -> Result<Night, Failure> {
    let day = day_of(seconds, sun, site)?;
    let night = night_of(day, sun, site)?;
    if seconds < night.sun[0].rises.unwrap_or(night.noon_after) {
        return Ok(night);
    }
    night_of(day + 1, sun, site)
}

/// When the moon is up between the start and the end of a night.
pub fn moon(night: &Night, site: &Location, earth: &Orientation) -> Result<Passage, Failure> {
    let moon = Track::new(Body::Moon, site, earth);
    crossing::passage(crossing::looks(night.start, night.end, STEP), |seconds| {
        Ok(moon.altitude(seconds)? > 0.0)
    })
}

/// The number of the day that contains a moment. The clock's noon at the
/// site's longitude is within 17 minutes of the sun's, so the day by the
/// clock is the right one or next to it.
fn day_of(seconds: i64, sun: &Track, site: &Location) -> Result<i64, Failure> {
    let day = (seconds - clock_noon(0, site)).div_euclid(DAY);
    if seconds < noon(day, sun, site)? {
        return Ok(day - 1);
    }
    if seconds >= noon(day + 1, sun, site)? {
        return Ok(day + 1);
    }
    Ok(day)
}

/// Noon by a clock that keeps the site's mean solar time.
fn clock_noon(day: i64, site: &Location) -> i64 {
    day * DAY + DAY / 2 - (site.longitude_degrees() * 240.0) as i64
}

/// The second at which the sun crosses the meridian. It is computed from
/// the number of the day alone, so every question about a day has the same
/// noon.
fn noon(day: i64, sun: &Track, site: &Location) -> Result<i64, Failure> {
    crosses_meridian(clock_noon(day, site), 0.0, sun)
}

/// The second at which the sun crosses the other half of the meridian, in
/// the night after a day's noon.
fn midnight(day: i64, sun: &Track, site: &Location) -> Result<i64, Failure> {
    crosses_meridian(clock_noon(day, site) + DAY / 2, 180.0, sun)
}

/// The second near a clock's time at which the sun has an hour angle, in
/// degrees.
fn crosses_meridian(clock: i64, angle: f64, sun: &Track) -> Result<i64, Failure> {
    let mut seconds = clock;
    // The first step leaves the change of the equation of time in 17
    // minutes, less than a second. The second step takes that out.
    for _ in 0..2 {
        let past = libm::remainder(sun.hour_angle(seconds)? - angle, 360.0);
        seconds -= libm::round(past * 240.0) as i64;
    }
    Ok(seconds)
}

fn night_of(day: i64, sun: &Track, site: &Location) -> Result<Night, Failure> {
    let noon_before = noon(day, sun, site)?;
    let midnight = midnight(day, sun, site)?;
    let noon_after = noon(day + 1, sun, site)?;
    let look = |seconds| Ok((seconds, sun.altitude(seconds)?));
    let look_from = |from, to| {
        let looks = crossing::looks(from, to, STEP).map(look);
        looks.collect::<Result<Vec<(i64, f64)>, Failure>>()
    };
    // Midnight is the last look of the evening and the first one of the
    // morning, so a sun that is under a limit for less than a step still
    // crosses it on both sides.
    let evening = look_from(noon_before, midnight)?;
    let morning = look_from(midnight, noon_after)?;
    let altitude_at_midnight = sun.altitude(midnight)?;

    let under = |limit: f64| -> Result<Under, Failure> {
        if altitude_at_midnight >= limit {
            return Ok(Under {
                at_midnight: false,
                sets: None,
                rises: None,
            });
        }
        let up = |seconds| Ok(sun.altitude(seconds)? >= limit);
        let is_up = |(_, altitude): &(i64, f64)| *altitude >= limit;
        let sets = evening
            .iter()
            .rposition(is_up)
            .map(|i| crossing::between(evening[i].0, evening[i + 1].0, false, up))
            .transpose()?;
        let rises = morning
            .iter()
            .position(is_up)
            .map(|i| crossing::between(morning[i - 1].0, morning[i].0, true, up))
            .transpose()?;
        Ok(Under {
            at_midnight: true,
            sets,
            rises,
        })
    };
    let [horizon, civil, nautical, astronomical] = LIMITS;
    let horizon = under(horizon)?;
    let (start, end) = if horizon.at_midnight {
        (
            horizon.sets.unwrap_or(noon_before),
            horizon.rises.unwrap_or(noon_after),
        )
    } else {
        (midnight, midnight)
    };
    let (lowest, lowest_altitude) = lowest(&[&evening, &morning[1..]].concat(), sun)?;
    Ok(Night {
        noon_before,
        midnight,
        noon_after,
        start,
        end,
        lowest,
        lowest_altitude,
        sun: [
            horizon,
            under(civil)?,
            under(nautical)?,
            under(astronomical)?,
        ],
    })
}

/// The second at which the sun is lowest, and its altitude then: a search
/// by thirds of the steps on both sides of the lowest look. Near a pole
/// the sun can be lowest at one of the noons.
fn lowest(looks: &[(i64, f64)], sun: &Track) -> Result<(i64, f64), Failure> {
    let (at, _) = looks
        .iter()
        .enumerate()
        .min_by(|(_, a), (_, b)| a.1.total_cmp(&b.1))
        .ok_or_else(|| Failure::Internal("a night has no looks at the sun".into()))?;
    let mut from = looks[at.saturating_sub(1)].0;
    let mut to = looks[(at + 1).min(looks.len() - 1)].0;
    while to - from > 2 {
        let third = (to - from) / 3;
        if sun.altitude(from + third)? <= sun.altitude(to - third)? {
            to -= third;
        } else {
            from += third;
        }
    }
    let mut best = (from, sun.altitude(from)?);
    for seconds in from + 1..=to {
        let altitude = sun.altitude(seconds)?;
        if altitude < best.1 {
            best = (seconds, altitude);
        }
    }
    Ok(best)
}
