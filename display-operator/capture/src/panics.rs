//! What a panic ends.
//!
//! A panic in the task or in the thread of a request ends that request, and the other captures go on.
//! tokio catches it there. Without its listeners or its metrics, the program would run and do
//! nothing that anybody sees, so a panic in them ends the process, and the kubelet starts it again.

use crate::log;
use std::panic::{AssertUnwindSafe, catch_unwind, set_hook};
use std::process::abort;

/// What a client learns of a panic. The line in the log has the rest.
pub const FAULT: &str = "a fault of display-capture, which its log names";

/// Writes one line to the log for each panic, with its place in the code.
pub fn log_each() {
    set_hook(Box::new(|panic| {
        let panic = panic.to_string().replace('\n', " ");
        log::line(&format!("display-capture: {panic}"));
    }));
}

/// Runs a part that the process can't go on without. It ends at once, because the end of the
/// runtime would wait for the threads of the other captures.
pub fn or_end<T>(part: impl FnOnce() -> T) -> T {
    catch_unwind(AssertUnwindSafe(part)).unwrap_or_else(|_| abort())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::process::ExitStatusExt;
    use std::process::Command;

    /// The test runs itself again in a process that may end.
    const AGAIN: &str = "PANICS_AGAIN";

    #[test]
    fn a_panic_in_a_part_that_it_needs_ends_the_process() {
        if std::env::var_os(AGAIN).is_some() {
            log_each();
            or_end(|| panic!("a fault\nof two lines"));
        }
        let name = "panics::tests::a_panic_in_a_part_that_it_needs_ends_the_process";
        let program = std::env::current_exe().expect("this program");
        let output = Command::new(program)
            .args([name, "--exact", "--nocapture"])
            .env(AGAIN, "1")
            .output()
            .expect("running the test again");
        // SIGABRT
        assert_eq!(output.status.signal(), Some(6));
        let log = String::from_utf8_lossy(&output.stderr);
        assert!(
            log.contains("display-capture: panicked at src/panics.rs:"),
            "{log}"
        );
        assert!(log.contains(": a fault of two lines\n"), "{log}");
    }
}
