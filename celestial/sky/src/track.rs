//! The path of a body through a day.
//!
//! A sighting sums the series of the Earth and of the body, which have
//! thousands of terms, and sums the body's again for each pass of the light
//! time. It also needs the precession and nutation of its moment. A night
//! looks at the sun and the moon at hundreds of moments, so a track sees the
//! body once an hour and interpolates.

use std::cell::RefCell;
use std::collections::HashMap;

use celestial_core::location::Location;
use celestial_core::matrix::Vector3;

use crate::bodies::{self, Body};
use crate::instant::Instant;
use crate::observer::Observer;
use crate::orientation::Orientation;
use crate::site::Frame;
use crate::sky::Failure;

const HOUR: i64 = 3600;

/// The interpolation takes the sightings of three hours before a moment
/// and three hours after it. The fastest term is the moon's parallax,
/// which goes around once a day with an amplitude of a degree. Over six
/// points an hour apart, its interpolation error is under 0.01 arcseconds.
const POINTS: i64 = 6;

pub struct Track<'a> {
    body: Body,
    site: &'a Location,
    earth: &'a Orientation,
    /// The direction of the body at each whole hour of Unix time that a
    /// moment needed so far. The hours don't depend on the time of the
    /// question, so two questions about one night get the same crossings.
    sightings: RefCell<HashMap<i64, Vector3>>,
}

impl<'a> Track<'a> {
    pub fn new(body: Body, site: &'a Location, earth: &'a Orientation) -> Self {
        Self {
            body,
            site,
            earth,
            sightings: RefCell::default(),
        }
    }

    /// The body's altitude at a second of Unix time, in degrees.
    pub fn altitude(&self, seconds: i64) -> Result<f64, Failure> {
        Ok(self.frame(seconds)?.altitude(&self.toward(seconds)?))
    }

    /// How far the body is past the meridian, in degrees from -180 to 180.
    pub fn hour_angle(&self, seconds: i64) -> Result<f64, Failure> {
        let toward = self.toward(seconds)?;
        Ok(self.frame(seconds)?.hour_angle(&toward, self.site))
    }

    fn frame(&self, seconds: i64) -> Result<Frame, Failure> {
        let when = Instant::from_seconds(seconds);
        Frame::new(self.site, when.tt()?, &self.earth.at(when)?)
    }

    /// Lagrange's interpolation of the direction. The result is not quite
    /// a unit vector, and an altitude doesn't depend on its length.
    fn toward(&self, seconds: i64) -> Result<Vector3, Failure> {
        let first = seconds.div_euclid(HOUR) - (POINTS / 2 - 1);
        let at = seconds as f64 / HOUR as f64 - first as f64;
        let mut toward = Vector3::zeros();
        for i in 0..POINTS {
            let weight: f64 = (0..POINTS)
                .filter(|j| *j != i)
                .map(|j| (at - j as f64) / (i - j) as f64)
                .product();
            toward = toward + self.sighting(first + i)? * weight;
        }
        Ok(toward)
    }

    fn sighting(&self, hour: i64) -> Result<Vector3, Failure> {
        if let Some(seen) = self.sightings.borrow().get(&hour) {
            return Ok(*seen);
        }
        let observer = Observer::new(self.site, Instant::from_seconds(hour * HOUR), self.earth)?;
        let toward = bodies::see(self.body, &observer)?.toward;
        self.sightings.borrow_mut().insert(hour, toward);
        Ok(toward)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // The interpolation error of the moon, whose parallax is the largest.
    #[test]
    fn a_track_agrees_with_a_sighting_between_the_hours() {
        let site = Location::from_degrees(0.0, 37.0, 1800.0).unwrap();
        let earth = Orientation::bundled().unwrap();
        let start = crate::instant::parse("2026-12-22T00:00:00Z")
            .unwrap()
            .seconds;
        let track = Track::new(Body::Moon, &site, &earth);
        for seconds in (start..start + 86_400).step_by(4_567) {
            let observer = Observer::new(&site, Instant::from_seconds(seconds), &earth).unwrap();
            let seen = bodies::see(Body::Moon, &observer).unwrap().toward;
            let error =
                (track.altitude(seconds).unwrap() - observer.frame.altitude(&seen)) * 3600.0;
            assert!(error.abs() < 0.01, "{error} arcseconds at {seconds}");
        }
    }
}
