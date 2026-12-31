//! What was recorded.

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use serde::{Deserialize, Deserializer};
use serde_json::Value;

/// One line of a recording. `at` is in nanoseconds since 1970.
#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default, rename_all = "kebab-case")]
pub struct Event {
    pub at: i64,
    pub kind: String,
    /// Joins the events of one request or one connection.
    pub id: u64,
    pub namespace: String,
    pub name: String,

    pub resource: String,
    pub verb: String,
    pub object: Value,
    pub by: String,

    pub missing: Vec<String>,
    pub forbidden: Vec<String>,
    pub unanswered: Vec<String>,
    pub unreadable: bool,
    pub frozen: bool,
    /// In nanoseconds.
    pub delay: u64,
    pub down: bool,
    pub refused: Value,

    pub method: String,
    pub host: String,
    pub path: String,
    pub query: String,
    pub body: String,
    pub status: u16,
    pub error: String,
    pub given_up: bool,
    pub address: String,
    #[serde(deserialize_with = "bytes")]
    pub data: Vec<u8>,
    pub keys: Option<Vec<u16>>,
    pub text: String,
}

fn bytes<'de, D: Deserializer<'de>>(reader: D) -> Result<Vec<u8>, D::Error> {
    let text = String::deserialize(reader)?;
    BASE64_STANDARD
        .decode(text)
        .map_err(serde::de::Error::custom)
}

pub fn read(text: &str) -> Vec<Event> {
    let event = |line| serde_json::from_str(line).unwrap_or_else(|error| panic!("{error}: {line}"));
    text.lines().map(event).collect()
}
