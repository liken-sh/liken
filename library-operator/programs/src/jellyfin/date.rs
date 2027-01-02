//! The dates of Jellyfin, which has them as RFC 3339 with seven digits after the second.

use std::time::SystemTime;

use jiff::Timestamp;

/// Reads a date, and nothing for a text that is no RFC 3339 date. A person who marks a title as
/// played by hand leaves no date.
pub fn read(text: &str) -> Option<SystemTime> {
    let text = text.trim();
    // jiff also takes other forms of ISO 8601, and a 60th second.
    let (bytes, rest) = (text.as_bytes(), text.get(19..)?);
    let digits = |from: usize, to: usize| bytes[from..to].iter().all(u8::is_ascii_digit);
    let marks = bytes[4] == b'-'
        && bytes[7] == b'-'
        && bytes[10] == b'T'
        && bytes[13] == b':'
        && bytes[16] == b':';
    let numbers = [(0, 4), (5, 7), (8, 10), (11, 13), (14, 16), (17, 19)];
    if !marks || !numbers.into_iter().all(|(from, to)| digits(from, to)) || bytes[17] >= b'6' {
        return None;
    }
    let offset = match rest.strip_prefix('.') {
        Some(fraction) => {
            let count = fraction.bytes().take_while(u8::is_ascii_digit).count();
            (1..=9).contains(&count).then(|| &fraction[count..])?
        }
        None => rest,
    };
    let is_offset = match offset.as_bytes() {
        [b'Z'] => true,
        [b'+' | b'-', a, b, b':', c, d] => [a, b, c, d].into_iter().all(u8::is_ascii_digit),
        _ => false,
    };
    if !is_offset {
        return None;
    }
    SystemTime::try_from(text.parse::<Timestamp>().ok()?).ok()
}

/// Writes a date in UTC, with no more digits after the second than it needs.
pub fn write(at: SystemTime) -> String {
    Timestamp::try_from(at).unwrap_or_default().to_string()
}

/// Returns the Unix second of a time, rounded down.
pub fn unix_seconds(at: SystemTime) -> i64 {
    Timestamp::try_from(at)
        .unwrap_or_default()
        .as_nanosecond()
        .div_euclid(1_000_000_000) as i64
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_date_keeps_what_it_says() {
        for (text, want) in [
            (
                "2026-09-08T20:03:05.1234567Z",
                "2026-09-08T20:03:05.1234567Z",
            ),
            (" 2026-09-08T20:03:05.1200000Z\n", "2026-09-08T20:03:05.12Z"),
            ("2026-09-08T22:03:05+02:00", "2026-09-08T20:03:05Z"),
            ("0001-01-01T00:00:00Z", "0001-01-01T00:00:00Z"),
        ] {
            assert_eq!(read(text).map(write).as_deref(), Some(want), "{text}");
        }
    }

    #[test]
    fn another_form_is_no_date() {
        for text in [
            "",
            "yesterday",
            "2026-09-08",
            "2026-09-08 20:03:05Z",
            "2026-09-08t20:03:05Z",
            "2026-09-08T20:03:60Z",
            "2026-02-30T20:03:05Z",
            "2026-09-08T20:03:05",
            "2026-09-08T20:03:05.Z",
            "2026-09-08T20:03:05+0200",
            "2026-09-08T20:03:05Z[UTC]",
            "2026-09-08T20:03:0éZ",
        ] {
            assert_eq!(read(text), None, "{text}");
        }
    }

    #[test]
    fn a_time_before_1970_rounds_down() {
        assert_eq!(unix_seconds(read("1969-12-31T23:59:59.5Z").unwrap()), -1);
        assert_eq!(unix_seconds(read("1970-01-01T00:00:01.9Z").unwrap()), 1);
    }
}
