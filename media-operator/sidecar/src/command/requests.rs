//! The commands that a person caused, each with its line of the log until mpv answers.
//! So one line says what caused the command, what the sidecar sent, and what mpv
//! answered. mpv copies the id of a command into its answer.
//!
//! The commands that the sidecar sends by itself, such as the repeats of a held key, have
//! the id 0, and nothing waits for their answers.

use std::collections::BTreeMap;

use mpv_ipc::Command;

#[derive(Debug, Default)]
pub struct Requests {
    last: u64,
    lines: BTreeMap<u64, String>,
}

impl Requests {
    /// An id for a command that something else waits for.
    pub fn id(&mut self) -> u64 {
        self.last += 1;
        self.last
    }

    pub fn add(&mut self, line: String) -> u64 {
        let id = self.id();
        self.lines.insert(id, line);
        id
    }

    /// The finished line of the command that the answer is for.
    pub fn answered(&mut self, id: u64, error: &str) -> Option<String> {
        let line = self.lines.remove(&id)?;
        Some(format!("{line}, mpv answered {error}"))
    }

    /// The lines that no answer can come for, because mpv closed its socket.
    pub fn close(&mut self) -> Vec<String> {
        let lines = std::mem::take(&mut self.lines);
        lines
            .into_values()
            .map(|line| format!("{line}, mpv closed its socket before it answered"))
            .collect()
    }
}

/// The line of a command that somebody caused, with the JSON that goes to mpv.
pub fn sent(line: &str, command: &Command) -> String {
    let command = serde_json::Value::from(command.clone());
    format!("{line}, sent {command} to mpv")
}
