//! A time in a film as `H:MM:SS`, which the messages of a Play have. The store has seconds.

/// Reads `H:MM:SS` as seconds. The hours can have more digits. An empty text is
/// the start, and None is a text of another form.
pub fn parse(value: &str) -> Option<i64> {
    if value.is_empty() {
        return Some(0);
    }
    let mut parts = value.split(':');
    let mut seconds = 0i64;
    for _ in 0..3 {
        let number: i64 = parts.next()?.parse().ok()?;
        if number < 0 {
            return None;
        }
        seconds = seconds.checked_mul(60)?.checked_add(number)?;
    }
    parts.next().is_none().then_some(seconds)
}

/// Writes seconds as `H:MM:SS`.
pub fn format(seconds: i64) -> String {
    let seconds = seconds.max(0);
    format!(
        "{}:{:02}:{:02}",
        seconds / 3600,
        seconds / 60 % 60,
        seconds % 60
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_time_reads_as_seconds() {
        let cases = [
            ("", Some(0)),
            ("0:00:00", Some(0)),
            ("1:02:03", Some(3723)),
            ("100:00:01", Some(360_001)),
            ("0:0:90", Some(90)),
            ("02:03", None),
            ("1:2:3:4", None),
            ("1:-2:3", None),
            ("1:x:3", None),
            ("::", None),
            ("9223372036854775807:00:00", None),
        ];
        for (text, seconds) in cases {
            assert_eq!(parse(text), seconds, "{text:?}");
        }
    }

    #[test]
    fn seconds_read_back_from_their_text() {
        assert_eq!(format(-5), "0:00:00");
        for seconds in [0, 59, 60, 3599, 3600, 360_001] {
            assert_eq!(parse(&format(seconds)), Some(seconds));
        }
    }
}
