//! The lines of notify.sock, as the agent writes them. Their types are written
//! out here and not shared with the client, so that a wrong name in one of them
//! fails a test.

use serde::{Deserialize, Serialize};

/// A request of a program.
#[derive(Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(crate) struct Request {
    pub id: String,
    pub wait: Option<Wait>,
    pub catch_up: Option<serde_json::Value>,
}

#[derive(Debug, Deserialize)]
pub(crate) struct Wait {
    pub site: String,
    pub from: i64,
    pub through: i64,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub(crate) struct Row {
    pub table: String,
    pub key: Vec<String>,
}

fn none<T: Default + PartialEq>(value: &T) -> bool {
    *value == T::default()
}

fn line(content: &impl Serialize) -> String {
    serde_json::to_string(content).expect("a line has only texts and numbers") + "\n"
}

pub(crate) fn changed(site: i64, seq: i64) -> String {
    #[derive(Serialize)]
    struct Changed {
        changed: i64,
        site: String,
    }
    line(&Changed {
        changed: seq,
        site: site.to_string(),
    })
}

pub(crate) fn caught_up(id: &str) -> String {
    #[derive(Serialize)]
    #[serde(rename_all = "camelCase")]
    struct CaughtUp<'a> {
        #[serde(skip_serializing_if = "str::is_empty")]
        id: &'a str,
        caught_up: bool,
    }
    line(&CaughtUp {
        id,
        caught_up: true,
    })
}

#[derive(Debug, Default)]
pub(crate) struct Lost {
    pub rows: Vec<Row>,
    pub unnamed: u64,
    pub replaced: bool,
}

pub(crate) fn durable(id: &str, through: i64, lost: Lost) -> String {
    #[derive(Serialize)]
    struct Durable<'a> {
        #[serde(skip_serializing_if = "str::is_empty")]
        id: &'a str,
        durable: i64,
        overwritten: Vec<Row>,
        #[serde(skip_serializing_if = "none")]
        unnamed: u64,
        #[serde(skip_serializing_if = "none")]
        replaced: bool,
    }
    line(&Durable {
        id,
        durable: through,
        overwritten: lost.rows,
        unnamed: lost.unnamed,
        replaced: lost.replaced,
    })
}

/// A refusal. It leaves out a `through` of 0, as the agent does.
pub(crate) fn failure(id: &str, reason: &str, message: &str, through: i64) -> String {
    #[derive(Serialize)]
    struct Failure<'a> {
        #[serde(skip_serializing_if = "str::is_empty")]
        id: &'a str,
        error: Refusal<'a>,
    }
    #[derive(Serialize)]
    struct Refusal<'a> {
        reason: &'a str,
        message: &'a str,
        #[serde(skip_serializing_if = "none")]
        through: i64,
    }
    line(&Failure {
        id,
        error: Refusal {
            reason,
            message,
            through,
        },
    })
}
