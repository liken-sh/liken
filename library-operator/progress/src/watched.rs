//! The rule for what somebody has watched. The screens draw a title as finished by it, and the jellyfin
//! role marks one as played in Jellyfin.

use serde::{Deserialize, Serialize};

/// How much of a work may be left when it counts as watched: this share of its
/// length, and never more than this many seconds. The seconds matter for a work
/// of more than 100 minutes. Credits run past the story, so a play that stopped
/// in them counts.
pub const PERCENT: i64 = 5;
pub const SECONDS: i64 = 300;

/// Credits in a video, in seconds from the start of the file. Without `start`
/// they begin with the file, and without `end` they run to its end.
#[derive(Debug, Clone, Copy, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Credits {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub start: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub end: Option<f64>,
}

/// Whether somebody who got this far has watched the work. Nobody has watched a
/// work of no duration, because nothing says how long it is.
///
/// Where the credits are known, the work counts from their start, however much
/// is left. The two constants only estimate that place.
pub fn watched(position: i64, duration: i64, credits: &[Credits]) -> bool {
    if duration <= 0 {
        return false;
    }
    match credits_start(duration, credits) {
        Some(start) => position as f64 >= start,
        None => position >= duration - (duration.saturating_mul(PERCENT) / 100).min(SECONDS),
    }
}

// Credits in the first half are an opening title sequence, and don't count. A
// Play that another program created can name several, and the earliest one in the
// second half counts.
fn credits_start(duration: i64, credits: &[Credits]) -> Option<f64> {
    let length = duration as f64;
    credits
        .iter()
        .map(|span| (span.start.unwrap_or(0.0), span.end.unwrap_or(length)))
        .filter(|&(start, end)| start >= 0.0 && end > start && start >= length / 2.0)
        .map(|(start, _)| start)
        .min_by(f64::total_cmp)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(Deserialize)]
    struct Case {
        name: String,
        position: i64,
        duration: i64,
        credits: Vec<Credits>,
        watched: bool,
    }

    #[test]
    fn each_shared_case_is_as_the_go_rule_says() {
        let cases: Vec<Case> = serde_json::from_str(include_str!(
            "../../media-browser/src/catalog/progress/watched.json"
        ))
        .unwrap();
        assert!(!cases.is_empty());
        for case in cases {
            let found = watched(case.position, case.duration, &case.credits);
            assert_eq!(found, case.watched, "{}", case.name);
        }
    }
}
