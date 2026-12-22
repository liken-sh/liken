//! Times: UTC on the wire, and the scales that the astronomy needs.

use std::time::Duration;

use celestial_time::scales::conversions::{ToTAI, ToTT};
use celestial_time::scales::{tt::TT, utc::UTC};
use jiff::Timestamp;

use crate::sky::Failure;

/// The modified Julian date of 1970-01-01, where Unix time starts.
const UNIX_EPOCH_MJD: i64 = 40587;

/// Seconds in a day of Unix time, which has no leap seconds.
pub const DAY: i64 = 86_400;

/// The earliest and the latest time of a question. The table of the
/// Earth's orientation starts on 1973-01-02. After its end, the answers
/// take UT1-UTC as 0, and that is right to 0.9 seconds only while leap
/// seconds keep UTC near UT1. The further away the end is, the less this
/// crate knows about the leap seconds until then.
pub const EARLIEST: &str = "1973-01-03T00:00:00Z";
pub const LATEST: &str = "2100-01-01T00:00:00Z";

/// A moment in UTC, as the time since 1970-01-01.
#[derive(Clone, Copy, Debug, PartialEq, PartialOrd)]
pub struct Instant {
    pub seconds: i64,
    nanoseconds: u32,
}

impl Instant {
    pub fn from_seconds(seconds: i64) -> Self {
        Self {
            seconds,
            nanoseconds: 0,
        }
    }

    /// The modified Julian date in UTC.
    pub fn mjd(self) -> f64 {
        let day = self.seconds.div_euclid(DAY) + UNIX_EPOCH_MJD;
        let second = self.seconds.rem_euclid(DAY) as f64 + f64::from(self.nanoseconds) / 1e9;
        day as f64 + second / DAY as f64
    }

    /// Terrestrial time, the scale of the precession, the nutation, and
    /// the ephemerides.
    pub fn tt(self) -> Result<TT, Failure> {
        Ok(UTC::new(self.seconds, self.nanoseconds)?
            .to_tai()?
            .to_tt()?)
    }
}

/// Reads an RFC 3339 time from [`EARLIEST`] up to [`LATEST`]. The error is
/// the requirement that the text does not meet.
pub fn parse(text: &str) -> Result<Instant, String> {
    let refused = || format!("is not an RFC 3339 time from {EARLIEST} up to {LATEST}");
    let time: Timestamp = text.parse().map_err(|_| refused())?;
    let limit = |text: &str| text.parse::<Timestamp>().expect("a limit is a valid time");
    if time < limit(EARLIEST) || time >= limit(LATEST) {
        return Err(refused());
    }
    // A time from 1973 on has no negative part.
    let since = Duration::try_from(time.as_duration()).map_err(|_| refused())?;
    Ok(Instant {
        seconds: since.as_secs() as i64,
        nanoseconds: since.subsec_nanos(),
    })
}

/// Writes a whole second as an RFC 3339 time in UTC.
pub fn format(seconds: i64) -> String {
    Timestamp::from_second(seconds)
        .map(|time| time.to_string())
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_time_reads_and_writes_as_rfc_3339() {
        let cases = [
            ("2026-12-22T03:04:05Z", "2026-12-22T03:04:05Z"),
            ("2026-12-22T03:04:05.75Z", "2026-12-22T03:04:05Z"),
            ("2026-12-21T22:04:05-05:00", "2026-12-22T03:04:05Z"),
        ];
        for (text, want) in cases {
            assert_eq!(format(parse(text).unwrap().seconds), want, "{text}");
        }
    }

    #[test]
    fn a_time_outside_the_range_is_refused() {
        for text in [
            "",
            "tomorrow",
            "2026-12-22",
            "1973-01-02T23:59:59Z",
            "2100-01-01T00:00:00Z",
        ] {
            assert!(parse(text).is_err(), "{text:?} was read as a time");
        }
    }

    #[test]
    fn the_scales_agree_with_the_calendar() {
        // MJD 61396 is 2026-12-22, and TT is 32.184 s ahead of TAI, which
        // is 37 s ahead of UTC.
        let noon = parse("2026-12-22T12:00:00Z").unwrap();
        assert_eq!(noon.mjd(), 61396.5);
        let tt = noon.tt().unwrap().to_julian_date();
        let ahead = (tt.jd1() - 2_461_397.0 + tt.jd2()) * DAY as f64;
        assert!(
            (ahead - 69.184).abs() < 1e-4,
            "TT is {ahead} s ahead of UTC"
        );
    }
}
