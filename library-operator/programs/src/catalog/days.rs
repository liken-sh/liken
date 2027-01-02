//! Times as the catalog holds them: Unix seconds, and a day such as `2026-03-02`.

use std::time::{Duration, SystemTime, UNIX_EPOCH};

const DAY: i64 = 24 * 60 * 60;

pub fn seconds(at: SystemTime) -> i64 {
    match at.duration_since(UNIX_EPOCH) {
        Ok(since) => i64::try_from(since.as_secs()).unwrap_or(i64::MAX),
        // Go and SQLite round down, and the part of a second before 1970 is above its second.
        Err(before) => {
            -i64::try_from(before.duration().as_secs_f64().ceil() as u64).unwrap_or(i64::MAX)
        }
    }
}

pub fn at_seconds(seconds: i64) -> SystemTime {
    let length = Duration::from_secs(seconds.unsigned_abs());
    let at = if seconds < 0 {
        UNIX_EPOCH.checked_sub(length)
    } else {
        UNIX_EPOCH.checked_add(length)
    };
    at.unwrap_or(UNIX_EPOCH)
}

// The two functions of Howard Hinnant count the years from 1 March, so the leap day is the last day
// of a year: https://howardhinnant.github.io/date_algorithms.html

/// The day in UTC.
pub fn day_of(at: SystemTime) -> String {
    let days = seconds(at).div_euclid(DAY) + 719_468;
    let (era, day) = (days.div_euclid(146_097), days.rem_euclid(146_097));
    let year = (day - day / 1460 + day / 36_524 - day / 146_096) / 365;
    let day = day - (365 * year + year / 4 - year / 100);
    let month = (5 * day + 2) / 153;
    let day = day - (153 * month + 2) / 5 + 1;
    let (month, later) = if month < 10 {
        (month + 3, 0)
    } else {
        (month - 9, 1)
    };
    format!("{:04}-{month:02}-{day:02}", era * 400 + year + later)
}

fn days_to(year: i64, month: i64, day: i64) -> i64 {
    let year = if month <= 2 { year - 1 } else { year };
    let (era, year) = (year.div_euclid(400), year.rem_euclid(400));
    let of_year = (153 * ((month + 9) % 12) + 2) / 5 + day - 1;
    era * 146_097 + year * 365 + year / 4 - year / 100 + of_year - 719_468
}

/// A time in RFC 3339, such as `2026-03-02T04:30:00Z`, to the second.
pub fn time_of(text: &str) -> Option<SystemTime> {
    let number = |from: usize, to: usize| -> Option<i64> {
        let digits = text.get(from..to)?;
        digits
            .bytes()
            .all(|digit| digit.is_ascii_digit())
            .then(|| digits.parse().ok())?
    };
    let marks = [(4, "-"), (7, "-"), (10, "T"), (13, ":"), (16, ":")];
    if marks
        .iter()
        .any(|(at, mark)| text.get(*at..at + 1) != Some(mark))
    {
        return None;
    }
    let (month, day) = (number(5, 7)?, number(8, 10)?);
    let clock = number(11, 13)? * 3600 + number(14, 16)? * 60 + number(17, 19)?;
    let zone = text[19..].trim_start_matches(|part: char| part == '.' || part.is_ascii_digit());
    let ahead = match zone.as_bytes() {
        b"Z" => 0,
        [sign @ (b'+' | b'-'), _, _, b':', _, _] => {
            let at = text.len() - 5;
            let ahead = number(at, at + 2)? * 3600 + number(at + 3, at + 5)? * 60;
            if *sign == b'-' { -ahead } else { ahead }
        }
        _ => return None,
    };
    ((1..=12).contains(&month) && (1..=31).contains(&day)).then(|| {
        at_seconds(days_to(number(0, 4).unwrap_or_default(), month, day) * DAY + clock - ahead)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_time_and_its_day_are_read_and_written() {
        for (text, second, day) in [
            ("1970-01-01T00:00:00Z", 0, "1970-01-01"),
            ("2026-03-01T23:30:00-05:00", 1_772_425_800, "2026-03-02"),
            ("2024-02-29T12:00:00.25Z", 1_709_208_000, "2024-02-29"),
            ("2000-12-31T23:59:59+00:00", 978_307_199, "2000-12-31"),
            ("1969-12-31T23:59:59Z", -1, "1969-12-31"),
        ] {
            let at = time_of(text).unwrap();
            assert_eq!(
                (seconds(at), day_of(at).as_str(), at_seconds(second)),
                (second, day, at),
                "{text}"
            );
        }
        for text in [
            "",
            "2026-03-01",
            "2026-13-01T00:00:00Z",
            "2026-03-01T00:00:00",
            "2026-03-01T00:00:00+5",
            "é026-03-01T00:00:00Z",
        ] {
            assert_eq!(time_of(text), None, "{text}");
        }
    }
}
