// A version compares in the same order as its fixed-width wire spelling.
// Old rows have only Unix seconds. Their Play name breaks the remaining
// tie, as it does for several rows of a single action.
use std::fmt;
use std::time::{SystemTime, UNIX_EPOCH};

#[derive(Clone, Copy, Default, Debug, Eq, PartialEq, Ord, PartialOrd)]
pub struct Version {
    pub(crate) millis: u64,
    pub(crate) counter: u32,
    pub(crate) origin: u128,
}

impl Version {
    pub(crate) fn now() -> u64 {
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_millis() as u64
    }

    pub(crate) fn parse(value: &str) -> Option<Self> {
        if value.len() != 56
            || !value
                .bytes()
                .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
        {
            return None;
        }
        let version = Self {
            millis: u64::from_str_radix(&value[..16], 16).ok()?,
            counter: u32::from_str_radix(&value[16..24], 16).ok()?,
            origin: u128::from_str_radix(&value[24..], 16).ok()?,
        };
        (version.millis <= 0x0000e677d21fdbff).then_some(version)
    }

    pub(crate) fn plausible(self, now: u64) -> bool {
        self.millis <= now + 300_000
    }

    pub(crate) fn legacy(seconds: i64) -> Self {
        Self {
            millis: (seconds.max(0) as u64).saturating_mul(1000),
            ..Self::default()
        }
    }
}

impl fmt::Display for Version {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(
            f,
            "{:016x}{:08x}{:032x}",
            self.millis, self.counter, self.origin
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn versions_sort_like_the_recorder() {
        let cases: Vec<serde_json::Value> = serde_json::from_str(include_str!(
            "../../../../../media-operator/testdata/progress-order.json"
        ))
        .unwrap();
        for case in cases {
            let a = Version::parse(case["a"].as_str().unwrap()).unwrap();
            let b = Version::parse(case["b"].as_str().unwrap()).unwrap();
            assert_eq!(a.to_string(), case["a"]);
            assert_eq!(a.cmp(&b) as i8, case["cmp"].as_i64().unwrap() as i8);
        }
    }
}
