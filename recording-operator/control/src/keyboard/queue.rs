//! The queue between the reader of the keyboard and the loop of control.

use std::collections::VecDeque;
use std::sync::{Mutex, MutexGuard, PoisonError};

use tokio::sync::Notify;

use crate::keys::{KeyPress, SPACE_BAR};
use crate::now::Clock;
use crate::time::{Span, Time};

/// How many keys can wait for the loop. The loop never waits for anything, so it takes one
/// within milliseconds.
const ROOM: usize = 16;

/// The age at which a hit of a pad does nothing any more.
const FRESH: Span = Span::seconds(1);

/// The keys in the order of the presses. The reader of the keyboard never waits for it. A
/// key is dropped when it is full, and the space bar never is, because a session depends on
/// it.
pub struct KeyQueue {
    clock: Clock,
    /// Wakes the reader, which tells the kernel.
    changed: Notify,
    /// Wakes the loop.
    ready: Notify,
    held: Mutex<Held>,
}

struct Held {
    page: String,
    /// The pages of the last second, each with the time until it was open.
    before: Vec<(String, Time)>,
    wanted: Vec<u16>,
    waiting: VecDeque<KeyPress>,
}

impl KeyQueue {
    /// Begins with a page that is open.
    #[must_use]
    pub fn new(clock: Clock, page: &str) -> Self {
        Self {
            clock,
            changed: Notify::new(),
            ready: Notify::new(),
            held: Mutex::new(Held {
                page: page.to_owned(),
                before: vec![],
                wanted: vec![],
                waiting: VecDeque::new(),
            }),
        }
    }

    fn held(&self) -> MutexGuard<'_, Held> {
        self.held.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Says which page is open, and which keys do something on it.
    pub fn want(&self, page: &str, mut codes: Vec<u16>) {
        codes.sort_unstable();
        let mut held = self.held();
        if page != held.page {
            let now = self.clock.now();
            held.before.retain(|(_, until)| now - *until <= FRESH);
            let before = std::mem::replace(&mut held.page, page.to_owned());
            held.before.push((before, now));
        }
        if codes != held.wanted {
            held.wanted = codes;
            self.changed.notify_one();
        }
    }

    /// Returns the keys that do something, in order.
    #[must_use]
    pub fn codes(&self) -> Vec<u16> {
        self.held().wanted.clone()
    }

    /// Returns when other keys do something.
    pub async fn changed(&self) {
        self.changed.notified().await;
    }

    /// Takes a key from the keyboard. A kernel that refused the mask sends every key, and the
    /// ones that nobody wants end here. A pad takes longer than a key to get here, so the page
    /// can have changed since somebody hit it.
    pub fn add(&self, mut key: KeyPress) {
        let mut held = self.held();
        let has_room = held.waiting.len() < ROOM && held.wanted.contains(&key.code);
        if key.code != SPACE_BAR && !has_room {
            return;
        }
        let was_open = held
            .before
            .iter()
            .find(|(_, until)| key.pad && key.at < *until);
        key.page = was_open.map_or(&held.page, |(page, _)| page).clone();
        held.waiting.push_back(key);
        self.ready.notify_one();
    }

    /// Returns the oldest key, and `None` when none waits. After a key, `ready` returns again
    /// when more of them wait.
    pub fn next(&self) -> Option<KeyPress> {
        let mut held = self.held();
        let first = held.waiting.pop_front()?;
        if !held.waiting.is_empty() {
            self.ready.notify_one();
        }
        Some(first)
    }

    /// Returns when a key waits.
    pub async fn ready(&self) {
        self.ready.notified().await;
    }
}
