//! Ends the process when the window shows an old picture.
//!
//! A compositor keeps showing the last picture of a client that no longer
//! draws. After a lost GPU device, or a call into the driver that never
//! returns, the panel would show that picture, and no key would change it,
//! until somebody restarts the pod. The watchdog doesn't see it, because the
//! window is still there. So the frame loop marks each moment at which the
//! window is up to date, and a thread of its own ends the process when the
//! marks stop. The window then closes, and the kubelet starts the container
//! again.

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::mpsc;
use std::time::Duration;

/// The exit code of a client whose window shows an old picture. It isn't
/// `NO_WINDOW`, because the compositor did its part.
pub const OLD_PICTURE: i32 = 8;

/// How many checks in a row find no new mark before the process ends. The
/// guard counts checks and not time, so a process that was paused as a whole
/// has this many checks to draw again.
const CHECKS: u32 = 15;

/// How long the exit waits for its message. A busy machine can take a moment
/// to run the thread that prints it.
const MESSAGE_LIMIT: Duration = Duration::from_secs(2);

/// The moments at which the window was up to date.
#[derive(Debug, Clone, Default)]
pub struct Marks {
    count: Arc<AtomicU64>,
    off: Arc<AtomicBool>,
}

impl Marks {
    /// Records that the window shows the present page.
    pub fn mark(&self) {
        self.count.fetch_add(1, Ordering::Relaxed);
    }

    /// Ends the guard's thread. On wgpu's GL backend, presenting a frame
    /// waits in the driver for as long as nobody can see the window, such as
    /// under a film. The guard can't tell that from a driver that hangs, and a
    /// new window could cover the film.
    pub fn end_guard(&self) {
        eprintln!(
            "media-browser: wgpu draws with OpenGL, which waits while the window is hidden, \
             so an old picture doesn't end this client"
        );
        self.off.store(true, Ordering::Relaxed);
    }

    fn count(&self) -> u64 {
        self.count.load(Ordering::Relaxed)
    }

    fn off(&self) -> bool {
        self.off.load(Ordering::Relaxed)
    }
}

/// Starts the thread, which ends the process after `limit` without a mark.
/// `ask` wakes the frame loop. A loop with nothing to do sleeps, and the
/// thread has to tell it from one that hangs.
pub fn start(limit: Duration, marks: Marks, ask: impl Fn() + Send + 'static) {
    std::thread::spawn(move || {
        let mut checks = Checks::default();
        loop {
            std::thread::sleep(limit / CHECKS);
            if marks.off() {
                return;
            }
            match checks.check(marks.count()) {
                Verdict::Current => {}
                Verdict::Ask => ask(),
                Verdict::Old => end(&format!(
                    "the window has shown an old picture for {} seconds",
                    limit.as_secs_f64()
                )),
            }
        }
    });
}

/// Ends the process at once with [`OLD_PICTURE`].
pub fn end(reason: &str) -> ! {
    let text = format!(
        "media-browser: {reason}, so the client exits with code {OLD_PICTURE} to start again"
    );
    // The thread that hangs can hold the lock of stderr, so another thread
    // prints the message, and the exit waits for it only for a while. A pod at
    // its limit of processes starts no thread. `thread::spawn` would panic then
    // and end only the guard, so the error is ignored and the message is lost.
    // The channel closes when the thread has printed, or never started.
    let (printing, printed) = mpsc::channel::<()>();
    let _ = std::thread::Builder::new().spawn(move || {
        eprintln!("{text}");
        drop(printing);
    });
    let _ = printed.recv_timeout(MESSAGE_LIMIT);
    // SAFETY: _exit has no preconditions. `std::process::exit` would run the
    // exit handlers of the GPU driver, and they can wait for the thread that
    // hangs.
    unsafe { libc::_exit(OLD_PICTURE) }
}

#[derive(Debug, PartialEq)]
enum Verdict {
    /// There was a mark since the last check.
    Current,
    Ask,
    Old,
}

#[derive(Debug, Default)]
struct Checks {
    seen: u64,
    missed: u32,
}

impl Checks {
    fn check(&mut self, marks: u64) -> Verdict {
        if marks != self.seen {
            self.seen = marks;
            self.missed = 0;
            return Verdict::Current;
        }
        self.missed += 1;
        if self.missed < CHECKS {
            Verdict::Ask
        } else {
            Verdict::Old
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // The thread owns `ask`, so the channel closes when the thread ends. The
    // limit is long enough that a slow test run doesn't reach it, because the
    // guard would end the test process.
    #[test]
    fn a_guard_that_is_ended_asks_and_ends_nobody() {
        let marks = Marks::default();
        let (sender, asked) = mpsc::channel();
        start(Duration::from_secs(6), marks.clone(), move || {
            let _ = sender.send(());
        });
        asked
            .recv_timeout(Duration::from_secs(5))
            .expect("a loop without marks is asked");

        marks.end_guard();

        while asked.recv_timeout(Duration::from_secs(5)).is_ok() {}
        assert_eq!(asked.try_recv(), Err(mpsc::TryRecvError::Disconnected));
    }

    #[test]
    fn a_loop_that_marks_is_never_old() {
        let mut checks = Checks::default();
        for marks in 1..100 {
            assert_eq!(checks.check(marks), Verdict::Current);
        }
    }

    #[test]
    fn a_loop_without_marks_is_asked_and_then_old() {
        let mut checks = Checks::default();
        checks.check(1);
        for _ in 1..CHECKS {
            assert_eq!(checks.check(1), Verdict::Ask);
        }
        assert_eq!(checks.check(1), Verdict::Old);
    }

    #[test]
    fn a_mark_starts_the_count_again() {
        let mut checks = Checks::default();
        for _ in 1..CHECKS {
            checks.check(0);
        }
        assert_eq!(checks.check(1), Verdict::Current);
        assert_eq!(checks.check(1), Verdict::Ask);
    }
}
