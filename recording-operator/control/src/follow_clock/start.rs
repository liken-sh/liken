//! Whether a new `startAt` can start the clock now.

use std::fmt::Write;
use std::ops::RangeInclusive;

/// How far a `startAt` can be from the present, in both directions. A start needs a second
/// or two to get here. The rest is for clocks that differ, because a phone or a laptop can
/// write the time.
const START_WINDOW: i128 = 10;

const SECOND: i128 = 1_000_000_000;

/// Why the clock doesn't run with a start.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct Refusal {
    pub(super) reason: String,
    pub(super) message: String,
}

impl Refusal {
    pub(super) fn new(reason: &str, message: impl Into<String>) -> Self {
        Self {
            reason: reason.to_string(),
            message: message.into(),
        }
    }
}

/// Returns why a new `startAt` can't start the clock now, or nothing.
pub(super) fn judge(start_at: &str, now: jiff::Timestamp) -> Option<Refusal> {
    let Some(at) = nanoseconds(start_at) else {
        let quoted = quoted(start_at);
        return Some(Refusal::new(
            "StartRefused",
            format!(
                "spec.clock.startAt is {quoted}, which isn't an RFC 3339 time such as 2026-12-29T20:14:07Z"
            ),
        ));
    };
    let age = now.as_nanosecond() - at;
    if age > START_WINDOW * SECOND {
        return Some(Refusal::new(
            "StartExpired",
            format!(
                "The start of {start_at} arrived more than {START_WINDOW} seconds late, so the clock didn't start. Start it again with a new startAt"
            ),
        ));
    }
    if age < -START_WINDOW * SECOND {
        return Some(Refusal::new(
            "StartTooEarly",
            format!(
                "The start of {start_at} was more than {START_WINDOW} seconds in the future when it arrived, so the clock didn't start. Compare the clocks of the machines, and start it again with the present time"
            ),
        ));
    }
    None
}

/// Reads an RFC 3339 time as Go's `time.Parse` does, in nanoseconds since 1970. Go also
/// takes an hour of one digit and a comma before the fraction, and drops what is finer than
/// a nanosecond. The operator and `control` are Go programs that read the same field, so all
/// of them have to agree about it.
fn nanoseconds(text: &str) -> Option<i128> {
    let mut rest = text.as_bytes();
    let year = number(&mut rest, 4..=4, 0..=9999)?;
    skip(&mut rest, b'-')?;
    let month = number(&mut rest, 2..=2, 1..=12)?;
    skip(&mut rest, b'-')?;
    let day = number(&mut rest, 2..=2, 1..=31)?;
    skip(&mut rest, b'T')?;
    let hour = number(&mut rest, 1..=2, 0..=23)?;
    skip(&mut rest, b':')?;
    let minute = number(&mut rest, 2..=2, 0..=59)?;
    skip(&mut rest, b':')?;
    let second = number(&mut rest, 2..=2, 0..=59)?;
    let fraction = fraction(&mut rest);
    let offset = offset(&mut rest)?;
    if !rest.is_empty() {
        return None;
    }
    let date = jiff::civil::Date::new(
        year.try_into().ok()?,
        month.try_into().ok()?,
        day.try_into().ok()?,
    )
    .ok()?;
    let days = date.since(jiff::civil::date(1970, 1, 1)).ok()?.get_days();
    let seconds = i128::from(days) * 86_400 + ((hour * 60 + minute) * 60 + second - offset);
    Some(seconds * SECOND + fraction)
}

/// Takes a number with as many digits as `length` allows.
fn number(
    rest: &mut &[u8],
    length: RangeInclusive<usize>,
    range: RangeInclusive<i128>,
) -> Option<i128> {
    let digits = rest
        .iter()
        .take(*length.end())
        .take_while(|byte| byte.is_ascii_digit())
        .count();
    if !length.contains(&digits) {
        return None;
    }
    let (number, after) = rest.split_at(digits);
    *rest = after;
    let value = number
        .iter()
        .fold(0, |value, digit| value * 10 + i128::from(digit - b'0'));
    range.contains(&value).then_some(value)
}

fn skip(rest: &mut &[u8], expected: u8) -> Option<()> {
    let (first, after) = rest.split_first()?;
    *rest = after;
    (*first == expected).then_some(())
}

/// Takes the part after the seconds, if there is one, and returns its nanoseconds.
fn fraction(rest: &mut &[u8]) -> i128 {
    let [b'.' | b',', digits @ ..] = *rest else {
        return 0;
    };
    let length = digits
        .iter()
        .take_while(|byte| byte.is_ascii_digit())
        .count();
    if length == 0 {
        return 0;
    }
    let (digits, after) = digits.split_at(length);
    *rest = after;
    (0..9).fold(0, |value, index| {
        value * 10
            + digits
                .get(index)
                .map_or(0, |digit| i128::from(digit - b'0'))
    })
}

/// Takes the zone, and returns its seconds east of UTC.
fn offset(rest: &mut &[u8]) -> Option<i128> {
    let (sign, after) = rest.split_first()?;
    *rest = after;
    let sign = match sign {
        b'Z' => return Some(0),
        b'+' => 1,
        b'-' => -1,
        _ => return None,
    };
    let hours = number(rest, 2..=2, 0..=24)?;
    skip(rest, b':')?;
    let minutes = number(rest, 2..=2, 0..=60)?;
    Some(sign * (hours * 60 + minutes) * 60)
}

/// A text in quotes, as Go's `%q` writes it.
pub(super) fn quoted(text: &str) -> String {
    let mut quoted = String::from("\"");
    for character in text.chars() {
        let code = u32::from(character);
        let written = match character {
            '"' | '\\' => write!(quoted, "\\{character}"),
            '\u{7}' => write!(quoted, "\\a"),
            '\u{8}' => write!(quoted, "\\b"),
            '\u{c}' => write!(quoted, "\\f"),
            '\n' => write!(quoted, "\\n"),
            '\r' => write!(quoted, "\\r"),
            '\t' => write!(quoted, "\\t"),
            '\u{b}' => write!(quoted, "\\v"),
            _ if code < 0x20 || code == 0x7f => write!(quoted, "\\x{code:02x}"),
            _ if !is_shown(character) && code > 0xffff => write!(quoted, "\\U{code:08x}"),
            _ if !is_shown(character) => write!(quoted, "\\u{code:04x}"),
            _ => write!(quoted, "{character}"),
        };
        written.expect("a String takes every text");
    }
    quoted.push('"');
    quoted
}

fn is_shown(character: char) -> bool {
    character == ' ' || !character.is_whitespace() && character.escape_debug().count() == 1
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(text: &str) -> Option<i128> {
        nanoseconds(text)
    }

    #[test]
    fn times_are_the_ones_of_go() {
        let whole = 1_798_575_247 * SECOND;
        assert_eq!(at("2026-12-29T20:14:07Z"), Some(whole));
        assert_eq!(at("2026-12-29T21:14:07+01:00"), Some(whole));
        assert_eq!(at("2026-12-29T14:44:07-05:30"), Some(whole));
        assert_eq!(at("2026-12-29T20:14:07.5Z"), Some(whole + SECOND / 2));
        assert_eq!(at("2026-12-29T20:14:07,25Z"), Some(whole + SECOND / 4));
        assert_eq!(
            at("2026-12-29T20:14:07.1234567899Z"),
            Some(whole + 123_456_789)
        );
        assert_eq!(at("2026-12-29T8:14:07Z"), Some(whole - 12 * 3600 * SECOND));
        assert_eq!(at("1969-12-31T23:59:59Z"), Some(-SECOND));
    }

    #[test]
    fn other_texts_are_no_times() {
        for text in [
            "",
            "now",
            "2026-12-29",
            "2026-12-29 20:14:07Z",
            "2026-12-29t20:14:07z",
            "2026-02-29T20:14:07Z",
            "2026-13-01T20:14:07Z",
            "2026-12-29T24:00:00Z",
            "2026-12-29T20:14:60Z",
            "2026-12-29T20:14:07",
            "2026-12-29T20:14:07.Z",
            "2026-12-29T20:14:07+1:00",
            "2026-12-29T20:14:07+0100",
            "2026-12-29T20:14:07Z ",
        ] {
            assert_eq!(at(text), None, "{text}");
        }
    }

    #[test]
    fn a_quoted_text_is_the_one_of_go() {
        assert_eq!(
            quoted("a \"b\" \\ \n\t\u{1}\u{7f}"),
            r#""a \"b\" \\ \n\t\x01\x7f""#
        );
        assert_eq!(
            quoted("é♯\u{a0}\u{200b}\u{e0001}"),
            r#""é♯\u00a0\u200b\U000e0001""#
        );
    }
}
