//! The titles of a gap, several at once. A title waits for the providers and not for this
//! container, and each client keeps the pace of its own provider.

use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Mutex, PoisonError};
use std::thread;

use crate::catalog::fact::Fact;
use crate::facts::{Title, Work};

/// How many titles the gap had, and at how many of them the fact found what it looks for.
pub struct Counts {
    pub found: usize,
    pub titles: usize,
}

/// Works on each title of the gap. An error ends the pass: no other title starts, and the first
/// error is the one that is returned.
pub fn each_title(
    work: &Work,
    fact: Fact,
    at_once: usize,
    one: impl Fn(&Title) -> Result<bool, String> + Sync,
) -> Result<Counts, String> {
    let ids = work.gap(fact)?;
    let left = Mutex::new(ids.iter());
    let failure: Mutex<Option<String>> = Mutex::new(None);
    let found = AtomicUsize::new(0);
    let next = || match *failure.lock().unwrap_or_else(PoisonError::into_inner) {
        Some(_) => None,
        None => left.lock().unwrap_or_else(PoisonError::into_inner).next(),
    };
    let work_on = |id: &String| {
        work.ending.check()?;
        match work.title(id)?.filter(|title| work.in_scope(&title.path)) {
            Some(title) if work.may_start() => one(&title),
            _ => Ok(false),
        }
    };
    thread::scope(|threads| {
        for _ in 0..at_once {
            threads.spawn(|| {
                while let Some(id) = next() {
                    match work_on(id) {
                        Ok(true) => _ = found.fetch_add(1, Ordering::Relaxed),
                        Ok(false) => {}
                        Err(error) => {
                            failure
                                .lock()
                                .unwrap_or_else(PoisonError::into_inner)
                                .get_or_insert(error);
                        }
                    }
                }
            });
        }
    });
    match failure.into_inner().unwrap_or_else(PoisonError::into_inner) {
        Some(error) => Err(error),
        None => Ok(Counts {
            found: found.into_inner(),
            titles: ids.len(),
        }),
    }
}
