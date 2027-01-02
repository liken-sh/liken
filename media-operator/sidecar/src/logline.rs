//! The record of what people did. Each operation that a person causes, such as a key
//! press or a playback request, writes one line to standard output. The line says what
//! caused it, what the program sent, and what came back. Background work writes no
//! line, and a failure of the program itself goes to standard error.

use std::io::Write;

/// Writes one line to standard output. A closed output loses the line and doesn't end
/// the program.
pub fn write(line: &str) {
    let _ = writeln!(std::io::stdout(), "{line}");
}
