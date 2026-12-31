//! Moments, and the time between them. Somebody else reads the clocks (`now.rs`).

use std::cmp::Ordering;
use std::fmt::Write;
use std::ops::{Add, AddAssign, Div, Mul, Neg, Sub};

use jiff::Timestamp;
use jiff::tz::TimeZone;

/// A moment. It has the time of the wall and, when this program saw it itself, the time of a
/// clock that nobody sets.
///
/// Something can correct the clock of a machine while `control` runs. So two moments that both
/// have the steady time are compared by it, and what goes to the API is the time of the wall.
/// All others, such as those from the API, are compared by the time of the wall.
#[derive(Clone, Copy, Debug)]
#[cfg_attr(test, derive(serde::Deserialize), serde(from = "i64"))]
pub struct Time {
    /// In nanoseconds since 1970.
    wall: i64,
    /// In nanoseconds since the program began.
    steady: Option<i64>,
}

/// A time between two moments, in nanoseconds. It can be negative.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, PartialOrd, Ord)]
#[cfg_attr(test, derive(serde::Deserialize))]
pub struct Span(i64);

impl Time {
    /// Before every other moment. It is for something that hasn't happened.
    pub const NEVER: Self = Self::from_nanoseconds(i64::MIN);

    pub const fn from_nanoseconds(nanoseconds: i64) -> Self {
        Self {
            wall: nanoseconds,
            steady: None,
        }
    }

    /// The same moment, with the time since the program began.
    #[must_use]
    pub const fn with_steady(self, since: Span) -> Self {
        Self {
            wall: self.wall,
            steady: Some(since.0),
        }
    }

    /// Both moments on one clock: the steady one, when both have it.
    const fn on_one_clock(self, other: Self) -> (i64, i64) {
        match (self.steady, other.steady) {
            (Some(one), Some(other)) => (one, other),
            _ => (self.wall, other.wall),
        }
    }

    /// The time of the wall since 1970.
    pub const fn since_1970(self) -> Span {
        Span(self.wall)
    }

    /// The milliseconds since 1970.
    pub const fn as_milliseconds(self) -> i64 {
        self.wall.div_euclid(1_000_000)
    }

    pub fn is_never(self) -> bool {
        self.wall == Self::NEVER.wall
    }

    fn timestamp(self) -> Timestamp {
        if self.is_never() {
            // The first moment of the year 1, which an empty time of the API has too.
            return Timestamp::from_second(-62_135_596_800).unwrap_or_default();
        }
        Timestamp::from_nanosecond(self.wall.into()).unwrap_or_default()
    }

    /// The day in a time zone, such as 28 December.
    pub fn day(self, zone: &TimeZone) -> String {
        self.written(zone, "%-d %B")
    }

    /// The day and the time in a time zone, as the names of sessions have them.
    pub fn suffix(self, zone: &TimeZone) -> String {
        self.written(zone, "-%Y-%m-%d-%H%M%S")
    }

    /// The moment as RFC 3339 has it, in UTC and to the millisecond.
    pub fn rfc3339(self) -> String {
        self.written(&TimeZone::UTC, "%Y-%m-%dT%H:%M:%S.%3fZ")
    }

    fn written(self, zone: &TimeZone, format: &str) -> String {
        let mut text = String::new();
        // Writing into a text can't fail, and the formats are above.
        let _ = write!(
            text,
            "{}",
            self.timestamp()
                .to_zoned_datetime(zone.clone())
                .strftime(format)
        );
        text
    }
}

impl Default for Time {
    fn default() -> Self {
        Self::NEVER
    }
}

impl PartialEq for Time {
    fn eq(&self, other: &Self) -> bool {
        self.cmp(other).is_eq()
    }
}

impl Eq for Time {}

impl PartialOrd for Time {
    fn partial_cmp(&self, other: &Self) -> Option<Ordering> {
        Some(self.cmp(other))
    }
}

impl Ord for Time {
    fn cmp(&self, other: &Self) -> Ordering {
        let (one, other) = self.on_one_clock(*other);
        one.cmp(&other)
    }
}

#[cfg(test)]
impl From<i64> for Time {
    fn from(nanoseconds: i64) -> Self {
        Self::from_nanoseconds(nanoseconds)
    }
}

impl From<Timestamp> for Time {
    fn from(at: Timestamp) -> Self {
        Self::from_nanoseconds(i64::try_from(at.as_nanosecond()).unwrap_or(i64::MIN))
    }
}

impl From<Time> for Timestamp {
    fn from(at: Time) -> Self {
        at.timestamp()
    }
}

/// Returns the zone with this name of the IANA. No name is UTC. `Local` would be the zone
/// of the container, so it's no name.
pub fn zone(name: &str) -> Option<TimeZone> {
    match name {
        "" | "UTC" => Some(TimeZone::UTC),
        _ => TimeZone::get(name)
            .ok()
            .filter(|zone| zone.iana_name() == Some(name)),
    }
}

impl Span {
    pub const ZERO: Self = Self(0);

    pub const fn nanoseconds(nanoseconds: i64) -> Self {
        Self(nanoseconds)
    }

    pub const fn millis(milliseconds: i64) -> Self {
        Self(milliseconds * 1_000_000)
    }

    pub const fn seconds(seconds: i64) -> Self {
        Self(seconds * 1_000_000_000)
    }

    pub const fn minutes(minutes: i64) -> Self {
        Self::seconds(minutes * 60)
    }

    /// Cuts off what is less than a nanosecond.
    #[expect(
        clippy::cast_possible_truncation,
        reason = "a longer time than 292 years is as good"
    )]
    pub fn from_seconds(seconds: f64) -> Self {
        Self((seconds * 1e9) as i64)
    }

    pub const fn as_nanoseconds(self) -> i64 {
        self.0
    }

    #[expect(
        clippy::cast_precision_loss,
        reason = "the whole seconds and the rest are small"
    )]
    pub fn as_seconds(self) -> f64 {
        (self.0 / 1_000_000_000) as f64 + (self.0 % 1_000_000_000) as f64 / 1e9
    }

    /// Cuts off what is less than a tenth of a millisecond, as the times of a line do.
    pub fn as_milliseconds(self) -> f64 {
        crate::numbers::real(self.0 / 100_000) / 10.0
    }

    /// Rounds to a multiple of a step, and a half away from zero.
    pub fn round(self, step: Self) -> Self {
        let rest = self.0 % step.0;
        if rest.abs() * 2 < step.0 {
            Self(self.0 - rest)
        } else {
            Self(self.0 - rest + step.0 * self.0.signum())
        }
    }

    /// Reads a duration as Kubernetes writes it, such as `1h2m3.5s` or `6.08ms`.
    pub fn read(text: &str) -> Option<Self> {
        let (negative, mut rest) = match text.strip_prefix('-') {
            Some(rest) => (true, rest),
            None => (false, text.strip_prefix('+').unwrap_or(text)),
        };
        if rest == "0" {
            return Some(Self::ZERO);
        }
        if rest.is_empty() {
            return None;
        }
        let mut total: i64 = 0;
        while !rest.is_empty() {
            let (part, after) = read_part(rest)?;
            total = total.checked_add(part)?;
            rest = after;
        }
        Some(Self(if negative { -total } else { total }))
    }
}

/// Reads a number with its unit at the beginning of a text, and returns the rest too.
#[expect(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    reason = "the fraction of a unit is less than an hour"
)]
fn read_part(text: &str) -> Option<(i64, &str)> {
    let digits =
        |text: &str| text.len() - text.trim_start_matches(|c: char| c.is_ascii_digit()).len();
    let (whole, mut rest) = text.split_at(digits(text));
    let mut fraction = "";
    if let Some(after) = rest.strip_prefix('.') {
        (fraction, rest) = after.split_at(digits(after));
    }
    if whole.is_empty() && fraction.is_empty() {
        return None;
    }
    let end = rest
        .find(|c: char| c == '.' || c.is_ascii_digit())
        .unwrap_or(rest.len());
    let (unit, rest) = rest.split_at(end);
    let unit: i64 = match unit {
        "ns" => 1,
        "us" | "µs" | "μs" => 1_000,
        "ms" => 1_000_000,
        "s" => 1_000_000_000,
        "m" => 60_000_000_000,
        "h" => 3_600_000_000_000,
        _ => return None,
    };
    let whole: i64 = if whole.is_empty() {
        0
    } else {
        whole.parse().ok()?
    };
    let mut nanoseconds = whole.checked_mul(unit)?;
    if !fraction.is_empty() {
        let held: i64 = fraction.get(..18).unwrap_or(fraction).parse().ok()?;
        let scale = 10_f64.powi(fraction.len().min(18) as i32);
        nanoseconds = nanoseconds.checked_add((held as f64 * (unit as f64 / scale)) as i64)?;
    }
    Some((nanoseconds, rest))
}

impl Sub for Time {
    type Output = Span;

    fn sub(self, other: Self) -> Span {
        let (one, other) = self.on_one_clock(other);
        Span(one.saturating_sub(other))
    }
}

impl Add<Span> for Time {
    type Output = Self;

    fn add(self, span: Span) -> Self {
        Self {
            wall: self.wall.saturating_add(span.0),
            steady: self.steady.map(|steady| steady.saturating_add(span.0)),
        }
    }
}

impl Sub<Span> for Time {
    type Output = Self;

    fn sub(self, span: Span) -> Self {
        Self {
            wall: self.wall.saturating_sub(span.0),
            steady: self.steady.map(|steady| steady.saturating_sub(span.0)),
        }
    }
}

impl Add for Span {
    type Output = Self;

    fn add(self, other: Self) -> Self {
        Self(self.0.saturating_add(other.0))
    }
}

impl AddAssign for Span {
    fn add_assign(&mut self, other: Self) {
        *self = *self + other;
    }
}

impl Sub for Span {
    type Output = Self;

    fn sub(self, other: Self) -> Self {
        Self(self.0.saturating_sub(other.0))
    }
}

impl Neg for Span {
    type Output = Self;

    fn neg(self) -> Self {
        Self(self.0.saturating_neg())
    }
}

impl Mul<i64> for Span {
    type Output = Self;

    fn mul(self, times: i64) -> Self {
        Self(self.0.saturating_mul(times))
    }
}

impl Div<i64> for Span {
    type Output = Self;

    fn div(self, parts: i64) -> Self {
        Self(self.0 / parts)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const EVENING: Time = Time::from_nanoseconds(1_798_491_660_123_999_999);

    #[test]
    fn a_moment_is_written_as_the_page_and_the_names_need_it() {
        let new_york = zone("America/New_York").expect("the zone is known");
        assert_eq!(EVENING.day(&TimeZone::UTC), "28 December");
        assert_eq!(EVENING.suffix(&new_york), "-2026-12-28-160100");
        assert_eq!(EVENING.rfc3339(), "2026-12-28T21:01:00.123Z");
        assert_eq!(Time::NEVER.day(&TimeZone::UTC), "1 January");
    }

    #[test]
    fn a_correction_of_the_clock_changes_no_time_between_two_moments() {
        let began = EVENING.with_steady(Span::ZERO);
        // An hour back on the wall, while two seconds went by.
        let now = (EVENING - Span::minutes(60)).with_steady(Span::seconds(2));
        assert_eq!(now - began, Span::seconds(2));
        assert!(now > began);
        assert_eq!(now + Span::seconds(1) - began, Span::seconds(3));
        assert_eq!(now.rfc3339(), "2026-12-28T20:01:00.123Z");
        // The API has only the time of the wall.
        assert_eq!(now - EVENING, Span::minutes(-60));
    }

    /// Somebody sets the clock of the wall one hour ahead, 2 seconds after the first moment.
    #[test]
    fn a_clock_of_the_wall_that_jumps_changes_no_time_between_two_moments() {
        let first = EVENING.with_steady(Span::seconds(10));
        let next = (EVENING + Span::minutes(60)).with_steady(Span::seconds(12));
        assert_eq!(next - first, Span::seconds(2));
        assert_eq!(next, first + Span::seconds(2));
        assert!(next < first + Span::seconds(3));
        assert_eq!(next - EVENING, Span::minutes(60));
        assert_eq!(next.rfc3339(), "2026-12-28T22:01:00.123Z");
        assert!(next > Time::NEVER && !next.is_never());
    }

    #[test]
    fn only_a_name_of_the_iana_is_a_zone() {
        for (name, known) in [
            ("", true),
            ("UTC", true),
            ("Europe/Berlin", true),
            ("europe/berlin", false),
            ("Local", false),
            ("local", false),
            ("Moon/Tycho", false),
        ] {
            assert_eq!(zone(name).is_some(), known, "{name}");
        }
    }

    #[test]
    fn durations_are_read_as_kubernetes_writes_them() {
        for (text, nanoseconds) in [
            ("6.08ms", Some(6_080_000)),
            ("6ms", Some(6_000_000)),
            ("1h2m3.5s", Some(3_723_500_000_000)),
            (".5s", Some(500_000_000)),
            ("-3s", Some(-3_000_000_000)),
            ("0", Some(0)),
            ("", None),
            ("5", None),
            ("ms", None),
            ("3 s", None),
        ] {
            assert_eq!(Span::read(text), nanoseconds.map(Span), "{text}");
        }
    }

    #[test]
    fn a_half_is_rounded_away_from_zero() {
        for (from, to) in [(14, 10), (15, 20), (-14, -10), (-15, -20), (20, 20)] {
            assert_eq!(Span::millis(from).round(Span::millis(10)), Span::millis(to));
        }
    }
}
