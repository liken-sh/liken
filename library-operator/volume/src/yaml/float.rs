//! How a number with a fraction is written: with as few digits as it needs, and
//! with an exponent outside of 0.0001 to 999,999.

/// The text for a number that Rust wrote with an exponent, as in `1.5e0`.
pub(crate) fn written(scientific: &str) -> String {
    let (sign, number) = match scientific.strip_prefix('-') {
        Some(number) => ("-", number),
        None => ("", scientific),
    };
    let Some((digits, exponent)) = number.split_once('e') else {
        return if number == "inf" {
            format!("{sign}.inf")
        } else {
            ".nan".into()
        };
    };
    let Ok(exponent) = exponent.parse::<i32>() else {
        return scientific.to_owned();
    };
    let digits = digits.replace('.', "");
    if !(-4..6).contains(&exponent) {
        return with_exponent(sign, &digits, exponent);
    }
    let point = usize::try_from(exponent + 1).unwrap_or(0);
    if exponent < 0 {
        let zeros = "0".repeat(usize::try_from(-exponent - 1).unwrap_or(0));
        format!("{sign}0.{zeros}{digits}")
    } else if digits.len() <= point {
        format!("{sign}{digits:0<point$}")
    } else {
        format!("{sign}{}.{}", &digits[..point], &digits[point..])
    }
}

fn with_exponent(sign: &str, digits: &str, exponent: i32) -> String {
    let (first, rest) = digits.split_at(1);
    let point = if rest.is_empty() { "" } else { "." };
    let direction = if exponent < 0 { '-' } else { '+' };
    format!(
        "{sign}{first}{point}{rest}e{direction}{:02}",
        exponent.abs()
    )
}
