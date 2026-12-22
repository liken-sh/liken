//! The orientation of the Earth: how far its rotation (UT1) is from UTC,
//! and where its pole is. It comes from observations, and from forecasts
//! about a year ahead, so the table that the crates bundle has an end.

use celestial_coords::eop::EopProvider;
use celestial_coords::eop::record::{EopParameters, EopRecord};

use crate::instant::{self, Instant};
use crate::sky::Failure;

/// Where the Earth's orientation comes from.
pub enum Orientation {
    /// The table of `celestial-eop-data`.
    Table(EopProvider),
    /// The same values at every time. The tests that compare answers with
    /// ERFA set the values that ERFA was given, so a new forecast in the
    /// table doesn't change what they compare.
    Fixed {
        ut1_minus_utc_seconds: f64,
        pole_x_arcseconds: f64,
        pole_y_arcseconds: f64,
    },
}

impl Orientation {
    pub fn bundled() -> Result<Self, Failure> {
        Ok(Self::Table(EopProvider::bundled()?))
    }

    /// The orientation at a time. After the table ends, UT1-UTC and the
    /// pole's position are 0. Leap seconds keep UT1-UTC within 0.9 s, so an
    /// hour angle is wrong by at most 13.5 arcseconds.
    pub fn at(&self, when: Instant) -> Result<EopParameters, Failure> {
        let fixed = |x, y, ut1| Ok(EopRecord::new(when.mjd(), x, y, ut1)?.to_parameters());
        match self {
            Self::Table(_) if self.expired(when) => fixed(0.0, 0.0, 0.0),
            Self::Table(table) => Ok(table.get(when.mjd())?),
            Self::Fixed {
                ut1_minus_utc_seconds,
                pole_x_arcseconds,
                pole_y_arcseconds,
            } => fixed(
                *pole_x_arcseconds,
                *pole_y_arcseconds,
                *ut1_minus_utc_seconds,
            ),
        }
    }

    /// Whether a time is after the end of the table.
    pub fn expired(&self, when: Instant) -> bool {
        match self {
            Self::Table(table) => when.mjd() > table.time_span().1,
            Self::Fixed { .. } => false,
        }
    }

    /// The last time that the table covers, or an empty string when there
    /// is no table.
    pub fn end(&self) -> String {
        match self {
            Self::Table(table) => {
                let days = table.time_span().1 - Instant::from_seconds(0).mjd();
                instant::format((days * instant::DAY as f64) as i64)
            }
            Self::Fixed { .. } => String::new(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::instant::parse;

    // The leap second at the end of 2016 moved UT1-UTC from -0.4 s to 0.6 s.
    // The IERS's Bulletin B 348 gives 0.5914 s for 2017-01-01.
    #[test]
    fn the_table_has_the_values_of_the_iers() {
        let at = Orientation::bundled()
            .unwrap()
            .at(parse("2017-01-01T00:00:00Z").unwrap())
            .unwrap();
        assert!(
            (at.ut1_utc - 0.5914).abs() < 1e-3,
            "UT1-UTC is {}",
            at.ut1_utc
        );
    }

    #[test]
    fn a_time_after_the_table_has_no_offset() {
        let table = Orientation::bundled().unwrap();
        let end = parse(&table.end()).unwrap();
        let after = Instant::from_seconds(end.seconds + 1);
        assert!(!table.expired(end));
        assert!(table.expired(after));
        let at = table.at(after).unwrap();
        assert_eq!((at.ut1_utc, at.x_p, at.y_p), (0.0, 0.0, 0.0));
    }

    #[test]
    fn the_whole_range_of_questions_has_an_orientation() {
        let table = Orientation::bundled().unwrap();
        let earliest = parse(instant::EARLIEST).unwrap();
        let latest = Instant::from_seconds(parse("2099-12-31T23:59:59Z").unwrap().seconds);
        // An answer can reach three days before and after its time.
        for seconds in [
            earliest.seconds - instant::DAY,
            latest.seconds + 3 * instant::DAY,
        ] {
            let when = Instant::from_seconds(seconds);
            assert!(
                table.at(when).is_ok(),
                "no orientation at {}",
                instant::format(seconds)
            );
            assert!(when.tt().is_ok());
        }
    }
}
