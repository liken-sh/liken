//! Writes the lines of the log, as every program of midi-operator does.

use std::fmt::Write;
use std::time::{SystemTime, UNIX_EPOCH};

use unicode_properties::{GeneralCategoryGroup, UnicodeGeneralCategory};

pub fn info(message: &str, values: &[(&str, &dyn ToString)]) {
    write("INFO", message, values);
}

pub fn warn(message: &str, values: &[(&str, &dyn ToString)]) {
    write("WARN", message, values);
}

pub fn error(message: &str, values: &[(&str, &dyn ToString)]) {
    write("ERROR", message, values);
}

fn write(level: &str, message: &str, values: &[(&str, &dyn ToString)]) {
    let mut line = format!("level={level} msg={}", value(message));
    for (name, each) in values {
        let _ = write!(line, " {name}={}", value(&each.to_string()));
    }
    #[cfg(any(test, feature = "room"))]
    if crate::room::keep(&line) {
        return;
    }
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    eprintln!("time={} {line}", moment(now.as_millis() as i64));
}

/// Writes a time as 2026-12-31T10:00:00.000Z, from its milliseconds since 1970.
fn moment(milliseconds: i64) -> String {
    let (days, of_day) = (
        milliseconds.div_euclid(86_400_000),
        milliseconds.rem_euclid(86_400_000),
    );
    // The years count from March, so a leap day is the last one. 400 years have
    // 146097 days.
    let day = days + 719_468;
    let (era, day) = (day.div_euclid(146_097), day.rem_euclid(146_097));
    let year = (day - day / 1460 + day / 36_524 - day / 146_096) / 365;
    let day = day - (365 * year + year / 4 - year / 100);
    let month = (5 * day + 2) / 153;
    let day = day - (153 * month + 2) / 5 + 1;
    let month = if month < 10 { month + 3 } else { month - 9 };
    let year = era * 400 + year + i64::from(month <= 2);
    let (hour, minute) = (of_day / 3_600_000, of_day / 60_000 % 60);
    let (second, rest) = (of_day / 1000 % 60, of_day % 1000);
    format!("{year:04}-{month:02}-{day:02}T{hour:02}:{minute:02}:{second:02}.{rest:03}Z")
}

fn value(text: &str) -> String {
    let plain = |each: char| {
        each != '"' && each != '=' && each != ' ' && each != '\\' && is_printable(each)
    };
    if !text.is_empty() && text.chars().all(plain) {
        text.to_owned()
    } else {
        quoted(text)
    }
}

/// Writes a text in quotes, with what nobody can see as its number.
pub fn quoted(text: &str) -> String {
    let mut to = String::from("\"");
    for each in text.chars() {
        match each {
            '"' | '\\' => to.extend(['\\', each]),
            '\n' => to.push_str("\\n"),
            '\r' => to.push_str("\\r"),
            '\t' => to.push_str("\\t"),
            '\x07' => to.push_str("\\a"),
            '\x08' => to.push_str("\\b"),
            '\x0b' => to.push_str("\\v"),
            '\x0c' => to.push_str("\\f"),
            _ if is_printable(each) => to.push(each),
            '\0'..='\x7f' => drop(write!(to, "\\x{:02x}", each as u32)),
            '\u{80}'..='\u{ffff}' => drop(write!(to, "\\u{:04x}", each as u32)),
            _ => drop(write!(to, "\\U{:08x}", each as u32)),
        }
    }
    to.push('"');
    to
}

/// Writes a letter as [`quoted`] does, in single quotes.
pub fn quoted_letter(letter: char) -> String {
    match letter {
        '\'' => r"'\''".into(),
        '"' => "'\"'".into(),
        _ => format!(
            "'{}'",
            quoted(letter.encode_utf8(&mut [0; 4])).trim_matches('"')
        ),
    }
}

/// Writes the arguments of a program.
pub fn quoted_list(texts: &[String]) -> String {
    format!(
        "[{}]",
        texts
            .iter()
            .map(|text| quoted(text))
            .collect::<Vec<_>>()
            .join(" ")
    )
}

fn is_printable(each: char) -> bool {
    use GeneralCategoryGroup::{Letter, Mark, Number, Punctuation, Symbol};
    each == ' '
        || matches!(
            each.general_category_group(),
            Letter | Mark | Number | Punctuation | Symbol
        )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn moments_have_the_date_of_the_calendar() {
        for (milliseconds, want) in [
            (0, "1970-01-01T00:00:00.000Z"),
            (951_782_400_000, "2000-02-29T00:00:00.000Z"),
            (1_798_736_461_007, "2026-12-31T17:01:01.007Z"),
            (4_107_542_399_999, "2100-02-28T23:59:59.999Z"),
            (4_107_542_400_000, "2100-03-01T00:00:00.000Z"),
        ] {
            assert_eq!(moment(milliseconds), want);
        }
    }

    #[test]
    fn a_value_has_quotes_when_it_needs_them() {
        for (text, want) in [
            ("4/4", "4/4"),
            ("", r#""""#),
            ("two words", r#""two words""#),
            ("a=b", r#""a=b""#),
            ("it's", "it's"),
            ("say \"so\"\n", r#""say \"so\"\n""#),
            (
                "bell\x07\x01\u{85}\u{200b}\u{e0001}",
                r#""bell\a\x01\u0085\u200b\U000e0001""#,
            ),
            ("é", "é"),
            ("e\u{301}", "e\u{301}"),
        ] {
            assert_eq!(value(text), want);
        }
    }
}
