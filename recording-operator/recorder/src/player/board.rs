//! Passes the newest state on to the clients that read it.

use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::time::Duration;

use crate::player::contract::State;

#[derive(Default)]
struct Shown {
    number: u64,
    state: Option<State>,
    is_closed: bool,
}

/// What a client gets next.
#[derive(Debug, PartialEq)]
pub enum Next {
    State(u64, Box<State>),
    Nothing,
    Over,
}

#[derive(Clone, Default)]
pub struct Board(Arc<(Mutex<Shown>, Condvar)>);

impl Board {
    pub fn publish(&self, state: &State) {
        let mut shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        shown.number += 1;
        shown.state = Some(state.clone());
        self.0.1.notify_all();
    }

    pub fn close(&self) {
        let mut shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        shown.is_closed = true;
        self.0.1.notify_all();
    }

    /// Waits for a newer state than the one with the number `seen`. A client
    /// that is slow gets only the newest one.
    pub fn next(&self, seen: u64, limit: Duration) -> Next {
        let shown = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        let shown = self
            .0
            .1
            .wait_timeout_while(shown, limit, |s| s.number == seen && !s.is_closed)
            .unwrap_or_else(PoisonError::into_inner)
            .0;
        match &shown.state {
            Some(state) if shown.number != seen => {
                Next::State(shown.number, Box::new(state.clone()))
            }
            _ if shown.is_closed => Next::Over,
            _ => Next::Nothing,
        }
    }
}
