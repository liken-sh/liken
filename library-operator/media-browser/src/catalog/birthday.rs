// The birthday of a person the catalog holds: whether it is today, and
// how the heading of their strip says so.

use super::draw::Date;
use super::recency::date_seconds;

/// The fewest works a person leads, as a director or one of the first
/// billed, for a birthday to give them the day's strip. By a plain count
/// of works, the person of a day is often someone with one line in each
/// of forty films.
pub const LEADS: i64 = 8;

/// How many of a work's actors count as its leads, by billing.
pub const BILLED: i64 = 6;

// The age from which a person with no date of death may have died with
// nobody recording it.
const UNSURE: i64 = 100;

/// How many years ago today a person born on this date was born, or
/// nothing where today is not their birthday. A birth date with no day
/// has none. January 1 is no birthday either, because it is the day a
/// provider writes for a person whose year alone is known. A person born on
/// February 29 has their birthday on March 1 in a year with no such day, the
/// rule that a film's anniversary follows.
pub fn years(born: &str, today: Date) -> Option<i64> {
    let born = Date::from_seconds(date_seconds(born)?);
    let placeholder = (born.month, born.day) == (1, 1);
    let birthday = Date {
        year: today.year,
        ..born
    };
    let falls = birthday.seconds() == today.seconds();
    (falls && !placeholder && born.year < today.year).then(|| today.year - born.year)
}

/// What a heading says of a birthday that is today: `64 today`, or `born
/// 90 years ago today` for a person who has died. A person of a hundred
/// or more with no date of death takes the second words too, because they
/// are true either way. Empty where today is not their birthday.
pub fn words(born: &str, died: &str, today: Date) -> String {
    match years(born, today) {
        None => String::new(),
        Some(years) if died.is_empty() && years < UNSURE => format!("{years} today"),
        Some(1) => "born 1 year ago today".to_string(),
        Some(years) => format!("born {years} years ago today"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const TODAY: Date = Date {
        year: 2026,
        month: 9,
        day: 3,
    };

    #[test]
    fn a_birthday_says_the_age_and_a_persons_who_died_never_does() {
        let cases = [
            ("1962-09-03", "", "64 today"),
            ("1927-09-03", "", "99 today"),
            ("1926-09-03", "", "born 100 years ago today"),
            ("1936-09-03", "2001-05-06", "born 90 years ago today"),
            ("1936-09-03", "2001", "born 90 years ago today"),
            ("2025-09-03", "2026-01-02", "born 1 year ago today"),
            ("1962-09-04", "", ""),
            ("1962-09", "", ""),
            ("1962", "", ""),
            ("2026-09-03", "", ""),
            ("", "", ""),
        ];
        for (born, died, want) in cases {
            assert_eq!(words(born, died, TODAY), want, "{born} {died}");
        }
    }

    #[test]
    fn the_first_of_january_is_no_birthday() {
        let today = Date {
            year: 2027,
            month: 1,
            day: 1,
        };
        assert_eq!(years("1962-01-01", today), None);
        assert_eq!(years("1962-01-02", Date { day: 2, ..today }), Some(65));
    }

    // The same rule the anniversaries of a release follow.
    #[test]
    fn a_leap_day_is_a_birthday_on_the_first_of_march() {
        let day = |year, month, day| Date { year, month, day };
        let cases = [
            (day(2027, 2, 28), None),
            (day(2027, 3, 1), Some(67)),
            (day(2028, 2, 29), Some(68)),
            (day(2028, 3, 1), None),
        ];
        for (today, want) in cases {
            assert_eq!(years("1960-02-29", today), want, "{}", today.iso());
        }
    }
}
