//! A place on the Earth, and the directions that a person there calls up,
//! north, and east.

use celestial_coords::eop::record::EopParameters;
use celestial_coords::frames::topocentric::TopocentricPosition;
use celestial_core::location::Location;
use celestial_core::matrix::Vector3;
use celestial_time::scales::tt::TT;

use crate::sky::Failure;

/// The directions up, north, and east at a site at one moment, as unit
/// vectors on the axes of the CIRS, the frame of the Earth's equator that
/// doesn't turn with the Earth. The Earth's rotation is all in these
/// vectors, so a star's own direction stays the same through a night, and
/// one frame serves every target of a question.
pub struct Frame {
    up: Vector3,
    north: Vector3,
    east: Vector3,
}

impl Frame {
    pub fn new(site: &Location, tt: TT, orientation: &EopParameters) -> Result<Self, Failure> {
        let toward = |azimuth, altitude| -> Result<Vector3, Failure> {
            let horizontal = TopocentricPosition::from_degrees(azimuth, altitude, *site, tt)?;
            Ok(horizontal.to_cirs(orientation)?.unit_vector())
        };
        Ok(Self {
            up: toward(0.0, 90.0)?,
            north: toward(0.0, 0.0)?,
            east: toward(90.0, 0.0)?,
        })
    }

    /// The altitude of a direction above the mathematical horizon, in
    /// degrees, with no refraction.
    pub fn altitude(&self, toward: &Vector3) -> f64 {
        let across = libm::hypot(toward.dot(&self.north), toward.dot(&self.east));
        libm::atan2(toward.dot(&self.up), across).to_degrees()
    }

    /// The azimuth of a direction, in degrees from north through east.
    pub fn azimuth(&self, toward: &Vector3) -> f64 {
        libm::atan2(toward.dot(&self.east), toward.dot(&self.north))
            .to_degrees()
            .rem_euclid(360.0)
    }

    /// How far a direction is past the site's meridian, in degrees from
    /// -180 to 180, positive to the west.
    pub fn hour_angle(&self, toward: &Vector3, site: &Location) -> f64 {
        let (sin, cos) = libm::sincos(site.latitude_degrees().to_radians());
        let meridian = toward.dot(&self.up) * cos - toward.dot(&self.north) * sin;
        libm::atan2(-toward.dot(&self.east), meridian).to_degrees()
    }
}
