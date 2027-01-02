// The fixed widths give the text of a version the same order as the version
// itself, so SQLite, Go, and Rust agree on which of two is newer. A JSON number
// would lose its low bits in a client that reads numbers as floats.

use std::fmt;
use std::time::{SystemTime, UNIX_EPOCH};

use sha2::{Digest, Sha256};

// How far ahead of this machine's clock a version may be.
const AHEAD: u64 = 5 * 60 * 1000;

// The last millisecond of the year 9999, which is the last that an RFC 3339
// date can say.
const LAST: u64 = 0x0000_e677_d21f_dbff;

const WIDTH: usize = 16 + 8 + 32;

/// The time of one observation: the millisecond, a counter within it, and a
/// number for the writer, which breaks a tie between two writers.
///
/// Its text is 56 lowercase hexadecimal digits. The default is before every
/// other version.
#[derive(Clone, Copy, Default, Debug, Eq, Hash, PartialEq, Ord, PartialOrd)]
pub struct Version {
    pub millis: u64,
    pub counter: u32,
    pub origin: u128,
}

/// This machine's clock, in milliseconds since 1970.
pub fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64
}

impl Version {
    /// Reads the text of a version, and nothing that is written in another way.
    pub fn parse(value: &str) -> Option<Self> {
        let digit = |b: u8| b.is_ascii_digit() || (b'a'..=b'f').contains(&b);
        if value.len() != WIDTH || !value.bytes().all(digit) {
            return None;
        }
        let version = Self {
            millis: u64::from_str_radix(&value[..16], 16).ok()?,
            counter: u32::from_str_radix(&value[16..24], 16).ok()?,
            origin: u128::from_str_radix(&value[24..], 16).ok()?,
        };
        (version.millis <= LAST).then_some(version)
    }

    /// [`parse`](Self::parse) for a version that somebody else made. It refuses
    /// one that [`is_acceptable`](Self::is_acceptable) refuses.
    pub fn accept(value: &str, now: u64) -> Option<Self> {
        Self::parse(value).filter(|version| version.is_acceptable(now))
    }

    /// Whether the version is at most five minutes ahead of `now`. This bounds
    /// what a clock that jumped ahead can do. An old version is always
    /// acceptable, because an observation can arrive late and keeps its time.
    pub fn is_acceptable(self, now: u64) -> bool {
        self.millis <= now.saturating_add(AHEAD)
    }

    /// The version of an observation that came from outside with a time and no
    /// version. The same observation gets the same version in each import.
    /// `identity` names it among others of the same time. There is none for a
    /// time that no version can hold.
    pub fn historical(at: SystemTime, identity: &str) -> Option<Self> {
        let since = at.duration_since(UNIX_EPOCH).ok()?;
        let millis = u64::try_from(since.as_millis()).ok()?;
        // The rest of the time below a millisecond keeps the order of two
        // imports, without a counter that nothing counted.
        let below = u128::from(since.subsec_nanos() % 1_000_000);
        let digest = Sha256::digest(identity.as_bytes());
        let name = digest[..14]
            .iter()
            .fold(0u128, |name, byte| name << 8 | u128::from(*byte));
        (millis <= LAST).then_some(Self {
            millis,
            counter: 0,
            origin: below << 108 | name >> 4,
        })
    }

    /// The version of a row that has only a time in Unix seconds.
    pub fn of_second(seconds: i64) -> Self {
        Self {
            millis: (seconds.max(0) as u64).saturating_mul(1000),
            ..Self::default()
        }
    }

    /// The time of the observation in Unix seconds.
    pub fn seconds(self) -> i64 {
        (self.millis / 1000) as i64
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
    use std::time::Duration;

    use serde_json::Value;

    use super::*;

    fn cases(text: &str) -> Vec<Value> {
        serde_json::from_str(text).unwrap()
    }

    #[test]
    fn two_versions_are_in_the_order_of_their_texts() {
        for case in cases(include_str!(
            "../../media-operator/testdata/progress-order.json"
        )) {
            let a = Version::parse(case["a"].as_str().unwrap()).unwrap();
            let b = Version::parse(case["b"].as_str().unwrap()).unwrap();
            assert_eq!(a.to_string(), case["a"]);
            assert_eq!(a.cmp(&b) as i64, case["cmp"].as_i64().unwrap(), "{case}");
        }
    }

    #[test]
    fn a_text_reads_as_the_go_clock_reads_it() {
        for case in cases(include_str!("../testdata/versions.json")) {
            let text = case["text"].as_str().unwrap();
            let now = case["now"].as_u64().unwrap();
            let version = Version::parse(text);
            assert_eq!(version.is_some(), case["valid"], "{case}");
            assert_eq!(
                Version::accept(text, now).is_some(),
                case["acceptable"],
                "{case}"
            );
            assert_eq!(version.map(|v| v.millis), case["millis"].as_u64(), "{case}");
        }
    }

    #[test]
    fn an_observation_from_outside_gets_the_version_that_the_go_clock_gives() {
        for case in cases(include_str!("../testdata/historical.json")) {
            let at = UNIX_EPOCH
                + Duration::new(
                    case["seconds"].as_u64().unwrap(),
                    case["nanos"].as_u64().unwrap() as u32,
                );
            let version = Version::historical(at, case["identity"].as_str().unwrap()).unwrap();
            assert_eq!(version.to_string(), case["version"], "{case}");
            assert_eq!(version.seconds(), case["seconds"], "{case}");
        }
    }

    #[test]
    fn a_time_that_no_version_can_hold_has_none() {
        let early = UNIX_EPOCH - Duration::from_secs(1);
        let late = UNIX_EPOCH + Duration::from_millis(LAST + 1);
        assert_eq!(Version::historical(early, "play"), None);
        assert_eq!(Version::historical(late, "play"), None);
    }

    #[test]
    fn a_row_with_only_a_second_is_before_each_version_of_that_second() {
        let second = Version::of_second(1_000);
        assert_eq!(second.seconds(), 1_000);
        assert_eq!(Version::of_second(-1), Version::default());
        let observed = Version {
            origin: 1,
            ..second
        };
        assert!(Version::of_second(999) < second && second < observed);
    }

    #[test]
    fn this_machines_clock_is_acceptable_to_itself() {
        let version = Version {
            millis: now(),
            ..Version::default()
        };
        assert!(version.is_acceptable(now()) && version > Version::of_second(1_700_000_000));
    }
}
