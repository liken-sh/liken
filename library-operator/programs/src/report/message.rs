//! The report of one library, which the operator reads.

use std::collections::BTreeMap;

use serde::{Serialize, Serializer};
use volume::Time;

/// What the catalog has of one library. A time that is not known is the start of year 1.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Report {
    /// The name of the `Database`. The operator ignores a report without one.
    pub database: String,
    /// The movies, the series, and the franchises.
    pub titles: i64,
    /// The folders that no `.nfo` file names, in the last walk.
    pub unidentified: i64,
    #[serde(serialize_with = "text")]
    pub last_walk: Time,
    /// When the number of titles, items, or files last changed.
    #[serde(serialize_with = "text")]
    pub last_change: Time,
    /// The titles and the episodes.
    pub items: i64,
    pub files: i64,
    pub items_by_kind: BTreeMap<&'static str, i64>,
    /// Whether a walk runs now.
    pub walking: bool,
    /// The rows that the last walk removed, because the volume has no such file any more.
    pub removed_last_sweep: i64,
    /// The last run of each worker, in the order of their names.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub runs: Vec<Run>,
    /// What each fact has left to do. The operator starts a Job for it.
    pub gaps: BTreeMap<&'static str, i64>,
    /// The part of a gap that is episodes, for a fact that not every provider answers for them.
    pub episode_gaps: BTreeMap<&'static str, i64>,
    /// The time of the oldest attempt of each fact, and of the oldest one that did not find its
    /// answer. The operator compares them with `spec.refresh` and `spec.retry`.
    #[serde(skip_serializing_if = "BTreeMap::is_empty", serialize_with = "texts")]
    pub oldest_attempts: BTreeMap<String, Time>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty", serialize_with = "texts")]
    pub oldest_misses: BTreeMap<String, Time>,
    /// The titles that wait for a person to choose, and those that no provider could name.
    pub waiting: i64,
    pub unresolved: i64,
    /// The attempts that found the work of another writer, and left it.
    pub fights: i64,
    #[serde(skip_serializing_if = "is_empty")]
    pub titles_marked: TitlesMarked,
    #[serde(skip_serializing_if = "is_empty")]
    pub titles_readings: TitlesReadings,
    /// The counts of containers that have ended. The operator makes its metrics of them.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tallies: Vec<Tally>,
}

/// The last run of one worker.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Run {
    pub worker: String,
    pub job: String,
    #[serde(serialize_with = "text")]
    pub started: Time,
    /// No time while the run goes on.
    #[serde(serialize_with = "text")]
    pub finished: Time,
    #[serde(skip_serializing_if = "is_empty")]
    pub unidentified: i64,
    #[serde(skip_serializing_if = "is_empty")]
    pub removed: i64,
    /// Why the run failed.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub failure: String,
}

/// The videos with a reading of their end titles and a provider's mark of them, from which the model
/// of the library learns, and how many films and series they are of.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct TitlesMarked {
    pub videos: i64,
    pub groups: i64,
}

/// The videos with a reading of their end titles, the time of the newest one, and the videos in which
/// the model placed the end titles.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct TitlesReadings {
    pub readings: i64,
    #[serde(skip_serializing_if = "Time::is_zero", serialize_with = "text")]
    pub newest_reading: Time,
    pub placements: i64,
}

/// One count of one container of a run.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Tally {
    pub worker: String,
    pub job: String,
    pub container: String,
    #[serde(serialize_with = "text")]
    pub started: Time,
    pub metric: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub labels: Option<BTreeMap<String, String>>,
    #[serde(serialize_with = "number")]
    pub value: f64,
}

fn is_empty<T: Default + PartialEq>(value: &T) -> bool {
    *value == T::default()
}

fn text<S: Serializer>(time: &Time, serializer: S) -> Result<S::Ok, S::Error> {
    serializer.collect_str(time)
}

fn texts<S: Serializer>(times: &BTreeMap<String, Time>, serializer: S) -> Result<S::Ok, S::Error> {
    serializer.collect_map(times.iter().map(|(name, time)| (name, time.to_string())))
}

/// Writes a whole number without `.0`, as the other counts are. Every whole number up to 2^53 is exact
/// in both types.
fn number<S: Serializer>(value: &f64, serializer: S) -> Result<S::Ok, S::Error> {
    const EXACT: f64 = 9_007_199_254_740_992.0;
    if value.fract() == 0.0 && value.abs() <= EXACT {
        serializer.serialize_i64(*value as i64)
    } else {
        serializer.serialize_f64(*value)
    }
}
