//! Why a question has no answer.

use std::fmt;

use serde::{Deserialize, Serialize};

/// A solve that finds no match is an answer and not a failure.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Failure {
    /// The question is wrong, or it names a file that is not a frame, or
    /// the server runs without what it needs, such as a catalog.
    Refused(String),
    /// The file is the start of a frame. The program that writes it may not
    /// be done, so the same question can have an answer later.
    Unfinished(String),
    /// The question took longer than the limit.
    TimedOut(String),
    /// Reading a file or a calculation failed.
    Internal(String),
}

impl fmt::Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        match self {
            Self::Refused(why)
            | Self::Unfinished(why)
            | Self::TimedOut(why)
            | Self::Internal(why) => f.write_str(why),
        }
    }
}

/// How many characters of a value a refusal repeats.
const LONGEST_VALUE: usize = 100;

/// The start of a text that a caller sent. A refusal ends up in a log or in
/// a condition, where a value of a megabyte has no place.
pub fn short(text: &str) -> String {
    match text.char_indices().nth(LONGEST_VALUE) {
        Some((end, _)) => format!("{}…", &text[..end]),
        None => text.to_string(),
    }
}
