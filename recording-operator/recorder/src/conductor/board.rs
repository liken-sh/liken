//! Passes the newest state on to whoever reads it.

use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::time::Duration;

use crate::conductor::contract::State;

#[derive(Default)]
struct Shown {
    number: u64,
    state: Arc<State>,
    is_closed: bool,
}

/// The conductor holds the lock only to replace a pointer, so a reader that is
/// slow never holds it up.
#[derive(Clone, Default)]
pub struct Board(Arc<(Mutex<Shown>, Condvar)>);

impl Board {
    pub fn publish(&self, state: State) {
        let state = Arc::new(state);
        let mut shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        shown.number += 1;
        shown.state = state;
        self.0.1.notify_all();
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
