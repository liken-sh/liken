//! What mpv plays, from the properties that it reports, and the message on the `Play`'s
//! status topic that says so.

use progress_clock::Version;
use serde::{Serialize, Serializer};
use serde_json::Value;

/// The properties that the sidecar observes. The entries of `current-tracks` are the
/// tracks that mpv selected. The last four are only for the metrics in `decode`.
pub const OBSERVED: [&str; 10] = [
    "pause",
    "playlist-pos",
    "time-pos",
    "duration",
    AUDIO_LANGUAGE,
    SUBTITLE_LANGUAGE,
    super::decode::CODEC,
    super::decode::HARDWARE,
    super::decode::DROPPED_FRAMES,
    super::decode::DELAY,
];

const AUDIO_LANGUAGE: &str = "current-tracks/audio/lang";
const SUBTITLE_LANGUAGE: &str = "current-tracks/sub/lang";

/// The payload of the status topic.
#[derive(Debug, Clone, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Report {
    #[serde(rename = "playUID", skip_serializing_if = "String::is_empty")]
    pub play_uid: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub attempt: u64,
    /// The version of the observation of the position. A program that saves the
    /// position keeps the one with the newest version.
    #[serde(skip_serializing_if = "Option::is_none", serialize_with = "digits")]
    pub position_version: Option<Version>,
    pub paused: bool,
    /// The place of the item in the playlist, from 1.
    pub item: i64,
    /// `H:MM:SS`, as the duration. Both are empty until mpv knows them.
    pub position: String,
    pub duration: String,
    /// The languages of the tracks that mpv selected.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub audio_language: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub subtitle_language: String,
    /// The run is over. The operator then shows the idle screen and doesn't wait for
    /// the pod to go, which takes seconds.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub ended: bool,
    /// The UID of the pod. The operator drops a report of a pod that it replaced.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub pod: String,
}

fn is_zero(attempt: &u64) -> bool {
    *attempt == 0
}

fn digits<S: Serializer>(version: &Option<Version>, to: S) -> Result<S::Ok, S::Error> {
    to.collect_str(&version.unwrap_or_default())
}

/// The latest value of each property that a report has. mpv sends one property in each
/// event.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Playing {
    paused: bool,
    /// From 1, and 0 until mpv says which item plays.
    pub item: i64,
    pub position: String,
    duration: String,
    audio_language: String,
    subtitle_language: String,
}

impl Playing {
    /// Takes a new value of a property. The answer is whether to publish it at once: a
    /// pause, a new item, and a new language are rare, and a person waits for them. A
    /// value of the wrong type changes nothing, and so does null, which mpv sends for a
    /// property that has no value yet.
    pub fn apply(&mut self, name: &str, value: &Value) -> bool {
        match name {
            "pause" => value
                .as_bool()
                .is_some_and(|paused| changed(&mut self.paused, paused)),
            "playlist-pos" => {
                let Some(position) = value.as_i64().filter(|position| *position >= 0) else {
                    return false;
                };
                let first = self.item == 0;
                let moved = changed(&mut self.item, position + 1);
                if moved && !first {
                    self.position.clear();
                    self.duration.clear();
                }
                moved
            }
            "time-pos" => {
                if let Some(time) = clock_time(value) {
                    self.position = time;
                }
                false
            }
            "duration" => {
                if let Some(time) = clock_time(value) {
                    self.duration = time;
                }
                false
            }
            AUDIO_LANGUAGE => language(value, &mut self.audio_language),
            SUBTITLE_LANGUAGE => language(value, &mut self.subtitle_language),
            _ => false,
        }
    }

    pub fn report(&self) -> Report {
        Report {
            paused: self.paused,
            item: self.item,
            position: self.position.clone(),
            duration: self.duration.clone(),
            audio_language: self.audio_language.clone(),
            subtitle_language: self.subtitle_language.clone(),
            ..Report::default()
        }
    }

    /// What a viewer sees change from `before`, in plain words for the log.
    pub fn since(&self, before: &Self) -> Option<String> {
        let at = match self.position.as_str() {
            "" => "0:00:00",
            position => position,
        };
        if self.item != before.item {
            return Some(match before.item {
                0 => format!("the run started at item {}", self.item),
                item => format!("item {} plays, after item {item}", self.item),
            });
        }
        if self.paused != before.paused {
            let state = if self.paused { "paused" } else { "playing" };
            return Some(format!("{state} at {at}"));
        }
        for (track, language, before) in [
            ("audio", &self.audio_language, &before.audio_language),
            (
                "subtitle",
                &self.subtitle_language,
                &before.subtitle_language,
            ),
        ] {
            if language != before {
                return Some(match language.as_str() {
                    "" => format!("{track} language not stated"),
                    language => format!("{track} language {language:?}"),
                });
            }
        }
        None
    }
}

fn changed<T: PartialEq>(held: &mut T, new: T) -> bool {
    let changes = *held != new;
    *held = new;
    changes
}

fn language(value: &Value, held: &mut String) -> bool {
    (value.as_str()).is_some_and(|language| changed(held, language.to_string()))
}

// `H:MM:SS`, as `kubectl get` shows it. It drops the fraction, because 0:00:01 would be
// wrong while the first second plays.
fn clock_time(value: &Value) -> Option<String> {
    let seconds = value.as_f64().filter(|seconds| *seconds >= 0.0)?;
    // A cast of a float to an integer stops at the integer's limits.
    #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
    let whole = seconds as u64;
    Some(format!(
        "{}:{:02}:{:02}",
        whole / 3600,
        whole % 3600 / 60,
        whole % 60
    ))
}
