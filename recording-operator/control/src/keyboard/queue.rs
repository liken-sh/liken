//! The queue between the reader of the keyboard and the loop of control.

use std::collections::VecDeque;
use std::sync::{Mutex, MutexGuard, PoisonError};

use tokio::sync::Notify;

use crate::keys::{KeyPress, NextField, SPACE_BAR};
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
    shown: Shown,
    /// What was there in the last second, each with the time until then.
    before: Vec<(Shown, Time)>,
    waiting: VecDeque<KeyPress>,
    /// The field that a key opens, while one does.
    field: Option<NextField>,
    /// The field that is open here, because its key waits for the loop.
    ahead: Option<Ahead>,
    /// The same after the loop took the key, until it says what came of it.
    taken: Option<Ahead>,
}

struct Ahead {
    by: u16,
    /// The page on which somebody pressed the key, and the one of the field.
    from: String,
    to: String,
}

/// The page that is open, and the keys that do something on it, in order.
#[derive(Clone, Default, PartialEq)]
struct Shown {
    page: String,
    keys: Vec<u16>,
}

impl Held {
    /// Shows something else, and returns whether the kernel needs another mask.
    fn show(&mut self, page: &str, mut keys: Vec<u16>, now: Time) -> bool {
        keys.sort_unstable();
        keys.dedup();
        let page = page.to_owned();
        let next = Shown { page, keys };
        if next == self.shown {
            return false;
        }
        self.before.retain(|(_, until)| now - *until <= FRESH);
        let before = std::mem::replace(&mut self.shown, next);
        let has_others = before.keys != self.shown.keys;
        self.before.push((before, now));
        has_others
    }

    /// Hands the keys after N to the page that came of it. A key before N can have lit another
    /// row, or N did nothing. The name of a field begins with the one of its page. On any other
    /// page they do nothing, because somebody typed them for a name.
    fn hand_over(&mut self, page: &str) {
        let Some(Ahead { from, to, .. }) = self.taken.take() else {
            return;
        };
        let rest = page.strip_prefix(&from);
        if rest.is_some_and(|rest| rest.is_empty() || rest.starts_with(' ')) {
            for key in self.waiting.iter_mut().filter(|key| key.page == to) {
                page.clone_into(&mut key.page);
            }
        }
    }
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
                shown: Shown {
                    page: page.to_owned(),
                    keys: vec![],
                },
                before: vec![],
                waiting: VecDeque::new(),
                field: None,
                ahead: None,
                taken: None,
            }),
        }
    }

    fn held(&self) -> MutexGuard<'_, Held> {
        self.held.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Says which page is open, and which keys do something on it. `field` is the one that a key
    /// opens there.
    pub fn want(&self, page: &str, codes: Vec<u16>, field: Option<NextField>) {
        let mut held = self.held();
        if held.ahead.is_some() {
            // The loop doesn't know yet that somebody pressed the key.
            return;
        }
        held.hand_over(page);
        held.field = field;
        if held.show(page, codes, self.clock.now()) {
            self.changed.notify_one();
        }
    }

    /// Returns the keys that do something, in order.
    #[must_use]
    pub fn codes(&self) -> Vec<u16> {
        self.held().shown.keys.clone()
    }

    /// Returns when other keys do something.
    pub async fn changed(&self) {
        self.changed.notified().await;
    }

    /// Takes a key from the keyboard. A kernel that refused the mask sends every key, and the
    /// ones that nobody wants end here. A pad takes longer than a key to get here, so the page
    /// and its keys can have changed since somebody hit it.
    ///
    /// Somebody who types fast doesn't wait for the loop after N, or after ← and →. So the field
    /// is open here at once, and the letters are for its page.
    pub fn add(&self, mut key: KeyPress) {
        let mut held = self.held();
        let was_there = held
            .before
            .iter()
            .find(|(_, until)| key.pad && key.at < *until);
        let shown = was_there.map_or(&held.shown, |(shown, _)| shown);
        let has_room = held.waiting.len() < ROOM && shown.keys.contains(&key.code);
        if key.code != SPACE_BAR && !has_room {
            return;
        }
        key.page.clone_from(&shown.page);
        let opens = |field: &mut NextField| !key.pad && field.by.contains(&key.code);
        if let Some(field) = held.field.take_if(opens) {
            held.ahead = Some(Ahead {
                by: key.code,
                from: held.shown.page.clone(),
                to: field.page.clone(),
            });
            if held.show(&field.page, field.keys, self.clock.now()) {
                self.changed.notify_one();
            }
        }
        held.waiting.push_back(key);
        self.ready.notify_one();
    }

    /// Returns the oldest key, and `None` when none waits. After a key, `ready` returns again
    /// when more of them wait.
    pub fn next(&self) -> Option<KeyPress> {
        let mut held = self.held();
        let first = held.waiting.pop_front()?;
        if let Some(ahead) = held.ahead.take_if(|ahead| ahead.by == first.code) {
            held.taken = Some(ahead);
        }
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
