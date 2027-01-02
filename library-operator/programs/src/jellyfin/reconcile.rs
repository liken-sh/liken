//! The reading of everything that Jellyfin has, whenever the recorder comes online. An event of
//! Jellyfin is posted once and nobody keeps it. So what a person does in Jellyfin while the role or
//! the recorder is down comes only with this reading.

use std::sync::{Condvar, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use super::history::{History, Left, Whose};
use super::limit::Limit;
use super::retry;
use crate::log::Log;

/// The requests for a reading. Several that come during one reading cause one more.
#[derive(Default)]
pub struct Requests {
    state: Mutex<State>,
    changed: Condvar,
}

#[derive(Default)]
struct State {
    is_asked: bool,
    has_ended: bool,
}

/// What a wait for a request ended with.
#[derive(Debug, PartialEq, Eq)]
pub enum Next {
    Asked,
    /// The time passed first.
    Late,
    Ended,
}

impl Requests {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn ask(&self) {
        self.state().is_asked = true;
        self.changed.notify_all();
    }

    pub fn end(&self) {
        self.state().has_ended = true;
        self.changed.notify_all();
    }

    /// Takes the next request. Without a time it waits for as long as it takes.
    pub fn next(&self, time: Option<Duration>) -> Next {
        let is_quiet = |state: &mut State| !state.is_asked && !state.has_ended;
        let state = self.state();
        let mut state = match time {
            Some(time) => {
                let waited = self.changed.wait_timeout_while(state, time, is_quiet);
                waited.unwrap_or_else(PoisonError::into_inner).0
            }
            None => self
                .changed
                .wait_while(state, is_quiet)
                .unwrap_or_else(PoisonError::into_inner),
        };
        match (state.has_ended, std::mem::take(&mut state.is_asked)) {
            (true, _) => Next::Ended,
            (false, true) => Next::Asked,
            (false, false) => Next::Late,
        }
    }
}

/// What to read next. What Jellyfin refused is read again after a while: a new pod can ask before
/// the network policy lets it through, and the next request can be days away. The users that
/// Jellyfin gave aren't read again, so nobody's plays are sent twice.
#[derive(Default)]
pub struct Schedule {
    unread: Option<Whose>,
    failures: u32,
}

impl Schedule {
    /// Returns how long to wait for a request before the next reading.
    pub fn wait(&self) -> Option<Duration> {
        self.unread.is_some().then(|| retry::wait(self.failures))
    }

    /// Returns whom to read, or none at the end.
    pub fn begin(&mut self, next: Next) -> Option<Whose> {
        match (next, self.unread.take()) {
            (Next::Ended, _) => None,
            (Next::Late, Some(whose)) => Some(whose),
            (Next::Asked, _) | (Next::Late, None) => {
                self.failures = 0;
                Some(Whose::Everybody)
            }
        }
    }

    /// Takes what Jellyfin refused.
    pub fn end(&mut self, unread: Option<Whose>) {
        self.unread = unread;
        self.failures += 1;
    }
}

/// Reads for each request until the end.
pub fn run(
    history: &History,
    log: &Log,
    requests: &Requests,
    limit: &Limit,
    pause: &dyn Fn(Duration),
) {
    let mut schedule = Schedule::default();
    while let Some(whose) = schedule.begin(requests.next(schedule.wait())) {
        schedule.end(once(history, log, &whose, limit, pause));
        if let Some(wait) = schedule.wait().filter(|_| limit.left().is_ok()) {
            log.line(&format!(
                "the jellyfin reconcile reads the rest again in {}s",
                wait.as_secs()
            ));
        }
    }
}

/// Does one reading, and returns what Jellyfin refused.
pub fn once(
    history: &History,
    log: &Log,
    whose: &Whose,
    limit: &Limit,
    pause: &dyn Fn(Duration),
) -> Option<Whose> {
    let Left {
        counts,
        unread,
        errors,
    } = history.send(whose, limit, pause);
    if !errors.is_empty() {
        let refused = match &unread {
            Some(Whose::These(users)) => users.len(),
            _ => 0,
        };
        log.line(&format!(
            "the jellyfin reconcile read {} users and could not read {refused}: {}",
            counts.users,
            errors.join("\n"),
        ));
    }
    log.line(&format!(
        "reconciled {} users with jellyfin: {} plays published, {} items skipped",
        counts.users, counts.published, counts.skipped,
    ));
    unread
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn requests_that_come_together_are_one() {
        let requests = Requests::default();
        requests.ask();
        requests.ask();
        assert_eq!(requests.next(None), Next::Asked);
        assert_eq!(requests.next(Some(Duration::ZERO)), Next::Late);
        requests.ask();
        requests.end();
        assert_eq!(requests.next(None), Next::Ended);
    }
}
