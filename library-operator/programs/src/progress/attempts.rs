//! Which pod a Play runs in now. A Play that starts again is another attempt, and its name can be used
//! again by another Play.
//!
//! The pod and the operator publish on their own, so a report can arrive before the audience that
//! names its pod. The newest one waits here until then, also when the pod ends in the meantime and
//! clears its topic.

use std::collections::{BTreeMap, HashMap};

use progress::{Audience, Report};

/// One pod of one Play.
#[derive(Clone, Debug, Default, PartialEq, Eq, PartialOrd, Ord)]
struct Attempt {
    play_uid: String,
    number: i64,
    pod: String,
}

/// They are only in memory. After a restart the bus sends each audience and each report again.
#[derive(Default)]
pub struct Attempts {
    current: HashMap<String, Attempt>,
    waiting: HashMap<String, BTreeMap<Attempt, Report>>,
}

impl Attempts {
    /// Whether a report is from the pod that the Play runs in. One that can be from the next pod
    /// waits.
    pub fn accepts(&mut self, play: &str, report: &Report) -> bool {
        // An older operator gives the sidecar no attempt.
        if report.attempt == 0 {
            return true;
        }
        let from = Attempt {
            play_uid: report.play_uid.clone(),
            number: report.attempt,
            pod: report.pod.clone(),
        };
        if let Some(current) = self.current.get(play).filter(|held| !held.pod.is_empty()) {
            if *current == from {
                return true;
            }
            if current.play_uid == from.play_uid && current.number >= from.number {
                return false;
            }
        }
        if from.pod.is_empty() || from.play_uid.is_empty() || from.number < 1 {
            return false;
        }
        let waiting = self.waiting.entry(play.to_owned()).or_default();
        let newest = waiting.entry(from).or_default();
        if newest.position_version < report.position_version {
            *newest = report.clone();
        }
        false
    }

    /// Whether the audience is of an attempt before the current one.
    pub fn is_over(&self, play: &str, audience: &Audience) -> bool {
        let (uid, number) = self
            .current
            .get(play)
            .map_or(("", 0), |held| (held.play_uid.as_str(), held.number));
        uid == audience.play_uid && number > audience.attempt
    }

    /// Takes the pod of an audience as the current one, and returns the report of it that waited.
    pub fn confirm(&mut self, play: &str, audience: &Audience) -> Option<Report> {
        if audience.attempt == 0 {
            return None;
        }
        let current = Attempt {
            play_uid: audience.play_uid.clone(),
            number: audience.attempt,
            pod: audience.pod.clone(),
        };
        let waiting = self.waiting.entry(play.to_owned()).or_default();
        let report = waiting.remove(&current);
        waiting.retain(|from, _| {
            from.play_uid != current.play_uid
                || from.number > current.number
                || from.number == current.number && current.pod.is_empty()
        });
        if waiting.is_empty() {
            self.waiting.remove(play);
        }
        self.current.insert(play.to_owned(), current);
        report
    }

    /// The operator is done with the Play.
    pub fn forget(&mut self, play: &str) {
        self.current.remove(play);
        self.waiting.remove(play);
    }
}
