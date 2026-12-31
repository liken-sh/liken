//! `follow-clock`, the container in the conductor's pod that reads the Recorder. It tells
//! the conductor when to start and how fast, and the operator what the clock does.

mod command;
mod follower;
mod program;
mod start;
mod state;

pub use command::{Command, loop_command};
pub use follower::Follower;
pub use program::{Conductor, Program, Socket, run};
pub use state::ConductorState;

/// A value as one line of JSON, as Go writes it. Go escapes these characters, and the
/// lines of both programs are the same letter for letter.
fn line_of(value: &impl serde::Serialize) -> String {
    let mut line =
        crate::encoding::to_string(value).expect("the lines have only fields that are JSON");
    for (character, escaped) in [
        ('&', "\\u0026"),
        ('<', "\\u003c"),
        ('>', "\\u003e"),
        ('\u{2028}', "\\u2028"),
        ('\u{2029}', "\\u2029"),
    ] {
        if line.contains(character) {
            line = line.replace(character, escaped);
        }
    }
    line
}
