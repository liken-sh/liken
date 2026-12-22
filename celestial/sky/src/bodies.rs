//! The sun, the moon, and the planets: where a site sees them.

use celestial_coords::aberration::remove_light_deflection;
use celestial_coords::frames::icrs::ICRSPosition;
use celestial_core::constants::SPEED_OF_LIGHT_AU_PER_DAY;
use celestial_core::matrix::Vector3;
use celestial_ephemeris::earth::Vsop2013Earth;
use celestial_ephemeris::moon::ElpMpp02Moon;
use celestial_ephemeris::planets::{
    Vsop2013Jupiter, Vsop2013Mars, Vsop2013Mercury, Vsop2013Neptune, Vsop2013Pluto, Vsop2013Saturn,
    Vsop2013Uranus, Vsop2013Venus,
};
use celestial_time::scales::conversions::tt_tdb::ToTDB;
use celestial_time::scales::tdb::TDB;

use crate::observer::Observer;
use crate::sky::Failure;

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Body {
    Sun,
    Moon,
    Mercury,
    Venus,
    Mars,
    Jupiter,
    Saturn,
    Uranus,
    Neptune,
    Pluto,
}

/// Each body with its IAU name, as a question gives it.
pub const NAMES: [(&str, Body); 10] = [
    ("sun", Body::Sun),
    ("moon", Body::Moon),
    ("mercury", Body::Mercury),
    ("venus", Body::Venus),
    ("mars", Body::Mars),
    ("jupiter", Body::Jupiter),
    ("saturn", Body::Saturn),
    ("uranus", Body::Uranus),
    ("neptune", Body::Neptune),
    ("pluto", Body::Pluto),
];

impl Body {
    pub fn named(name: &str) -> Option<Self> {
        NAMES
            .iter()
            .find(|(known, _)| *known == name)
            .map(|(_, body)| *body)
    }

    /// The position of the body's center relative to the sun's, in au on
    /// the axes of the ICRS.
    fn heliocentric(self, at: &TDB) -> Result<Vector3, Failure> {
        Ok(match self {
            Self::Sun => Vector3::zeros(),
            Self::Moon => {
                let moon = ElpMpp02Moon::new().geocentric_position(at)?;
                Vsop2013Earth::new().heliocentric_position(at)? + moon
            }
            Self::Mercury => Vsop2013Mercury.heliocentric_position(at)?,
            Self::Venus => Vsop2013Venus.heliocentric_position(at)?,
            Self::Mars => Vsop2013Mars.heliocentric_position(at)?,
            Self::Jupiter => Vsop2013Jupiter.heliocentric_position(at)?,
            Self::Saturn => Vsop2013Saturn.heliocentric_position(at)?,
            Self::Uranus => Vsop2013Uranus.heliocentric_position(at)?,
            Self::Neptune => Vsop2013Neptune.heliocentric_position(at)?,
            Self::Pluto => Vsop2013Pluto.heliocentric_position(at)?,
        })
    }
}

/// A body as a site sees it: its direction on the axes of the CIRS, and
/// its distance from the site in au.
pub struct Sighting {
    pub toward: Vector3,
    pub distance_au: f64,
}

/// Sees a body from a site.
///
/// The site's own position comes out of the vector first, so the
/// aberration acts on the direction that the site sees. The parallax that
/// this gives is up to a degree for the moon. The light time is from the
/// site too, which moves the moon by up to 0.36 arcseconds.
pub fn see(body: Body, from: &Observer) -> Result<Sighting, Failure> {
    let now = from.tt.to_tdb_greenwich()?;
    let sun_to_site = Vsop2013Earth::new().heliocentric_position(&now)? + from.geocentric_position;
    let mut offset = body.heliocentric(&now)? - sun_to_site;
    // The light time of the second pass is right to the movement of the
    // body during the first one's error, far less than a meter.
    for _ in 0..2 {
        let then = now.add_days(-offset.magnitude() / SPEED_OF_LIGHT_AU_PER_DAY);
        offset = body.heliocentric(&then)? - sun_to_site;
    }
    let distance_au = offset.magnitude();
    let mut direction = offset / distance_au;
    // The crate bends the light of everything as it bends a star's, which
    // passes the sun. The light of a body on this side of the sun doesn't,
    // and near a new moon the difference is up to 0.2 arcseconds. So this
    // takes the bending out before the crate puts it in.
    if (offset + sun_to_site).dot(&sun_to_site) > 0.0 {
        let astrom = &from.astrom;
        direction = remove_light_deflection(
            direction,
            astrom.sun_to_observer(),
            astrom.sun_distance_au(),
        )?;
    }
    Ok(Sighting {
        toward: from.apparent(&ICRSPosition::from_unit_vector(direction)?)?,
        distance_au,
    })
}

/// How much of the moon is lit, as seen from the Earth's center.
pub struct Phase {
    /// The part of the disk that is lit, from 0 to 1.
    pub illuminated: f64,
    /// Whether the lit part is growing.
    pub waxing: bool,
}

pub fn phase(at: &Observer) -> Result<Phase, Failure> {
    let now = at.tt.to_tdb_greenwich()?;
    let moon = ElpMpp02Moon::new().geocentric_position(&now)?;
    let sun = Vsop2013Earth::new().heliocentric_position(&now)? * -1.0;
    let to_sun = sun - moon;
    let cosine = -moon.dot(&to_sun) / (moon.magnitude() * to_sun.magnitude());
    // The moon is east of the sun on the ecliptic from a new moon to a full
    // one. The ecliptic's pole in the ICRS is tilted from the z axis toward
    // -y by the obliquity.
    let (sin, cos) = libm::sincos(23.44_f64.to_radians());
    let across = sun.cross(&moon);
    Ok(Phase {
        illuminated: (1.0 + cosine) / 2.0,
        waxing: across.z * cos - across.y * sin > 0.0,
    })
}
