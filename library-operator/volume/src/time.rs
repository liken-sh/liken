//! The times in the files on a volume.

use std::fmt;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

// Seconds from the start of year 1 to 1970.
const YEAR_1: i64 = -62_135_596_800;
const DAY: i64 = 86_400;

/// A moment, and the offset from UTC that it was written with. Without a value,
/// it is the start of year 1, which stands for no time.
#[derive(Clone, Copy, Debug)]
pub struct Time {
    seconds: i64,
    nanoseconds: u32,
    offset: i32,
}

impl Default for Time {
    fn default() -> Self {
        Self::from_unix(YEAR_1)
    }
}

/// Two times are equal when they are the same moment.
impl PartialEq for Time {
    fn eq(&self, other: &Self) -> bool {
        self.cmp(other).is_eq()
    }
}

impl Eq for Time {}

impl PartialOrd for Time {
    fn partial_cmp(&self, other: &Self) -> Option<std::cmp::Ordering> {
        Some(self.cmp(other))
    }
}

impl Ord for Time {
    fn cmp(&self, other: &Self) -> std::cmp::Ordering {
        (self.seconds, self.nanoseconds).cmp(&(other.seconds, other.nanoseconds))
    }
}

impl Time {
    pub fn now() -> Self {
        SystemTime::now().into()
    }

    /// A time from the seconds since 1970, in UTC.
    pub fn from_unix(seconds: i64) -> Self {
        Self {
            seconds,
            nanoseconds: 0,
            offset: 0,
        }
    }

    pub fn unix(&self) -> i64 {
        self.seconds
    }

    pub fn is_zero(&self) -> bool {
        self.seconds == YEAR_1 && self.nanoseconds == 0
    }

    pub fn system(&self) -> SystemTime {
        let size = Duration::from_secs(self.seconds.unsigned_abs());
        let whole = if self.seconds < 0 {
            UNIX_EPOCH.checked_sub(size)
        } else {
            UNIX_EPOCH.checked_add(size)
        };
        whole.unwrap_or(UNIX_EPOCH) + Duration::from_nanos(self.nanoseconds.into())
    }

    /// Reads a time in RFC 3339, such as `2026-05-01T20:00:00Z`.
    pub fn parse(text: &str) -> Option<Self> {
        let bytes = text.as_bytes();
        let shape = bytes.len() > 19
            && bytes
                .iter()
                .take(19)
                .enumerate()
                .all(|(at, byte)| match at {
                    4 | 7 => *byte == b'-',
                    10 => *byte == b'T',
                    13 | 16 => *byte == b':',
                    _ => byte.is_ascii_digit(),
                });
        shape.then(|| Self::parse_loosely(text)).flatten()
    }

    /// Reads a time as a person can write it in YAML: a date alone, a space in
    /// place of the `T`, and a month, a day, or an hour of one digit. Without an
    /// offset, it is in UTC.
    pub(crate) fn parse_loosely(text: &str) -> Option<Self> {
        let mut rest = text;
        let year = number(&mut rest, 4, 4)?;
        let month = number(after(&mut rest, "-")?, 1, 2)?;
        let day = number(after(&mut rest, "-")?, 1, 2)?;
        if !(1..=12).contains(&month) || day < 1 || day > days_in(year, month) {
            return None;
        }
        let date = days_since_1970(year, month, day) * DAY;
        if rest.is_empty() {
            return Some(Self::from_unix(date));
        }
        let needs_offset = !rest.starts_with(' ');
        rest = rest.strip_prefix(['T', 't', ' '])?;
        let hour = number(&mut rest, 1, 2)?;
        let minute = number(after(&mut rest, ":")?, 1, 2)?;
        let second = number(after(&mut rest, ":")?, 1, 2)?;
        if hour > 23 || minute > 59 || second > 59 {
            return None;
        }
        let nanoseconds = fraction(&mut rest)?;
        let offset = if needs_offset { offset(&mut rest)? } else { 0 };
        rest.is_empty().then_some(Self {
            seconds: date + hour * 3600 + minute * 60 + second - i64::from(offset),
            nanoseconds,
            offset,
        })
    }
}

fn after<'a, 'b>(rest: &'a mut &'b str, mark: &str) -> Option<&'a mut &'b str> {
    *rest = rest.strip_prefix(mark)?;
    Some(rest)
}

// Takes a number of this many digits from the start.
fn number(rest: &mut &str, fewest: usize, most: usize) -> Option<i64> {
    let digits = rest
        .bytes()
        .take(most)
        .take_while(u8::is_ascii_digit)
        .count();
    let (number, left) = rest.split_at(digits);
    *rest = left;
    (digits >= fewest).then(|| number.parse().ok()).flatten()
}

fn fraction(rest: &mut &str) -> Option<u32> {
    let Some(left) = rest.strip_prefix(['.', ',']) else {
        return Some(0);
    };
    let digits = left.bytes().take_while(u8::is_ascii_digit).count();
    let (fraction, left) = left.split_at(digits);
    *rest = left;
    let nine = &fraction[..digits.min(9)];
    format!("{nine:0<9}").parse().ok().filter(|_| digits > 0)
}

fn offset(rest: &mut &str) -> Option<i32> {
    if let Some(left) = rest.strip_prefix('Z') {
        *rest = left;
        return Some(0);
    }
    let direction = match rest.as_bytes().first()? {
        b'+' => 1,
        b'-' => -1,
        _ => return None,
    };
    *rest = &rest[1..];
    let hours = number(rest, 2, 2)?;
    let minutes = number(after(rest, ":")?, 2, 2)?;
    if hours > 24 || minutes > 59 {
        return None;
    }
    i32::try_from(direction * (hours * 60 + minutes) * 60).ok()
}

impl From<SystemTime> for Time {
    fn from(time: SystemTime) -> Self {
        let (seconds, nanoseconds) = match time.duration_since(UNIX_EPOCH) {
            Ok(since) => (i64::try_from(since.as_secs()), since.subsec_nanos()),
            Err(before) => {
                let before = before.duration();
                let part = before.subsec_nanos();
                let whole =
                    i64::try_from(before.as_secs()).map(|whole| -whole - i64::from(part > 0));
                (whole, if part > 0 { 1_000_000_000 - part } else { 0 })
            }
        };
        Self {
            seconds: seconds.unwrap_or(YEAR_1),
            nanoseconds,
            offset: 0,
        }
    }
}

/// RFC 3339, with as many digits of the second as the time has.
impl fmt::Display for Time {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let local = self.seconds + i64::from(self.offset);
        let (year, month, day) = date_of(local.div_euclid(DAY));
        let second = local.rem_euclid(DAY);
        write!(
            f,
            "{year:04}-{month:02}-{day:02}T{:02}:{:02}:{:02}",
            second / 3600,
            second / 60 % 60,
            second % 60
        )?;
        if self.nanoseconds > 0 {
            let digits = format!("{:09}", self.nanoseconds);
            write!(f, ".{}", digits.trim_end_matches('0'))?;
        }
        // A file gives the offset in minutes.
        let minutes = self.offset / 60;
        if minutes == 0 {
            return f.write_str("Z");
        }
        let sign = if minutes < 0 { '-' } else { '+' };
        write!(
            f,
            "{sign}{:02}:{:02}",
            minutes.abs() / 60,
            minutes.abs() % 60
        )
    }
}

fn is_leap(year: i64) -> bool {
    year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)
}

fn days_in(year: i64, month: i64) -> i64 {
    match month {
        2 if is_leap(year) => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    }
}

// The two functions below count years from March, so a leap day is the last day
// of its year, and count in cycles of 400 years, which are all equally long.
const CYCLE: i64 = 146_097;
// Days from March 1 of year 0 to 1970.
const MARCH_0: i64 = 719_468;

fn days_since_1970(year: i64, month: i64, day: i64) -> i64 {
    let year = if month <= 2 { year - 1 } else { year };
    let (cycle, of_cycle) = (year.div_euclid(400), year.rem_euclid(400));
    let of_year = (153 * ((month + 9) % 12) + 2) / 5 + day - 1;
    cycle * CYCLE + of_cycle * 365 + of_cycle / 4 - of_cycle / 100 + of_year - MARCH_0
}

fn date_of(days: i64) -> (i64, i64, i64) {
    let days = days + MARCH_0;
    let (cycle, of_cycle) = (days.div_euclid(CYCLE), days.rem_euclid(CYCLE));
    let year = (of_cycle - of_cycle / 1460 + of_cycle / 36_524 - of_cycle / 146_096) / 365;
    let of_year = of_cycle - (365 * year + year / 4 - year / 100);
    let month = (5 * of_year + 2) / 153;
    let day = of_year - (153 * month + 2) / 5 + 1;
    let month = if month < 10 { month + 3 } else { month - 9 };
    (cycle * 400 + year + i64::from(month <= 2), month, day)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_time_is_written_as_it_was() {
        for text in [
            "0001-01-01T00:00:00Z",
            "1969-12-31T23:59:59.5Z",
            "1970-01-01T00:00:00Z",
            "2000-02-29T12:30:45.123456789Z",
            "2026-12-31T23:59:59-05:00",
            "2027-03-01T00:00:00+05:45",
            "9999-12-31T00:00:00Z",
        ] {
            assert_eq!(Time::parse(text).unwrap().to_string(), text);
        }
    }

    #[test]
    fn a_time_has_its_second() {
        let cases = [
            ("1970-01-02T00:00:01Z", 86_401),
            ("2026-05-01T20:00:00Z", 1_777_665_600),
            ("2026-05-01T20:00:00+02:00", 1_777_658_400),
        ];
        for (text, second) in cases {
            let time = Time::parse(text).unwrap();
            assert_eq!(time.unix(), second, "{text}");
            assert_eq!(Time::from(time.system()), time, "{text}");
        }
    }

    #[test]
    fn a_time_before_1970_survives_the_clock_of_the_system() {
        let time = Time::parse("1969-12-31T23:59:58.25Z").unwrap();
        assert_eq!(Time::from(time.system()).to_string(), time.to_string());
    }

    #[test]
    fn rfc_3339_takes_no_shorter_form() {
        for text in [
            "",
            "2026-05-01",
            "2026-5-1T20:00:00Z",
            "2026-05-01 20:00:00",
            "2026-02-30T00:00:00Z",
            "2026-05-01T24:00:00Z",
            "2026-05-01T20:00:00",
            "2026-05-01T20:00:00+5:00",
            "2026-05-01T20:00:00.Z",
            "2026-05-01T20:00:00Zx",
            "2026-13-01T20:00:00Z",
            "ä026-05-01T20:00:00Z",
        ] {
            assert_eq!(Time::parse(text), None, "{text}");
        }
    }

    #[test]
    fn no_time_is_zero() {
        assert!(Time::default().is_zero());
        assert!(!Time::from_unix(0).is_zero());
        assert!(Time::now() > Time::from_unix(1_700_000_000));
    }
}
