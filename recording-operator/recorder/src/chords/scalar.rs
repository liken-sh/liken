//! A text as the value of a line in a YAML file, with quotes where it needs them.
//!
//! `chords.yaml` has one line for each chord, so this program writes the lines itself. The quotes
//! are the ones of go-yaml, which wrote these files before.

/// Texts that are no texts without quotes, in YAML 1.1.
const WORDS: [&str; 33] = [
    "y", "Y", "yes", "Yes", "YES", "true", "True", "TRUE", "on", "On", "ON", "n", "N", "no", "No",
    "NO", "false", "False", "FALSE", "off", "Off", "OFF", "", "~", "null", "Null", "NULL", ".nan",
    ".NaN", ".NAN", ".inf", ".Inf", ".INF",
];

/// Writes a text of one line.
pub fn scalar(text: &str) -> String {
    if is_other(text) || text.contains(['\n', '\r', '\u{85}', '\u{2028}', '\u{2029}']) {
        return double_quoted(text);
    }
    if text.chars().any(|each| !is_printable(each)) {
        return double_quoted(text);
    }
    if can_be_plain(text) {
        text.to_owned()
    } else {
        format!("'{}'", text.replace('\'', "''"))
    }
}

/// Whether a reader would take the text for a number, a time, or another value.
fn is_other(text: &str) -> bool {
    let unsigned = text.strip_prefix(['+', '-']).unwrap_or(text);
    WORDS.contains(&text)
        || matches!(unsigned, ".inf" | ".Inf" | ".INF")
        || is_number(text)
        || is_time(text)
        || is_base_60(unsigned)
}

fn is_number(text: &str) -> bool {
    if text.starts_with('.') {
        // An underscore is only right between two digits here.
        let mut parts = text.split('_').peekable();
        let is_digit = |each: Option<char>| each.is_some_and(|each| each.is_ascii_digit());
        while let Some(part) = parts.next() {
            if parts.peek().is_some_and(|next| {
                !is_digit(part.chars().next_back()) || !is_digit(next.chars().next())
            }) {
                return false;
            }
        }
        return is_float(&text.replace('_', ""));
    }
    if !text.starts_with(|each: char| each.is_ascii_digit() || "+-".contains(each)) {
        return false;
    }
    let plain = text.replace('_', "");
    let digits = plain.strip_prefix(['+', '-']).unwrap_or(&plain);
    let is_signed = digits.len() < plain.len();
    let whole = |digits: &str, base| {
        let is_digits = !digits.is_empty() && digits.chars().all(|each| each.is_digit(base));
        let most = if !is_signed {
            u64::MAX
        } else if plain.starts_with('-') {
            1 << 63
        } else {
            (1 << 63) - 1
        };
        is_digits && u64::from_str_radix(digits, base).is_ok_and(|value| value <= most)
    };
    let lower = digits.to_ascii_lowercase();
    // go-yaml takes 0b-1 for a number too.
    let inner = plain
        .strip_prefix("0b")
        .and_then(|rest| rest.strip_prefix(['+', '-']));
    if inner.is_some_and(|digits| whole(digits, 2)) {
        return true;
    }
    [("0x", 16), ("0o", 8), ("0b", 2)]
        .into_iter()
        .any(|(start, base)| {
            lower
                .strip_prefix(start)
                .is_some_and(|digits| whole(digits, base))
        })
        || is_float(&plain)
}

/// Whether it's digits with at most one point and an exponent, and a number that fits.
fn is_float(text: &str) -> bool {
    let unsigned = text.strip_prefix(['+', '-']).unwrap_or(text);
    unsigned.starts_with(|each: char| each.is_ascii_digit() || each == '.')
        && unsigned
            .chars()
            .all(|each| each.is_ascii_digit() || ".eE+-".contains(each))
        && text.parse::<f64>().is_ok_and(f64::is_finite)
}

/// Whether it's a number such as 1:30, which is 90 in YAML 1.1.
fn is_base_60(unsigned: &str) -> bool {
    let mut parts = unsigned.split(':');
    let first = parts.next().unwrap_or_default();
    let rest: Vec<&str> = parts.collect();
    let is_sixty = |part: &str| {
        let is_digits = part.chars().all(|each| each.is_ascii_digit());
        is_digits && (part.len() == 1 || part.len() == 2 && part < "60")
    };
    let Some((last, middle)) = rest.split_last() else {
        return false;
    };
    let (last, fraction) = last.split_once('.').unwrap_or((last, ""));
    first.starts_with(|each: char| each.is_ascii_digit())
        && first
            .chars()
            .all(|each| each.is_ascii_digit() || each == '_')
        && middle.iter().all(|part| is_sixty(part))
        && is_sixty(last)
        && fraction
            .chars()
            .all(|each| each.is_ascii_digit() || each == '_')
}

/// Whether it's a day, such as 2026-12-31, or a time of one.
fn is_time(text: &str) -> bool {
    let day_ends = text.find(['T', 't', ' ']).unwrap_or(text.len());
    let (day, time) = text.split_at(day_ends);
    let mut parts = day.split('-');
    let (year, month, date) = (parts.next(), parts.next(), parts.next());
    let number = |part: Option<&str>, longest: usize| {
        let part = part.filter(|part| {
            (1..=longest).contains(&part.len()) && part.bytes().all(|each| each.is_ascii_digit())
        });
        part.and_then(|part| part.parse::<i16>().ok())
    };
    let (Some(year_number), Some(month), Some(date)) =
        (number(year, 4), number(month, 2), number(date, 2))
    else {
        return false;
    };
    year.is_some_and(|year| year.len() == 4)
        && parts.next().is_none()
        && jiff::civil::Date::new(year_number, month as i8, date as i8).is_ok()
        && (time.is_empty() || is_time_of_day(time))
}

/// Whether it's a time after the day, such as `T19:15:00Z` or ` 19:15:00`.
fn is_time_of_day(text: &str) -> bool {
    let (separator, text) = text.split_at(1);
    let zone = text.find(['Z', '+', '-']).unwrap_or(text.len());
    let (time, zone) = text.split_at(zone);
    let is_below = |part: &str, most: u32, shortest: usize| {
        (shortest..=2).contains(&part.len())
            && part.bytes().all(|each| each.is_ascii_digit())
            && part.parse().is_ok_and(|value: u32| value < most)
    };
    let has_zone = match zone.strip_prefix(['+', '-']) {
        Some(offset) => offset
            .split_once(':')
            .is_some_and(|(hours, minutes)| is_below(hours, 25, 2) && is_below(minutes, 61, 2)),
        None => zone == "Z",
    };
    let (time, fraction) = time.split_once(['.', ',']).unwrap_or((time, "0"));
    let parts: Vec<&str> = time.split(':').collect();
    let [hours, minutes, seconds] = parts[..] else {
        return false;
    };
    (if separator == " " {
        zone.is_empty()
    } else {
        has_zone
    }) && is_below(hours, 24, 1)
        && is_below(minutes, 60, 1)
        && is_below(seconds, 60, 1)
        && !fraction.is_empty()
        && fraction.bytes().all(|each| each.is_ascii_digit())
}

fn can_be_plain(text: &str) -> bool {
    let starts_with_sign = text.starts_with([
        '#', ',', '[', ']', '{', '}', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`',
    ]);
    let starts_alone = text.starts_with(['?', ':', '-'])
        && text[1..]
            .chars()
            .next()
            .is_none_or(|each| each == ' ' || each == '\t');
    !(text.starts_with("---")
        || text.starts_with("...")
        || starts_with_sign
        || starts_alone
        || text.starts_with(' ')
        || text.ends_with([' ', ':'])
        || text.contains(": ")
        || text.contains(" #"))
}

/// Whether go-yaml writes the character as it is.
fn is_printable(each: char) -> bool {
    matches!(each, ' '..='~' | '\u{a0}'..='\u{ffff}')
        && !matches!(each, '\u{feff}' | '\u{fffe}' | '\u{ffff}')
}

fn double_quoted(text: &str) -> String {
    let mut out = String::from('"');
    for each in text.chars() {
        let code = u32::from(each);
        match each {
            '\0' => out.push_str("\\0"),
            '\x07' => out.push_str("\\a"),
            '\x08' => out.push_str("\\b"),
            '\t' => out.push_str("\\t"),
            '\n' => out.push_str("\\n"),
            '\x0b' => out.push_str("\\v"),
            '\x0c' => out.push_str("\\f"),
            '\r' => out.push_str("\\r"),
            '\x1b' => out.push_str("\\e"),
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\u{85}' => out.push_str("\\N"),
            '\u{2028}' => out.push_str("\\L"),
            '\u{2029}' => out.push_str("\\P"),
            _ if is_printable(each) => out.push(each),
            _ if code <= 0xff => out.push_str(&format!("\\x{code:02X}")),
            _ if code <= 0xffff => out.push_str(&format!("\\u{code:04X}")),
            _ => out.push_str(&format!("\\U{code:08X}")),
        }
    }
    out.push('"');
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Each value is what go-yaml writes.
    #[test]
    fn a_text_has_quotes_when_it_needs_them() {
        for (text, want) in [
            ("tuesday-practice", "tuesday-practice"),
            ("C/G", "C/G"),
            ("F#", "F#"),
            ("own 1", "own 1"),
            ("2026-12-21-1915", "2026-12-21-1915"),
            ("2026-12-21", "\"2026-12-21\""),
            ("2026-13-21", "2026-13-21"),
            ("2026-12-21t19:15:00Z", "\"2026-12-21t19:15:00Z\""),
            ("1915", "\"1915\""),
            ("1e3", "\"1e3\""),
            ("1e999", "1e999"),
            ("0x1f", "\"0x1f\""),
            ("0x", "0x"),
            ("0b-0", "\"0b-0\""),
            ("0b-2", "0b-2"),
            ("1_000", "\"1_000\""),
            (".5", "\".5\""),
            (".1_000", "\".1_000\""),
            (".1_", ".1_"),
            ("-.inf", "\"-.inf\""),
            ("1:30", "\"1:30\""),
            ("1:75", "1:75"),
            ("no", "\"no\""),
            ("<<", "<<"),
            ("", "\"\""),
            ("-", "'-'"),
            ("- a", "'- a'"),
            ("-a", "-a"),
            ("a: b", "'a: b'"),
            ("a:b", "a:b"),
            ("a #b", "'a #b'"),
            ("it's", "it's"),
            ("'s", "'''s'"),
            (" a", "' a'"),
            ("größe", "größe"),
            ("🎸", "\"\\U0001F3B8\""),
            ("a\tb", "\"a\\tb\""),
            ("a\\\u{1}", "\"a\\\\\\x01\""),
        ] {
            assert_eq!(scalar(text), want, "{text:?}");
        }
    }
}
