//! The notes that people play, from the listener's `GET /notes`, and the hits of the pads in
//! them.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use tokio::time::sleep;

use super::http::Client;
use super::lines::{Following, Hears, LineStream};
use super::{Tell, lock, read};
use crate::keys::KeyPress;
use crate::now::Clock;
use crate::room::notebook::{Notebook, Notes};
use crate::room::pads::{PadReader, PadWiring, SETTLED};

/// How long the listener can say nothing. It repeats its line each second.
const SILENCE: Duration = Duration::from_secs(3);

/// Gets each pad that somebody hits. It returns at once.
pub type Hit = Arc<dyn Fn(KeyPress) + Send + Sync>;

struct Book {
    notes: Notebook,
    pads: PadReader,
}

#[derive(Clone)]
struct Shared {
    book: Arc<Mutex<Book>>,
    clock: Clock,
    hit: Hit,
    tell: Tell,
    /// The feed ended. It can still have a line of a room that is wired in another way now.
    ended: Arc<AtomicBool>,
}

/// Keeps the notebook of one listener, and reads the pads.
pub struct ListenerFeed {
    shared: Shared,
    _following: Following,
}

struct Listener(Shared);

impl Hears for Listener {
    fn asks(&mut self) {
        let now = self.0.clock.now();
        lock(&self.0.book).pads.asks(now);
    }

    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let arrival = self.0.clock.now();
        let mut line: Notes = read(line)?;
        let heard = {
            let mut book = lock(&self.0.book);
            let hits = book.pads.hear(&mut line, arrival);
            if hits.is_ok() {
                book.notes.hear(line, arrival);
            }
            let heard = hits.map(|hits| self.0.hand_on(hits));
            if book.pads.is_open() {
                self.0.settle_later();
            }
            heard
        };
        (self.0.tell)();
        heard
    }

    fn ended(&mut self) {
        {
            let mut book = lock(&self.0.book);
            book.notes.close(self.0.clock.now());
            book.pads.ends();
        }
        (self.0.tell)();
    }
}

impl Shared {
    fn hand_on(&self, hits: impl IntoIterator<Item = KeyPress>) {
        for each in hits {
            if !self.ended.load(Ordering::Relaxed) {
                (self.hit)(each);
            }
        }
    }

    /// Looks again once no harder note can belong to the open hit.
    fn settle_later(&self) {
        let shared = self.clone();
        tokio::spawn(async move {
            sleep(Duration::from_nanos(
                SETTLED.as_nanoseconds().unsigned_abs(),
            ))
            .await;
            let mut book = lock(&shared.book);
            let hit = book.pads.settle(shared.clock.now());
            shared.hand_on(hit);
        });
    }
}

impl ListenerFeed {
    /// Follows the listener at an address. The times of its notes count from `clock.began()`.
    #[must_use]
    pub fn start(
        client: Client,
        address: String,
        pads: Option<PadWiring>,
        clock: Clock,
        hit: Hit,
        tell: Tell,
    ) -> Self {
        let began = clock.began();
        let shared = Shared {
            book: Arc::new(Mutex::new(Book {
                notes: Notebook::new(began),
                pads: PadReader::new(pads, began),
            })),
            clock,
            hit,
            tell,
            ended: Arc::default(),
        };
        let stream = LineStream {
            program: "listener",
            client,
            address,
            path: "/notes".to_owned(),
            silence: SILENCE,
            paced: false,
        };
        Self {
            _following: stream.follow(Listener(shared.clone())),
            shared,
        }
    }

    /// Calls `act` with the notebook.
    pub fn read<T>(&self, act: impl FnOnce(&mut Notebook) -> T) -> T {
        act(&mut lock(&self.shared.book).notes)
    }

    /// Says whether a hit would count now, and whether one of the pads that begin or end
    /// something would too.
    #[must_use]
    pub fn pads_work(&self) -> (bool, bool) {
        lock(&self.shared.book).pads.works(self.shared.clock.now())
    }
}

impl Drop for ListenerFeed {
    fn drop(&mut self) {
        // The lock ends a hit that is on its way.
        let _book = lock(&self.shared.book);
        self.shared.ended.store(true, Ordering::Relaxed);
    }
}
