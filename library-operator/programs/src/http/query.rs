//! The query of an address.

/// Returns the query of these parameters, sorted by their names. The servers of the tests and the
/// caches of the providers see one address for one question.
pub fn query(parameters: &[(&str, &str)]) -> String {
    let mut sorted = parameters.to_vec();
    sorted.sort_by_key(|(name, _)| *name);
    let pairs: Vec<_> = sorted
        .iter()
        .map(|(name, value)| format!("{}={}", escaped(name), escaped(value)))
        .collect();
    pairs.join("&")
}

/// Writes a text as a query has it, with `+` for a space.
pub fn escaped(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for byte in text.bytes() {
        match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(byte.into())
            }
            b' ' => out.push('+'),
            _ => out.push_str(&format!("%{byte:02X}")),
        }
    }
    out
}

/// Escapes what a request can't have in its address, such as the space that a person wrote there.
/// What is escaped already stays as it is.
pub(crate) fn sendable(address: &str) -> String {
    let mut out = String::with_capacity(address.len());
    for byte in address.bytes() {
        if byte.is_ascii_graphic() && !b"\"<>\\^`{|}".contains(&byte) {
            out.push(byte.into());
        } else {
            out.push_str(&format!("%{byte:02X}"));
        }
    }
    out
}

/// Adds one parameter to an address, in its place among those that are there.
pub(super) fn with(address: &str, name: &str, value: &str) -> String {
    let (before, held) = address.split_once('?').unwrap_or((address, ""));
    let mut pairs: Vec<_> = held
        .split('&')
        .filter(|pair| !pair.is_empty())
        .map(str::to_string)
        .collect();
    pairs.push(format!("{}={}", escaped(name), escaped(value)));
    pairs.sort_by(|one, other| one.split('=').next().cmp(&other.split('=').next()));
    format!("{before}?{}", pairs.join("&"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_query_is_sorted_and_escaped() {
        assert_eq!(
            query(&[("year", "1982"), ("query", "The Lóng & Short~")]),
            "query=The+L%C3%B3ng+%26+Short~&year=1982"
        );
        assert_eq!(query(&[]), "");
    }

    #[test]
    fn an_address_has_only_what_a_request_can_have() {
        for (written, sent) in [
            (
                "http://one.example/a b/é?q=<1>&r=%20",
                "http://one.example/a%20b/%C3%A9?q=%3C1%3E&r=%20",
            ),
            ("http://user:word@[::1]:80/x", "http://user:word@[::1]:80/x"),
        ] {
            assert_eq!(sendable(written), sent);
        }
    }

    #[test]
    fn a_parameter_finds_its_place() {
        assert_eq!(
            with("https://example.org/a", "key", "1"),
            "https://example.org/a?key=1"
        );
        assert_eq!(
            with("https://example.org/a?b=2&z=3", "key", "1"),
            "https://example.org/a?b=2&key=1&z=3"
        );
    }
}
