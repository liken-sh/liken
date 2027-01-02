//! When WirePlumber's Bluetooth endpoints count as lost.
//!
//! The rules take a time and what happened, and return the next step. Each time is the time since
//! the start of this WirePlumber. `watch.rs` does the steps.

use std::time::Duration;

/// A new WirePlumber has this long to register.
const GRACE: Duration = Duration::from_secs(60);

/// The time between two checks that count, and the longest pause before a new connection.
pub const INTERVAL: Duration = Duration::from_secs(20);

/// How many checks in a row have to find no registration.
pub const MISSES: u32 = 3;

/// The time between two reads while no signal arrives. If BlueZ changes its UUIDs and sends no
/// PropertiesChanged, nothing else reports the loss.
const RESYNC: Duration = Duration::from_secs(5 * 60);

/// The first pause before a new connection. It doubles up to INTERVAL.
const FIRST_RETRY: Duration = Duration::from_secs(1);

/// How long the bus has for its part of a connection, and for the answer to a read.
pub const ANSWER_LIMIT: Duration = Duration::from_secs(3);

/// What the watch does next.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Step {
    /// Connect to the bus, and subscribe to BlueZ's signals.
    Connect,
    /// Read the profiles of the adapters.
    Read,
    /// The bus didn't answer in time. Drop the connection and report it as failed.
    GiveUp,
    /// The registration is lost.
    Lost,
}

/// What a read of BlueZ found.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Found {
    pub adapters: usize,
    pub registered: bool,
}

#[derive(Clone, Copy, Debug)]
enum State {
    Paused,
    Connecting,
    /// Since when the read runs.
    Reading(Duration),
    Watching,
}

pub struct Registration {
    state: State,
    /// When the state ends if nothing happens.
    until: Duration,
    /// A read before this time doesn't count as a miss.
    first_miss: Duration,
    misses: u32,
    /// When the next miss counts.
    next_miss: Duration,
    /// BlueZ sent a signal that no read has followed yet.
    changed: bool,
    /// The pause before the last connection, or nothing after a read that worked.
    retry: Option<Duration>,
}

impl Registration {
    /// The first connection is due at once. The three checks of a WirePlumber that never registers
    /// are at 20, 40, and 60 seconds, so it gets the whole minute.
    pub fn new() -> Registration {
        Registration {
            state: State::Paused,
            until: Duration::ZERO,
            first_miss: GRACE - (MISSES - 1) * INTERVAL,
            misses: 0,
            next_miss: Duration::ZERO,
            changed: false,
            retry: None,
        }
    }

    /// When `due` has to be called, if nothing happens before.
    pub fn deadline(&self) -> Duration {
        self.until
    }

    /// Returns the step for a deadline that has passed.
    pub fn due(&mut self, now: Duration) -> Option<Step> {
        if now < self.until {
            return None;
        }
        match self.state {
            State::Paused => {
                self.state = State::Connecting;
                self.until = now + ANSWER_LIMIT;
                // What an earlier connection saw doesn't count, because bluetoothd can be another.
                self.misses = 0;
                self.changed = false;
                Some(Step::Connect)
            }
            State::Connecting | State::Reading(_) => Some(Step::GiveUp),
            State::Watching => Some(self.read(now)),
        }
    }

    /// The connection has its subscriptions.
    pub fn subscribed(&mut self, now: Duration) -> Step {
        self.read(now)
    }

    /// BlueZ sent a signal about the profiles of an adapter.
    pub fn changed(&mut self, now: Duration) -> Option<Step> {
        self.changed = true;
        matches!(self.state, State::Watching).then(|| self.read(now))
    }

    /// The connection failed, or bluetoothd has another owner. It returns the pause before the
    /// next connection when this is the first failure after a read that worked.
    pub fn failed(&mut self, now: Duration) -> Option<Duration> {
        let first = self.retry.is_none();
        let pause = self
            .retry
            .map_or(FIRST_RETRY, |pause| (pause * 2).min(INTERVAL));
        self.retry = Some(pause);
        self.state = State::Paused;
        self.until = now + pause;
        first.then_some(pause)
    }

    /// Reports whether the next read that works is the first one after a failure.
    pub fn is_reconnecting(&self) -> bool {
        self.retry.is_some()
    }

    /// BlueZ answered a read.
    pub fn found(&mut self, now: Duration, found: Found) -> Option<Step> {
        let State::Reading(started) = self.state else {
            return None;
        };
        self.retry = None;
        self.state = State::Watching;
        if found.registered || found.adapters == 0 {
            if found.registered {
                self.first_miss = Duration::ZERO;
            }
            self.misses = 0;
            self.until = now + RESYNC;
        } else if started < self.first_miss {
            self.until = self.first_miss;
        } else if self.misses == 0 || started >= self.next_miss {
            self.misses += 1;
            // BlueZ can have sent a signal about a return while it answered this read. So one more
            // read decides, and a signal during that one puts off nothing.
            if self.misses == MISSES && self.changed {
                return Some(self.read(now));
            }
            if self.misses >= MISSES {
                return Some(Step::Lost);
            }
            self.next_miss = now + INTERVAL;
            self.until = self.next_miss;
        } else {
            // A burst of signals can show a return at once, but another miss counts only after
            // a whole interval.
            self.until = self.next_miss;
        }
        self.changed.then(|| self.read(now))
    }

    fn read(&mut self, now: Duration) -> Step {
        self.state = State::Reading(now);
        self.until = now + ANSWER_LIMIT;
        self.changed = false;
        Step::Read
    }
}

impl Default for Registration {
    fn default() -> Registration {
        Registration::new()
    }
}
