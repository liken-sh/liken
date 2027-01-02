//! What the threads that listen tell the reporter: changes of the catalog, and messages of the bus.

use std::collections::BTreeMap;
use std::os::fd::OwnedFd;
use std::sync::{Mutex, PoisonError};
use std::time::Duration;

use rustix::event::{EventfdFlags, eventfd};
use sqlite_client::Cursor;

use crate::catalog::gaps::ReopenTimes;
use crate::catalog::runs::RUNS;
use crate::catalog::{Catalog, TABLES};
use crate::ending::{Ended, Ending};
use crate::log::Log;

/// The pause after the catalog could not be read.
pub const RETRY: Duration = Duration::from_secs(5);

/// Everything that came since the last look.
#[derive(Debug, Default, PartialEq)]
pub struct Changed {
    /// A run started, ended, or went away.
    pub runs: bool,
    /// Something in the catalog changed.
    pub rows: bool,
    /// The new refresh times of a library, or `None` when the operator has cleared them.
    pub refresh: BTreeMap<String, Option<ReopenTimes>>,
}

/// The changes, and a file that is readable while there are some.
pub struct News {
    changed: Mutex<Changed>,
    bell: OwnedFd,
}

impl News {
    pub fn new() -> Result<Self, String> {
        let bell = eventfd(0, EventfdFlags::CLOEXEC | EventfdFlags::NONBLOCK)
            .map_err(|error| format!("could not make the event file of the reporter: {error}"))?;
        Ok(Self {
            changed: Mutex::default(),
            bell,
        })
    }

    pub fn tell(&self, change: impl FnOnce(&mut Changed)) {
        change(&mut self.changed.lock().unwrap_or_else(PoisonError::into_inner));
        // The file is full only when it is readable already.
        let _ = rustix::io::write(&self.bell, &1_u64.to_ne_bytes());
    }

    /// Takes what came. What comes from now on makes the file readable again.
    pub fn take(&self) -> Changed {
        let _ = rustix::io::read(&self.bell, &mut [0_u8; 8]);
        std::mem::take(&mut self.changed.lock().unwrap_or_else(PoisonError::into_inner))
    }

    /// Returns once something came, or the time passed.
    pub fn wait(&self, ending: &Ending, limit: Option<Duration>) -> Result<(), Ended> {
        ending.wait_for(&[std::os::fd::AsFd::as_fd(&self.bell)], limit)?;
        Ok(())
    }
}

/// Tells every change of the catalog after the cursor, until the end.
pub fn follow(catalog: &Catalog, since: Cursor, news: &News, log: &Log, ending: &Ending) {
    let tables = TABLES.map(|table| table.name);
    let mut changes = catalog.store().changes(&tables, since);
    while !ending.came() {
        match changes.next(&catalog.stop().only()) {
            Ok(found) => news.tell(|changed| {
                changed.runs |= found.tables.iter().any(|table| table == RUNS.name);
                changed.rows |= !found.tables.is_empty();
            }),
            Err(error) => {
                if ending.came() {
                    return;
                }
                log.line(&format!("could not follow the catalog: {error}"));
                let _ = ending.wait(RETRY);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn what_came_is_taken_once() {
        let (ending, _end) = Ending::by_hand().unwrap();
        let news = News::new().unwrap();
        news.tell(|changed| changed.rows = true);
        news.tell(|changed| changed.runs = true);

        news.wait(&ending, None).unwrap();

        let all = Changed {
            runs: true,
            rows: true,
            refresh: BTreeMap::new(),
        };
        assert_eq!(news.take(), all);
        assert_eq!(news.take(), Changed::default());
        let passed = ending.wait_for(
            &[std::os::fd::AsFd::as_fd(&news.bell)],
            Some(Duration::ZERO),
        );
        assert!(!passed.unwrap(), "the file is still readable");
    }
}
