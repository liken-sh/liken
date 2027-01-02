//! The numbers in a document. A number that one element holds decides whether
//! the whole file can be read, so these take the texts that the catalog's files
//! were read with, and no others.

/// A whole number, with a sign or without one.
pub(crate) fn whole(text: &str) -> Option<i64> {
    text.parse().ok()
}

/// `true` or `false`, in the spellings that a person uses for them.
pub(crate) fn truth(text: &str) -> Option<bool> {
    match text {
        "1" | "t" | "T" | "true" | "TRUE" | "True" => Some(true),
        "0" | "f" | "F" | "false" | "FALSE" | "False" => Some(false),
        _ => None,
    }
}

/// A number with a fraction. It can be `inf` or `nan`, it can have a `_`
/// between two digits, and it can be hexadecimal with an exponent, such as
/// `0x1p4`. A number that is too large is none.
pub(crate) fn decimal(text: &str) -> Option<f64> {
    let unsigned = text.strip_prefix(['+', '-']).unwrap_or(text);
    if ["inf", "infinity"]
        .iter()
        .any(|word| unsigned.eq_ignore_ascii_case(word))
    {
        return text.parse().ok();
    }
    if text.eq_ignore_ascii_case("nan") {
        return Some(f64::NAN);
    }
    let prefix = unsigned
        .get(..2)
        .is_some_and(|start| start.eq_ignore_ascii_case("0x"));
    if !separated(unsigned, prefix) {
        return None;
    }
    let digits = unsigned.replace('_', "");
    let value = if prefix {
        hexadecimal(&digits[2..])?
    } else if !digits
        .bytes()
        .all(|byte| byte.is_ascii_digit() || matches!(byte, b'.' | b'e' | b'E' | b'+' | b'-'))
        || digits.starts_with(['+', '-'])
    {
        return None;
    } else {
        digits.parse().ok()?
    };
    let signed: f64 = if text.starts_with('-') { -value } else { value };
    signed.is_finite().then_some(signed)
}

// Each `_` has a digit on both sides, or the `0x` before it.
fn separated(number: &str, hexadecimal: bool) -> bool {
    let digit = |byte: Option<&u8>| match byte {
        Some(byte) if hexadecimal => byte.is_ascii_hexdigit() || matches!(byte, b'x' | b'X'),
        Some(byte) => byte.is_ascii_digit(),
        None => false,
    };
    let bytes = number.as_bytes();
    bytes.iter().enumerate().all(|(at, byte)| {
        *byte != b'_' || at > 0 && digit(bytes.get(at - 1)) && digit(bytes.get(at + 1))
    })
}

// The digits after `0x`. The exponent is a power of two, and it has to be there.
fn hexadecimal(number: &str) -> Option<f64> {
    let (digits, exponent) = number.split_once(['p', 'P'])?;
    let unsigned = exponent.strip_prefix(['+', '-']).unwrap_or(exponent);
    if unsigned.is_empty() || !unsigned.bytes().all(|byte| byte.is_ascii_digit()) {
        return None;
    }
    // An exponent with more digits than an i32 has is as good as any large one.
    let size: i32 = unsigned.parse().unwrap_or(i32::MAX).min(100_000);
    let mut power = if exponent.starts_with('-') {
        -size
    } else {
        size
    };
    let (whole, fraction) = digits.split_once('.').unwrap_or((digits, ""));
    if whole.is_empty() && fraction.is_empty() {
        return None;
    }
    let mut value = 0u64;
    for (at, digit) in whole.chars().chain(fraction.chars()).enumerate() {
        let digit = u64::from(digit.to_digit(16)?);
        if value >> 60 == 0 {
            value = value << 4 | digit;
        } else {
            // The lowest bit says that something followed, for the rounding.
            value |= u64::from(digit != 0);
            power += 4;
        }
        if at >= whole.len() {
            power -= 4;
        }
    }
    // In two steps, because one power alone can be out of range.
    let half = power / 2;
    Some(value as f64 * 2f64.powi(half) * 2f64.powi(power - half))
}

#[cfg(test)]
mod tests {
    use super::{decimal, truth, whole};

    #[test]
    fn whole_numbers() {
        assert_eq!(whole("+12"), Some(12));
        assert_eq!(whole("-0"), Some(0));
        assert_eq!(whole("1.0"), None);
        assert_eq!(whole("9223372036854775808"), None);
    }

    #[test]
    fn truths() {
        assert_eq!(truth("True"), Some(true));
        assert_eq!(truth("f"), Some(false));
        assert_eq!(truth("yes"), None);
    }

    #[test]
    fn numbers_with_a_fraction() {
        for (text, number) in [
            ("7.5", 7.5),
            ("+7.", 7.0),
            ("-.5", -0.5),
            ("1e3", 1000.0),
            ("1e-400", 0.0),
            ("-Inf", f64::NEG_INFINITY),
            ("infinity", f64::INFINITY),
            ("1_000", 1000.0),
            (".5e1_0", 5e9),
            ("0x1p4", 16.0),
            ("0x_1.8P+1", 3.0),
            ("-0x10p-4", -1.0),
            ("0x1.00000000000008000001p0", 1.0000000000000002),
        ] {
            assert_eq!(decimal(text), Some(number), "{text}");
        }
        assert!(decimal("NaN").is_some_and(f64::is_nan));
    }

    #[test]
    fn what_is_no_number() {
        for text in [
            "",
            "+",
            ".",
            "+nan",
            "1e",
            "1e400",
            "-1e400",
            "1,5",
            "++1",
            "1_",
            "_1",
            "1__0",
            "1_.5",
            "0x1",
            "0x1p",
            "0xp1",
            "0x1p+",
            "0xgp1",
            "0x1p1.5",
            "infin",
            "1f",
            "0x1p99999999999",
            "é1",
        ] {
            assert_eq!(decimal(text), None, "{text}");
        }
    }
}
