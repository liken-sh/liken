//! Passes the newest state on to whoever reads it.

use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use crate::conductor::contract::State;

#[derive(Default)]
struct Shown {
    number: u64,
    state: Arc<State>,
    is_closed: bool,
}

/// Everybody holds the lock only for a pointer, so a reader that is slow holds
/// nobody up. But a reader can lose its CPU while it has the lock, so the thread
/// that sends the ticks publishes with [`Board::try_publish`].
#[derive(Clone, Default)]
pub struct Board(Arc<(Mutex<Shown>, Condvar)>);

impl Board {
    pub fn publish(&self, state: Arc<State>) {
        let shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        self.show(shown, state);
    }

    /// Publishes a state unless another thread has the lock, and says whether it
    /// did.
    pub fn try_publish(&self, state: &Arc<State>) -> bool {
        let Ok(shown) = self.0.0.try_lock() else {
            return false;
        };
        self.show(shown, Arc::clone(state));
        true
    }

    fn show(&self, mut shown: MutexGuard<'_, Shown>, state: Arc<State>) {
        shown.number += 1;
        let old = std::mem::replace(&mut shown.state, state);
        self.0.1.notify_all();
        drop(shown);
        // This frees the state before, without the lock.
        drop(old);
    }

    #[cfg(test)]
    pub fn while_locked(&self, run: impl FnOnce()) {
        crate::conductor::while_locked(&self.0.0, run);
    }

    pub fn close(&self) {
        let mut shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        shown.is_closed = true;
        self.0.1.notify_all();
    }

    /// The newest state, and its number.
    pub fn newest(&self) -> (u64, Arc<State>) {
        let shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        (shown.number, Arc::clone(&shown.state))
    }

    /// Waits for a newer state than the one with the number `seen`. A reader
    /// that is slow gets only the newest one. After `limit`, the reader gets the
    /// same state again. Returns `None` at the end.
    pub fn next(&self, seen: u64, limit: Duration) -> Option<(u64, Arc<State>)> {
        let shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        let shown = self
            .0
            .1
            .wait_timeout_while(shown, limit, |s| s.number == seen && !s.is_closed)
            .unwrap_or_else(PoisonError::into_inner)
            .0;
        let is_over = shown.is_closed && shown.number == seen;
        (!is_over).then(|| (shown.number, Arc::clone(&shown.state)))
    }
}
