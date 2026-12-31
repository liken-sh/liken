//! The end of a program that has a bug.

use std::cell::Cell;
use std::panic::{self, AssertUnwindSafe};
use std::process;

/// The exit status, which is also the one of a panic on the main thread.
const STATUS: i32 = 101;

thread_local! {
    /// This thread does work that can fail alone.
    static FAILS_ALONE: Cell<bool> = const { Cell::new(false) };
}

/// Has a panic on any thread end the process, and then the kubelet starts the container again.
/// Without it, the other threads go on, and a program whose sound ended looks healthy.
///
/// A recorder doesn't do this, because its other threads still have a session to finish.
pub fn ends_the_process() {
    let says = panic::take_hook();
    panic::set_hook(Box::new(move |panic| {
        says(panic);
        if !FAILS_ALONE.get() {
            process::exit(STATUS);
        }
    }));
}

/// Does work that nothing else needs, such as the answer to one question. A panic ends only that,
/// and returns `None`. The work must leave nothing half done that others can see.
pub fn alone<T>(work: impl FnOnce() -> T) -> Option<T> {
    FAILS_ALONE.set(true);
    let done = panic::catch_unwind(AssertUnwindSafe(work));
    FAILS_ALONE.set(false);
    done.ok()
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use std::process::{Command, Output};
    use std::time::Duration;
    use std::{env, thread};

    const CHILD: &str = "TEST_THAT_MAY_END";

    /// Runs a test in a process of its own, which may end. There it returns `None`.
    pub fn in_a_process(test: &str) -> Option<Output> {
        if env::var_os(CHILD).is_some() {
            return None;
        }
        let output = Command::new(env::current_exe().unwrap())
            .args(["--exact", test, "--nocapture"])
            .env(CHILD, "yes")
            .output();
        Some(output.unwrap())
    }

    #[test]
    fn a_panic_on_a_thread_ends_the_process() {
        let Some(output) = in_a_process("bug::tests::a_panic_on_a_thread_ends_the_process") else {
            ends_the_process();
            thread::spawn(|| panic!("on purpose"));
            thread::sleep(Duration::from_secs(60));
            return;
        };
        assert_eq!(output.status.code(), Some(STATUS));
        let says = String::from_utf8_lossy(&output.stderr);
        assert!(says.contains("on purpose"), "{says}");
    }
}
