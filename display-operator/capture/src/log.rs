//! The log of the program.

use std::io::Write;

/// Writes a line. A capture goes on without a log, and `eprintln!` would panic when nobody
/// reads it any more.
pub fn line(line: &str) {
    let _ = writeln!(std::io::stderr(), "{line}");
}
