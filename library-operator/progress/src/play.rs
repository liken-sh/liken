// The messages about one Play, and the one for a play outside the cluster.
//
// The operator publishes who watches (Audience), and the playback pod where it
// is (Report). The recorder writes both to the store, and says what it wrote
// (Recorded). When the Play ends, the operator publishes its last status
// (LastStatus), and it keeps the Play until the recorder says that the row has
// ended. Each of them is retained, so either side can restart.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};

use crate::message::{Message, is_empty, null_is_empty};
use crate::watched::Credits;

/// What the operator knows about a Play and the recorder cannot read for
/// itself. The operator publishes it again on every pass.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Audience {
    #[serde(
        rename = "playUID",
        skip_serializing_if = "is_empty",
        deserialize_with = "null_is_empty"
    )]
    pub play_uid: String,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub attempt: i64,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub pod: String,
    /// The Player it runs on, so a Play with no people still has a row that a
    /// screen can show.
    #[serde(deserialize_with = "null_is_empty")]
    pub player: String,
    /// The name of the Library of its items. Empty for a Play that somebody
    /// else created.
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub library: String,
    /// The names of the Persons who watch.
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub people: Vec<String>,
    /// The id of the work at each provider, such as `{"tmdb": "2101"}`.
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub aliases: BTreeMap<String, String>,
    /// 0 for a work that has none.
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub season: i64,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub episode: i64,
    /// Every credits mark of the first item, for the rule for what is watched.
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub credits: Vec<Credits>,
}

/// Where a Play is, from the sidecar of its playback pod. The times are
/// `H:MM:SS` ([`position`](crate::position)).
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Report {
    /// Empty from a sidecar that has no clock.
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub position_version: String,
    #[serde(
        rename = "playUID",
        skip_serializing_if = "is_empty",
        deserialize_with = "null_is_empty"
    )]
    pub play_uid: String,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub attempt: i64,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub pod: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub item: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub position: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub duration: String,
}

/// The last status of a Play that ended, which the operator reads from the API
/// server. So the place where a film ended is recorded also when the recorder
/// missed the last report.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct LastStatus {
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub position_version: String,
    #[serde(
        rename = "playUID",
        skip_serializing_if = "is_empty",
        deserialize_with = "null_is_empty"
    )]
    pub play_uid: String,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub attempt: i64,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub pod: String,
    /// `Finished` or `Failed`.
    #[serde(deserialize_with = "null_is_empty")]
    pub phase: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub item: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub position: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub duration: String,
}

/// What the recorder wrote last for a Play. The operator deletes the Play only
/// after `ended`.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Recorded {
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub position_version: String,
    #[serde(
        rename = "playUID",
        skip_serializing_if = "is_empty",
        deserialize_with = "null_is_empty"
    )]
    pub play_uid: String,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub attempt: i64,
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub duration: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub item: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub position: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub ended: bool,
    /// The time of the write, RFC 3339 in UTC.
    #[serde(deserialize_with = "null_is_empty")]
    pub at: String,
}

/// A play that ran outside the cluster, which the jellyfin role publishes. It
/// isn't retained. The times are seconds, and `at` is Unix time.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct OutsidePlay {
    #[serde(skip_serializing_if = "is_empty", deserialize_with = "null_is_empty")]
    pub position_version: String,
    /// `jellyfin`, where a Play has its Player.
    #[serde(deserialize_with = "null_is_empty")]
    pub player: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub people: Vec<String>,
    /// For an episode, the ids of the series.
    #[serde(deserialize_with = "null_is_empty")]
    pub aliases: BTreeMap<String, String>,
    #[serde(deserialize_with = "null_is_empty")]
    pub season: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub episode: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub position: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub duration: i64,
    /// Whether the person stopped.
    #[serde(deserialize_with = "null_is_empty")]
    pub ended: bool,
    #[serde(deserialize_with = "null_is_empty")]
    pub at: i64,
}

impl Message for Audience {}
impl Message for Report {}
impl Message for LastStatus {}
impl Message for Recorded {}
impl Message for OutsidePlay {}
