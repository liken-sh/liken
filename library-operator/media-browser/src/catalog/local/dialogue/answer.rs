// The thread that answers what a person types. A key starts a new ask and
// ends the read of the one before it, so the answer on the wall is always
// for the newest text, and a slow read never holds back a fast one.

use std::sync::{Arc, Mutex, MutexGuard};
use std::thread;
use std::time::Duration;

use rusqlite::InterruptHandle;

use super::{Files, titles};
use crate::catalog::Change;
use crate::catalog::dialogue::ask::{Ask, Words};
use crate::catalog::dialogue::index::{self, Reader};
use crate::catalog::dialogue::{Heard, How};
use crate::catalog::local::clock::Clock;
use crate::catalog::local::updates::Shared;

// How long the typing must pause before a read that the next key would
// most likely throw away: a last word of one or two letters, and the wider
// reads.
const PAUSE: Duration = Duration::from_millis(250);

// The most videos one read answers. A phrase that reaches it is one that
// names no title.
const READ: usize = 25;

/// The newest ask and the newest answer, between the frame's thread and
/// the one that reads.
pub(super) struct Asks {
    // The revision counts the asks, and its signal wakes the thread.
    turn: Shared,
    ask: Mutex<Option<Ask>>,
    reading: Mutex<Option<InterruptHandle>>,
    heard: Mutex<Option<Heard>>,
    window: Arc<Shared>,
}

impl Asks {
    pub fn new(window: Arc<Shared>) -> Self {
        Self {
            turn: Shared::default(),
            ask: Mutex::default(),
            reading: Mutex::default(),
            heard: Mutex::default(),
            window,
        }
    }

    pub fn ask(&self, ask: Option<Ask>) {
        *held(&self.ask) = ask;
        *held(&self.heard) = None;
        self.turn.mark(Change::Catalog);
        self.interrupt();
    }

    pub fn heard(&self) -> Option<Heard> {
        held(&self.heard).take()
    }

    pub fn halt(&self) {
        self.turn.halt();
        self.interrupt();
    }

    fn interrupt(&self) {
        if let Some(reading) = &*held(&self.reading) {
            reading.interrupt();
        }
    }

    fn turn(&self) -> u64 {
        *held(&self.turn.revision)
    }

    // Whether this turn is still the newest.
    fn stands(&self, turn: u64) -> bool {
        !self.turn.stopping() && self.turn() == turn
    }

    // Wait for a turn after this one.
    fn next(&self, turn: u64, clock: &mut impl Clock) -> Option<u64> {
        let mut now = held(&self.turn.revision);
        while !self.turn.stopping() {
            if *now != turn {
                return Some(*now);
            }
            now = clock.wait(&self.turn, now, None);
        }
        None
    }

    // Wait out a pause in the typing. The answer is whether it held.
    fn pause(&self, turn: u64, clock: &mut impl Clock) -> bool {
        let until = clock.now() + PAUSE;
        let mut now = held(&self.turn.revision);
        while !self.turn.stopping() && *now == turn {
            let left = until.saturating_duration_since(clock.now());
            if left.is_zero() {
                return true;
            }
            now = clock.wait(&self.turn, now, Some(left));
        }
        false
    }

    // Give one turn's answer to the browser, unless a newer ask came.
    fn publish(&self, turn: u64, heard: Heard) {
        if !self.stands(turn) {
            return;
        }
        *held(&self.heard) = Some(heard);
        let wake = held(&self.window.wake).clone();
        if let Some(wake) = wake {
            wake();
        }
    }
}

// A lock whose value is whole even where a thread that held it ended.
fn held<T>(lock: &Mutex<T>) -> MutexGuard<'_, T> {
    lock.lock().unwrap_or_else(|held| held.into_inner())
}

pub(super) fn follow(
    files: Arc<Files>,
    asks: Arc<Asks>,
    changes: Arc<Shared>,
    mut clock: impl Clock,
) {
    thread::spawn(move || {
        let mut turn = 0;
        while let Some(next) = asks.next(turn, &mut clock) {
            turn = next;
            let ask = held(&asks.ask).clone();
            let Some(ask) = ask else {
                continue;
            };
            let Some(words) = ask.words() else {
                continue;
            };
            if words.starting() && !asks.pause(turn, &mut clock) {
                continue;
            }
            if let Err(error) = answer(&files, &asks, turn, &ask, &words, &mut clock) {
                if index::torn(&error) {
                    files.damaged(&changes);
                }
                // An interrupted read is an error too, and a turn that no
                // longer stands publishes nothing.
                asks.publish(turn, none(&ask));
            }
            *held(&asks.reading) = None;
        }
    });
}

fn none(ask: &Ask) -> Heard {
    Heard {
        text: ask.text.clone(),
        ..Heard::default()
    }
}

// Read one ask: the words as they were typed first, then the same words
// close together, and then the reads that forgive a wrong word, which run
// only where the first two found nothing.
fn answer(
    files: &Files,
    asks: &Asks,
    turn: u64,
    ask: &Ask,
    words: &Words,
    clock: &mut impl Clock,
) -> rusqlite::Result<()> {
    // The connection is this read's own, because the index can be a new
    // file since the last one.
    let reader = Reader::open(&files.dialogue.index)?;
    *held(&asks.reading) = Some(reader.interrupt());
    if !asks.stands(turn) {
        return Ok(());
    }
    let mut titles = titles::Titles::open(&files.database, &reader, &files.dialogue.languages)?;

    let exact = reader.matching(&words.phrase(), READ)?;
    let wider = words.wider(exact.len());
    if !exact.is_empty() {
        let how = match exact.len() < READ {
            true => How::Exact,
            false => How::Common,
        };
        asks.publish(
            turn,
            Heard {
                text: ask.text.clone(),
                lines: titles.lines(&exact, &[], ask, words)?,
                how,
                more: wider,
            },
        );
    }
    if !wider || !asks.pause(turn, clock) {
        return Ok(());
    }

    let mut loose = reader.matching(&words.near(), READ)?;
    loose.retain(|id| !exact.contains(id));
    // A line with a word wrong is a hit only where no video says them all.
    if exact.is_empty() {
        for expression in words.forgiving() {
            if !loose.is_empty() {
                break;
            }
            loose = reader.matching(&expression, READ)?;
        }
    }
    asks.publish(
        turn,
        Heard {
            text: ask.text.clone(),
            lines: titles.lines(&exact, &loose, ask, words)?,
            how: match exact.is_empty() {
                true => How::Loose,
                false => How::Exact,
            },
            more: false,
        },
    );
    Ok(())
}

#[cfg(test)]
mod tests {
    use std::time::Instant;

    use rusqlite::Connection;

    use super::*;

    fn typed(text: &str) -> Option<Ask> {
        Some(Ask {
            text: text.into(),
            named: Vec::new(),
        })
    }

    #[test]
    fn the_answer_to_a_text_that_was_typed_over_is_thrown_away() {
        let asks = Asks::new(Arc::new(Shared::default()));
        asks.ask(typed("bring the lantern"));
        let turn = asks.turn();
        asks.publish(turn, none(&typed("bring the lantern").unwrap()));
        assert_eq!(asks.heard().unwrap().text, "bring the lantern");

        asks.ask(typed("bring the rope"));
        asks.publish(turn, none(&typed("bring the lantern").unwrap()));
        assert!(asks.heard().is_none());
    }

    // The read counts for ever, so only an interrupt ends it. One that
    // comes before the read starts ends nothing, so the asks go on until
    // it does.
    #[test]
    fn a_new_text_ends_the_read_of_the_one_before() {
        let asks = Asks::new(Arc::new(Shared::default()));
        let connection = Connection::open_in_memory().unwrap();
        *held(&asks.reading) = Some(connection.get_interrupt_handle());
        let read = thread::spawn(move || {
            connection.query_row(
                "WITH RECURSIVE count (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM count) \
                 SELECT MAX(n) FROM count",
                (),
                |row| row.get::<_, i64>(0),
            )
        });
        let deadline = Instant::now() + Duration::from_secs(10);
        while !read.is_finished() {
            assert!(Instant::now() < deadline, "the read goes on");
            asks.ask(typed("bring the lantern"));
            thread::sleep(Duration::from_millis(1));
        }
        assert!(read.join().unwrap().is_err());
    }
}
