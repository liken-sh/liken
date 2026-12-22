//! What a site sees at one moment: the place of a star or a body in the
//! equator and equinox of the date, and its altitude and azimuth.

use celestial_coords::astrom::Astrom;
use celestial_coords::frames::icrs::ICRSPosition;
use celestial_core::cio::CioSolution;
use celestial_core::location::Location;
use celestial_core::matrix::Vector3;
use celestial_core::nutation::NutationIAU2006A;
use celestial_core::precession::PrecessionIAU2006;
use celestial_core::utils::jd_to_centuries;
use celestial_time::scales::tt::TT;
use serde::Serialize;

use crate::instant::Instant;
use crate::orientation::Orientation;
use crate::site::Frame;
use crate::sky::Failure;

/// Where something is in the sky of a site.
#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Place {
    pub ra_of_date_degrees: f64,
    pub dec_of_date_degrees: f64,
    pub altitude_degrees: f64,
    pub azimuth_degrees: f64,
}

pub struct Observer {
    pub tt: TT,
    pub frame: Frame,
    /// The Earth's motion and orientation, for the aberration and the
    /// light deflection that the site sees.
    pub astrom: Astrom,
    /// From the Earth's center to the site, in au on the axes of the ICRS.
    pub geocentric_position: Vector3,
}

impl Observer {
    pub fn new(site: &Location, when: Instant, earth: &Orientation) -> Result<Self, Failure> {
        let tt = when.tt()?;
        let orientation = earth.at(when)?;
        let astrom = Astrom::for_site(&tt, &orientation, site)?;
        let center = Astrom::with_eop(&tt, &orientation)?;
        Ok(Self {
            tt,
            frame: Frame::new(site, tt, &orientation)?,
            geocentric_position: astrom.barycentric_position() - center.barycentric_position(),
            astrom,
        })
    }

    /// The direction on the axes of the CIRS in which the site sees
    /// something whose direction on the axes of the ICRS is `icrs`.
    ///
    /// A distance set on an `ICRSPosition` is a distance from the solar
    /// system's barycenter, and the crate then adds the annual parallax of
    /// a star. So this direction has none, also for a body.
    pub fn apparent(&self, icrs: &ICRSPosition) -> Result<Vector3, Failure> {
        Ok(self.astrom.icrs_to_cirs(icrs)?.unit_vector())
    }

    /// The place of a direction that [`Self::apparent`] returned.
    pub fn place(&self, toward: &Vector3) -> Result<Place, Failure> {
        let ra = libm::atan2(toward.y, toward.x) - equation_of_the_origins(&self.tt)?;
        let dec = libm::atan2(toward.z, libm::hypot(toward.x, toward.y));
        Ok(Place {
            ra_of_date_degrees: around(ra.to_degrees()),
            dec_of_date_degrees: rounded(dec.to_degrees()),
            altitude_degrees: rounded(self.frame.altitude(toward)),
            azimuth_degrees: around(self.frame.azimuth(toward)),
        })
    }
}

/// The angle between the origin of right ascension in the CIRS and the
/// equinox of the date, in radians. ERFA computes it the same way in
/// eraEo06a.
fn equation_of_the_origins(tt: &TT) -> Result<f64, Failure> {
    let date = tt.to_julian_date();
    let centuries = jd_to_centuries(date.jd1(), date.jd2());
    let nutation = NutationIAU2006A::new().compute(date.jd1(), date.jd2())?;
    let matrix = PrecessionIAU2006::new().npb_matrix_iau2006a(
        centuries,
        nutation.delta_psi,
        nutation.delta_eps,
    )?;
    Ok(CioSolution::calculate(&matrix, centuries)?.equation_of_origins)
}

/// Rounds an angle in degrees to seven decimals, 0.4 milliarcseconds. That
/// is well below the error of any answer, and it keeps an answer readable.
pub fn rounded(degrees: f64) -> f64 {
    libm::round(degrees * 1e7) / 1e7
}

/// Rounds an angle that goes around, and keeps it from 0 up to 360.
fn around(degrees: f64) -> f64 {
    rounded(degrees.rem_euclid(360.0)).rem_euclid(360.0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_angle_that_rounds_to_a_whole_turn_is_zero() {
        assert_eq!(around(359.999_999_99), 0.0);
        assert_eq!(around(-0.25), 359.75);
    }
}
