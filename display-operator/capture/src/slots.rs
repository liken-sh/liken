//! How many captures an output has at the same time. A capture costs a pass of the GPU and an
//! encoder, and a small node has one.

use crate::failure::{Failure, Reason};
use std::collections::HashMap;
use std::sync::{Arc, Mutex, PoisonError};

/// The captures that run, by connector, with the oldest first.
#[derive(Debug)]
pub struct Slots {
    limit: usize,
    running: Mutex<HashMap<String, Vec<Running>>>,
}

#[derive(Debug)]
struct Running {
    number: u64,
    /// The Unix time of its end, or nothing when it runs until its client leaves.
    ends: Option<u64>,
}

/// The place of one capture, which is free again when this goes away.
#[derive(Debug)]
pub struct Slot {
    slots: Arc<Slots>,
    connector: String,
    number: u64,
}

impl Slots {
    /// Slots for `limit` captures of each output.
    pub fn new(limit: usize) -> Arc<Self> {
        Arc::new(Slots {
            limit,
            running: Mutex::default(),
        })
    }

    /// Takes a place, or says when the oldest capture ends.
    pub fn take(self: &Arc<Self>, connector: &str, ends: Option<u64>) -> Result<Slot, Failure> {
        let mut running = self.running.lock().unwrap_or_else(PoisonError::into_inner);
        let held = running.entry(connector.to_string()).or_default();
        if held.len() >= self.limit {
            return Err(Failure {
                reason: Reason::Busy,
                message: format!("{connector} is being captured"),
                until: held.first().and_then(|oldest| oldest.ends),
            });
        }
        let number = held.last().map_or(0, |newest| newest.number + 1);
        held.push(Running { number, ends });
        Ok(Slot {
            slots: self.clone(),
            connector: connector.to_string(),
            number,
        })
    }
}

impl Drop for Slot {
    fn drop(&mut self) {
        let mut running = self
            .slots
            .running
            .lock()
            .unwrap_or_else(PoisonError::into_inner);
        if let Some(held) = running.get_mut(&self.connector) {
            held.retain(|capture| capture.number != self.number);
            if held.is_empty() {
                running.remove(&self.connector);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_output_has_as_many_captures_as_the_limit() {
        let slots = Slots::new(2);
        let first = slots.take("DP-1", None).expect("the first place");
        let second = slots.take("DP-1", Some(7)).expect("the second place");
        let busy = slots.take("DP-1", None).expect_err("a third");
        assert_eq!((busy.reason, busy.until), (Reason::Busy, None));
        assert!(slots.take("DP-2", None).is_ok(), "another output is free");

        // The answer names the oldest capture that still runs.
        drop(first);
        let third = slots.take("DP-1", Some(9)).expect("the place of the first");
        assert_eq!(
            slots.take("DP-1", None).expect_err("a fourth").until,
            Some(7)
        );
        drop(second);
        drop(third);
        assert!(slots.running.lock().expect("the list").is_empty());
    }
}
