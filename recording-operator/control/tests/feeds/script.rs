//! A script: what a program does at which time, and what a feed knows then.

use std::collections::{BTreeMap, HashMap};

use serde::Deserialize;
use serde_json::Value;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Do {
    /// Nothing happens, and the script only looks.
    #[default]
    Look,

    /// The program takes connections, refuses them, gets no packet of them, or never answers.
    Up,
    Down,
    Lost,
    Mute,
    /// A stream answers with this status from now on.
    Status,
    /// A stream begins with this text from now on.
    Says,
    /// A request gets this answer from now on, none, or a cut.
    Answer,
    Hang,
    Break,
    /// The open streams of a path send a text, end, or break. Without a path, all of them do.
    Send,
    End,
    Cut,

    /// What the loop of control asks for.
    Tell,
    Shown,
    Place,
    Connect,
    Load,
    Mix,
    Unload,
    Play,
    Find,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
pub struct Step {
    /// The time in milliseconds.
    pub at: u64,
    pub r#do: Do,
    pub path: String,
    pub text: String,
    pub status: u16,
    /// How many milliseconds an answer takes.
    pub after: u64,
    pub address: String,
    pub direct: Option<bool>,
    pub names: Vec<String>,
    pub body: Option<Value>,
    pub splitter: String,
}

/// How the feed starts.
#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
pub struct Setup {
    pub tracks: usize,
    pub source: String,
    pub channels: Vec<Channel>,
    pub port: String,
    pub channel: i64,
    pub codes: BTreeMap<i64, u16>,
    pub up: bool,
    pub say: HashMap<String, String>,
}

#[derive(Clone, Debug, Deserialize)]
pub struct Channel {
    pub number: i64,
    pub name: String,
}

/// What there is one millisecond after a step.
#[derive(Clone, Debug, PartialEq, Deserialize)]
pub struct Seen {
    pub at: u64,
    /// The feed told the loop to look.
    pub told: bool,
    pub taken: Value,
    /// What the program was asked since the step before, each with its time.
    pub requests: Vec<String>,
    pub logs: Vec<String>,
}

#[derive(Clone, Debug, Deserialize)]
pub struct Script {
    pub name: String,
    pub setup: Setup,
    pub steps: Vec<Step>,
    pub want: Vec<Seen>,
}

/// Makes every number a float, because `1` and `1.0` are the same one.
pub fn plain(value: &mut Value) {
    match value {
        Value::Number(number) => {
            *value = serde_json::json!(number.as_f64());
        }
        Value::Array(values) => values.iter_mut().for_each(plain),
        Value::Object(fields) => fields.values_mut().for_each(plain),
        _ => {}
    }
}
