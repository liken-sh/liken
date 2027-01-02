//! What a scalar without quotes means. It is YAML 1.2 with some of 1.1.

use crate::time::Time;

#[derive(Clone, Copy, Debug, PartialEq)]
pub(crate) enum Plain {
    Null,
    Bool(bool),
    Int(i64),
    /// A whole number that is too large for a field.
    Large(u64),
    Float(f64),
    Time(Time),
    Text,
    /// It is a list or a map.
    None,
}

impl Plain {
    pub(super) fn tag(self) -> &'static str {
        match self {
            Self::Null => "null",
            Self::Bool(_) => "bool",
            Self::Int(_) | Self::Large(_) => "int",
            Self::Float(_) => "float",
            Self::Time(_) => "timestamp",
            Self::Text | Self::None => "str",
        }
    }
}

pub(super) fn resolve(text: &str) -> Plain {
    match text {
        "" | "~" | "null" | "Null" | "NULL" => return Plain::Null,
        "true" | "True" | "TRUE" => return Plain::Bool(true),
        "false" | "False" | "FALSE" => return Plain::Bool(false),
        ".nan" | ".NaN" | ".NAN" => return Plain::Float(f64::NAN),
        ".inf" | ".Inf" | ".INF" | "+.inf" | "+.Inf" | "+.INF" => {
            return Plain::Float(f64::INFINITY);
        }
        "-.inf" | "-.Inf" | "-.INF" => return Plain::Float(f64::NEG_INFINITY),
        _ => {}
    }
    if text.starts_with('.') {
        return float(text).map_or(Plain::Text, Plain::Float);
    }
    if !text.starts_with(|c: char| c.is_ascii_digit() || c == '+' || c == '-') {
        return Plain::Text;
    }
    if let Some(time) = Time::parse_loosely(text) {
        return Plain::Time(time);
    }
    let number = text.replace('_', "");
    whole(&number)
        .or_else(|| float(&number).map(Plain::Float))
        .unwrap_or(Plain::Text)
}

// A whole number, also in base 2, 8, or 16. A 0 at the start means base 8.
fn whole(number: &str) -> Option<Plain> {
    let (negative, digits) = match number.as_bytes().first()? {
        b'-' => (true, &number[1..]),
        b'+' => (false, &number[1..]),
        _ => (false, number),
    };
    let lower = digits.get(..2).map(str::to_ascii_lowercase);
    let (digits, base) = match lower.as_deref() {
        Some("0x") => (&digits[2..], 16),
        Some("0b") => (&digits[2..], 2),
        Some("0o") => (&digits[2..], 8),
        Some(start) if start.starts_with('0') => (&digits[1..], 8),
        _ => (digits, 10),
    };
    // The function below would take a second sign.
    if !digits.starts_with(|c: char| c.is_ascii_alphanumeric()) {
        return None;
    }
    let size = u64::from_str_radix(digits, base).ok()?;
    let signed = if negative {
        0i64.checked_sub_unsigned(size)
    } else {
        i64::try_from(size).ok()
    };
    match signed {
        Some(value) => Some(Plain::Int(value)),
        None if !negative && !number.starts_with('+') => Some(Plain::Large(size)),
        None => None,
    }
}

fn float(number: &str) -> Option<f64> {
    // This leaves out words such as `infinity`, which Rust reads too.
    let digits = number.bytes().any(|byte| byte.is_ascii_digit());
    let written = number
        .bytes()
        .all(|byte| byte.is_ascii_digit() || b"+-.eE".contains(&byte));
    let value: f64 = (digits && written).then(|| number.parse().ok())??;
    value.is_finite().then_some(value)
}

/// Numbers in base 60, such as `1:30`, and words for true and false. YAML 1.1 had
/// them, so the writer puts such a text in quotes for an old reader.
pub(super) fn is_old_value(text: &str) -> bool {
    const WORDS: [&str; 16] = [
        "y", "Y", "yes", "Yes", "YES", "on", "On", "ON", "n", "N", "no", "No", "NO", "off", "Off",
        "OFF",
    ];
    WORDS.contains(&text) || is_base_60(text)
}

fn is_base_60(text: &str) -> bool {
    let number = text.strip_prefix(['+', '-']).unwrap_or(text);
    let mut parts = number.split(':');
    let first = parts.next().unwrap_or_default();
    let is_digit_or_line = |c: char| c.is_ascii_digit() || c == '_';
    if !first.starts_with(|c: char| c.is_ascii_digit()) || !first.chars().all(is_digit_or_line) {
        return false;
    }
    let mut rest: Vec<&str> = parts.collect();
    let Some(last) = rest.last_mut() else {
        return false;
    };
    if let Some((whole, fraction)) = last.split_once('.') {
        if !fraction.chars().all(is_digit_or_line) {
            return false;
        }
        *last = whole;
    }
    rest.iter().all(|part| match part.as_bytes() {
        [digit] => digit.is_ascii_digit(),
        [ten, digit] => (b'0'..=b'5').contains(ten) && digit.is_ascii_digit(),
        _ => false,
    })
}

/// A text in base 64, which is how a text that is not UTF-8 is written. It is the name of a file.
/// Its other bytes are replaced, because a file that no program can name must not cost the other
/// files of the folder their facts.
pub(super) fn binary(text: &str) -> Option<String> {
    let mut bytes = Vec::with_capacity(text.len());
    let (mut held, mut bits) = (0u32, 0);
    for byte in text.bytes().filter(|byte| !b"\r\n=".contains(byte)) {
        let digit = match byte {
            b'A'..=b'Z' => byte - b'A',
            b'a'..=b'z' => byte - b'a' + 26,
            b'0'..=b'9' => byte - b'0' + 52,
            b'+' => 62,
            b'/' => 63,
            _ => return None,
        };
        held = held << 6 | u32::from(digit);
        bits += 6;
        if bits >= 8 {
            bits -= 8;
            bytes.push(u8::try_from(held >> bits & 0xff).ok()?);
        }
    }
    Some(String::from_utf8_lossy(&bytes).into_owned())
}
