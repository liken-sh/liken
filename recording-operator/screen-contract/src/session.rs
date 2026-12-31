//! The session that runs, and what became of the ones before.

use serde::{Deserialize, Deserializer, Serialize};

use crate::{has_no_text, is_zero};

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Session {
    /// The name of the `Recording`.
    pub name: String,
    /// The length of the session so far.
    pub seconds: f64,
    /// How many times audio was lost.
    pub gaps: u64,
    /// How many moments somebody marked. The screen doesn't show them.
    #[serde(skip_serializing_if = "is_zero")]
    pub markers: u64,
    /// How long the outbox has room at the rate of the session, in whole minutes.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub free_seconds: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Last {
    pub state: LastState,
    /// The session's directory in the archive.
    #[serde(skip_serializing_if = "has_no_text")]
    pub directory: Option<String>,
    /// Why the session isn't in the archive.
    #[serde(skip_serializing_if = "has_no_text")]
    pub message: Option<String>,
}

impl Last {
    /// Whether a fault keeps the session out of the archive. One that is
    /// being saved without a fault has no message.
    pub fn in_trouble(&self) -> bool {
        match self.state {
            LastState::Failed => true,
            LastState::Saving => self.message.is_some(),
            LastState::Saved | LastState::Empty | LastState::Other => false,
        }
    }
}

/// What happened to the audio of a session that is over.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum LastState {
    Saving,
    Saved,
    /// Only a person can save it.
    Failed,
    /// The session has no audio.
    Empty,
    /// A state that this program doesn't know. The screen then says
    /// nothing about the session.
    #[default]
    Other,
}

impl<'de> Deserialize<'de> for LastState {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "saving" => Self::Saving,
            "saved" => Self::Saved,
            "failed" => Self::Failed,
            "empty" => Self::Empty,
            _ => Self::Other,
        })
    }
}
