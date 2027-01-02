//! The dates in the answers of providers.

use std::time::SystemTime;

use crate::catalog::days;

const MONTHS: [&str; 12] = [
    "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec",
];

fn month(name: &str) -> Option<usize> {
    MONTHS
        .iter()
        .position(|month| month.eq_ignore_ascii_case(name))
        .map(|at| at + 1)
}

fn digits(text: &str) -> Option<u32> {
    text.bytes()
        .all(|digit| digit.is_ascii_digit())
        .then(|| text.parse().ok())?
}

/// The time of an HTTP header, such as `Sat, 02 Jan 2027 05:10:11 GMT`.
pub fn time_of_a_header(text: &str) -> Option<SystemTime> {
    let parts: Vec<&str> = text.split(' ').collect();
    let [_, day, name, year, clock, "GMT"] = parts[..] else {
        return None;
    };
    days::time_of(&format!("{year}-{:02}-{day}T{clock}Z", month(name)?))
}

/// The day that OMDb writes as `06 May 2011`, in the form `2011-05-06`.
pub fn day_of_omdb(text: &str) -> Option<String> {
    let parts: Vec<&str> = text.split(' ').filter(|part| !part.is_empty()).collect();
    let [day, name, year] = parts[..] else {
        return None;
    };
    if !matches!(day.len(), 1 | 2) || year.len() != 4 {
        return None;
    }
    let (day, month, year) = (digits(day)?, month(name)?, digits(year)?);
    let leap = year % 4 == 0 && (year % 100 != 0 || year % 400 == 0);
    let days = match month {
        2 if leap => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    };
    (1..=days)
        .contains(&day)
        .then(|| format!("{year:04}-{month:02}-{day:02}"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_header_has_a_time() {
        let time = time_of_a_header("Sat, 02 Jan 2027 05:10:11 GMT").unwrap();
        assert_eq!(days::seconds(time), 1_798_866_611);
        for text in [
            "",
            "Sat, 02 Jan 2027 05:10:11",
            "Sat, 02 Foo 2027 05:10:11 GMT",
            "Sat, 2 Jan 2027 05:10:11 GMT",
        ] {
            assert_eq!(time_of_a_header(text), None, "{text}");
        }
    }

    #[test]
    fn a_day_has_to_be_in_its_month() {
        for (text, day) in [
            ("29 Feb 2000", Some("2000-02-29")),
            ("29 Feb 2100", None),
            ("31 Apr 2011", None),
            ("1 DEC 1999", Some("1999-12-01")),
            ("May 2011", None),
        ] {
            assert_eq!(day_of_omdb(text).as_deref(), day, "{text}");
        }
    }
}
