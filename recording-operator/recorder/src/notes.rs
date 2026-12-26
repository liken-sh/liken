//! The notes of a session's instruments, from the MIDI ports to a file
//! beside the audio.
//!
//! While a session runs, the [`keeper`] appends every message to a log in the
//! outbox, with the kernel's time. It also notes which frame of the audio
//! belongs to which time. `archive` then places each message with the
//! [`timing`], and writes a MIDI file with the [`score`].

pub mod keeper;
pub mod score;
pub mod timing;

use serde::{Deserialize, Serialize};

/// The name of the log in the session's outbox directory.
pub const FILE_NAME: &str = "notes.jsonl";

/// One line of the log. Every time is `CLOCK_MONOTONIC` in nanoseconds. That
/// clock starts again at a reboot, so a time belongs only to the run that
/// wrote it.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum Line {
    /// A recorder started. `frame` is the length of the files that it found.
    Run { frame: u64 },
    /// The audio in the files ended at this time.
    Anchor { at: u64, frame: u64 },
    /// A MIDI message, in hexadecimal.
    Message {
        at: u64,
        port: String,
        bytes: String,
    },
    /// Something is missing on this port, and what it held may have ended.
    Lost { at: u64, port: String },
}

pub fn to_hex(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

/// Returns `None` for text that isn't a MIDI message in hexadecimal.
pub fn from_hex(text: &str) -> Option<Vec<u8>> {
    let digit = |digit: u8| char::from(digit).to_digit(16).map(|value| value as u8);
    let (pairs, rest) = text.as_bytes().as_chunks();
    let bytes: Option<Vec<u8>> = pairs
        .iter()
        .map(|[high, low]| Some(digit(*high)? << 4 | digit(*low)?))
        .collect();
    let bytes = bytes.filter(|bytes| !bytes.is_empty() && rest.is_empty())?;
    let ends = usize::from(bytes[0] == 0xF0 && bytes.last() == Some(&0xF7));
    let data = &bytes[1..bytes.len() - ends.min(bytes.len() - 1)];
    (bytes[0] >= 0x80 && data.iter().all(|byte| *byte < 0x80)).then_some(bytes)
}

#[cfg(test)]
pub mod tests {
    use super::*;

    pub const EXAMPLE: &str = include_str!("../testdata/notes.jsonl");

    #[test]
    fn the_example_has_the_lines_that_the_recorder_writes() {
        for text in EXAMPLE.lines() {
            let line: Line = serde_json::from_str(text).unwrap();
            assert_eq!(serde_json::to_string(&line).unwrap(), text);
        }
    }

    #[test]
    fn hexadecimal_that_is_no_message_is_refused() {
        for message in [&[0x90, 60, 100][..], &[0xF0, 1, 0xF7], &[0xFA]] {
            assert_eq!(from_hex(&to_hex(message)).as_deref(), Some(message));
        }
        for text in ["", "9", "903", "90g0", "903c90", "3c64", "é0"] {
            assert_eq!(from_hex(text), None, "for {text:?}");
        }
    }
}
