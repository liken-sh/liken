//! The environment of the container, which is where a mode has its settings from.

use std::collections::BTreeMap;
use std::time::Duration;

/// The variables of one process. A test makes its own.
#[derive(Clone, Default)]
pub struct Environment(BTreeMap<String, String>);

impl Environment {
    /// Reads the environment of this process. A variable that is no text is left out.
    pub fn of_the_process() -> Self {
        Environment(
            std::env::vars_os()
                .filter_map(|(name, value)| {
                    Some((name.into_string().ok()?, value.into_string().ok()?))
                })
                .collect(),
        )
    }

    /// Returns the value, which is empty for a variable that is not set.
    pub fn text(&self, name: &str) -> &str {
        self.given(name).unwrap_or_default()
    }

    /// Returns the value of a variable that is set, also when it is empty.
    pub fn given(&self, name: &str) -> Option<&str> {
        self.0.get(name).map(String::as_str)
    }

    /// Returns the value of a variable that the mode can't do without.
    pub fn required(&self, name: &str, what: &str) -> Result<&str, String> {
        match self.text(name) {
            "" => Err(format!("{name} is unset, and it must name {what}")),
            value => Ok(value),
        }
    }

    /// Returns the names of a list with commas, without spaces and empty names.
    pub fn names(&self, name: &str) -> Vec<String> {
        let names = self.text(name).split(',').map(str::trim);
        names
            .filter(|name| !name.is_empty())
            .map(str::to_string)
            .collect()
    }

    /// Returns the strings of a JSON list, and nothing for a value that is no such list.
    pub fn json_names(&self, name: &str) -> Vec<String> {
        serde_json::from_str(self.text(name)).unwrap_or_default()
    }

    /// Returns a time such as `30m`, and the default for a value that is no time above zero.
    pub fn duration(&self, name: &str, default: Duration) -> Duration {
        duration(self.text(name))
            .filter(|time| !time.is_zero())
            .unwrap_or(default)
    }
}

impl FromIterator<(String, String)> for Environment {
    fn from_iter<T: IntoIterator<Item = (String, String)>>(variables: T) -> Self {
        Environment(variables.into_iter().collect())
    }
}

impl<const N: usize> From<[(&str, &str); N]> for Environment {
    fn from(variables: [(&str, &str); N]) -> Self {
        let owned = variables.map(|(name, value)| (name.to_string(), value.to_string()));
        Environment(owned.into())
    }
}

/// Reads a time as Go's time.ParseDuration does, such as `1h30m` or `1.5s`. The operator writes
/// them that way.
fn duration(text: &str) -> Option<Duration> {
    let text = text.strip_prefix('+').unwrap_or(text);
    if text == "0" {
        return Some(Duration::ZERO);
    }
    let (mut rest, mut total) = (text, Duration::ZERO);
    while !rest.is_empty() {
        let digits = rest.find(|c: char| !c.is_ascii_digit() && c != '.')?;
        let number: f64 = rest[..digits].parse().ok()?;
        let after = &rest[digits..];
        let unit = after
            .find(|c: char| c.is_ascii_digit() || c == '.')
            .unwrap_or(after.len());
        let seconds = match &after[..unit] {
            "h" => 3600.0,
            "m" => 60.0,
            "s" => 1.0,
            "ms" => 1e-3,
            "us" | "µs" | "μs" => 1e-6,
            "ns" => 1e-9,
            _ => return None,
        };
        total = total.checked_add(Duration::try_from_secs_f64(number * seconds).ok()?)?;
        rest = &after[unit..];
    }
    (!text.is_empty()).then_some(total)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_duration_is_read_as_the_operator_writes_it() {
        for (text, seconds) in [
            ("30m", Some(1800.0)),
            ("1h30m", Some(5400.0)),
            ("1m30.5s", Some(90.5)),
            ("250ms", Some(0.25)),
            ("0", Some(0.0)),
            ("+2s", Some(2.0)),
            ("", None),
            ("-5s", None),
            ("5", None),
            ("5 s", None),
            ("s", None),
            ("1d", None),
        ] {
            let want = seconds.map(Duration::from_secs_f64);
            assert_eq!(duration(text), want, "{text:?}");
        }
    }

    #[test]
    fn a_time_that_is_none_takes_the_default() {
        let default = Duration::from_secs(7);
        let held = Environment::from([("GOOD", "2s"), ("ZERO", "0s"), ("BAD", "soon")]);
        assert_eq!(held.duration("GOOD", default), Duration::from_secs(2));
        for name in ["ZERO", "BAD", "UNSET"] {
            assert_eq!(held.duration(name, default), default, "{name}");
        }
    }

    #[test]
    fn a_list_has_its_names() {
        let held = Environment::from([
            ("LIST", " art,, nfo ,"),
            ("JSON", r#"["A, B","C"]"#),
            ("BAD", "[1]"),
        ]);
        assert_eq!(held.names("LIST"), ["art", "nfo"]);
        assert_eq!(held.json_names("JSON"), ["A, B", "C"]);
        assert!(held.json_names("BAD").is_empty());
        assert!(held.names("UNSET").is_empty());
    }

    #[test]
    fn a_required_variable_says_what_it_names() {
        let held = Environment::from([("ROOT", "/films"), ("EMPTY", "")]);
        assert_eq!(held.required("ROOT", "a folder"), Ok("/films"));
        assert_eq!(
            held.required("EMPTY", "a folder"),
            Err("EMPTY is unset, and it must name a folder".to_string())
        );
        assert_eq!(held.given("EMPTY"), Some(""));
        assert_eq!(held.given("UNSET"), None);
    }

    #[test]
    fn the_process_has_an_environment() {
        assert!(!Environment::of_the_process().text("PATH").is_empty());
    }
}
