//! Wakes the clock thread when another thread arms a timer or moves its
//! deadline earlier. The clock waits with no timeout while no timer is
//! armed, so without this signal it would not see a timer that the reader
//! thread or [`crate::Bus::sleep`] arms.

use std::sync::{Condvar, Mutex};
use std::time::Instant;

/// The signal count prevents a lost wakeup. The clock reads it before it
/// reads the deadline, and `wait` returns at once if it has changed since,
/// so a timer armed between that read and the wait still ends the wait.
#[derive(Debug, Default)]
pub(super) struct Alarm {
    state: Mutex<State>,
    changed: Condvar,
}

#[derive(Debug, Default)]
struct State {
    signals: u64,
    closed: bool,
    #[cfg(test)]
    next_wait: Option<std::sync::mpsc::Sender<Option<Instant>>>,
}

impl Alarm {
    #[cfg(test)]
    pub(super) fn next_wait(&self) -> std::sync::mpsc::Receiver<Option<Instant>> {
        let (send, receive) = std::sync::mpsc::channel();
        self.lock().next_wait = Some(send);
        receive
    }

    /// The number of signals so far, to pass to [`Alarm::wait`].
    pub(super) fn signal_count(&self) -> u64 {
        self.lock().signals
    }

    /// Wakes the clock because a timer was armed or moved earlier.
    pub(super) fn signal(&self) {
        self.lock().signals += 1;
        self.changed.notify_all();
    }

    /// Makes every `wait` return false, so the clock thread ends after the
    /// client drops its reader. A wait with no deadline would otherwise
    /// never return.
    pub(super) fn close(&self) {
        self.lock().closed = true;
        self.changed.notify_all();
    }

    /// Waits until `deadline`, or with no timeout when it is `None`, and
    /// returns early on a signal after `signals_before` was read. Returns
    /// false only when the alarm is closed. The loop waits again after a
    /// spurious wakeup of the condition variable.
    pub(super) fn wait(&self, signals_before: u64, deadline: Option<Instant>) -> bool {
        let mut state = self.lock();
        // A spurious wake stays in this call. It must not consume the
        // observer for the next call.
        #[cfg(test)]
        let mut first_wait = true;
        loop {
            if state.closed {
                return false;
            }
            if state.signals != signals_before {
                return true;
            }
            let remaining = deadline.map(|at| at.saturating_duration_since(Instant::now()));
            if remaining.is_some_and(|time| time.is_zero()) {
                return true;
            }
            // Report the wait under the lock. A test that then signals cannot
            // acquire the lock until the condition variable releases it.
            #[cfg(test)]
            if std::mem::take(&mut first_wait)
                && let Some(send) = state.next_wait.take()
            {
                send.send(deadline).expect("the alarm test ended early");
            }
            state = match remaining {
                None => self
                    .changed
                    .wait(state)
                    .expect("the alarm lock is poisoned"),
                Some(time) => {
                    self.changed
                        .wait_timeout(state, time)
                        .expect("the alarm lock is poisoned")
                        .0
                }
            };
        }
    }

    fn lock(&self) -> std::sync::MutexGuard<'_, State> {
        self.state.lock().expect("the alarm lock is poisoned")
    }
}

#[cfg(test)]
mod tests;
