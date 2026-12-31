//! `GET /clocks`: which frame of the files belonged to which moment, for each second
//! of the last hours.
//!
//! `GET /state` says that only for now, and a client that was away can't find out later
//! where in the files the sound was missing. This is a client of the [`Board`] like the
//! ones of `GET /state`, on a thread of its own. The writer's thread knows nothing of it,
//! and never takes its lock.

use std::collections::VecDeque;
use std::io::{self, Write};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::Serialize;

use crate::overview::lock;
use crate::state::{Board, FilesClock, Reason, Seen};

/// How many moments are kept, at 16 bytes each: 4 hours with one for each second.
const MOST_CLOCKS: usize = 4 * 3600;

/// The shortest time between two moments, in nanoseconds. A state comes for each second
/// of audio, and also for each gap. A sound card that loses audio all the time would
/// otherwise push the hours out within minutes.
const APART: u64 = 500_000_000;

/// How long to wait for the next state at a time.
const WAIT: Duration = Duration::from_secs(60);

/// The nanoseconds of `CLOCK_MONOTONIC`, and the first frame after them.
type Moment = (u64, u64);

#[derive(Clone, Default)]
pub struct Clocks(Arc<Mutex<VecDeque<Moment>>>);

impl Clocks {
    /// Keeps the clocks of a session until its recorder stops.
    pub fn follow(&self, board: &Board) {
        let mut seen = Seen::default();
        loop {
            let Some((number, state)) = board.next(seen, WAIT) else {
                continue;
            };
            seen = number;
            if let Some(clock) = state.clock {
                self.hear(clock);
            }
            if state.reason == Some(Reason::Stopped) {
                return;
            }
        }
    }

    fn hear(&self, clock: FilesClock) {
        let mut clocks = lock(&self.0);
        if clocks
            .back()
            .is_some_and(|(at, _)| clock.nanoseconds < at.saturating_add(APART))
        {
            return;
        }
        if clocks.len() == MOST_CLOCKS {
            clocks.pop_front();
        }
        clocks.push_back((clock.nanoseconds, clock.frame));
    }

    /// Writes the document. The lock is free again before the client gets anything.
    pub fn write(&self, out: &mut impl Write) -> io::Result<()> {
        #[derive(Serialize)]
        struct Document {
            clocks: Vec<Moment>,
        }
        let clocks = lock(&self.0).iter().copied().collect();
        serde_json::to_writer(&mut *out, &Document { clocks })?;
        out.write_all(b"\n")
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::state::State;
    use std::sync::mpsc;
    use std::thread;

    const SECOND: u64 = 1_000_000_000;

    fn at(nanoseconds: u64, frame: u64) -> FilesClock {
        FilesClock {
            id: 52,
            cookie: 7,
            position: 9,
            nanoseconds,
            frame,
        }
    }

    fn document(clocks: &Clocks) -> String {
        let mut out = Vec::new();
        clocks.write(&mut out).unwrap();
        String::from_utf8(out).unwrap()
    }

    #[test]
    fn the_example_is_what_the_recorder_writes() {
        let clocks = Clocks::default();
        assert_eq!(document(&clocks), "{\"clocks\":[]}\n");
        // The files miss 20 ms of the third second.
        for (nanoseconds, frame) in [
            (1_285_122_666_667, 48_128),
            (1_286_125_333_334, 96_256),
            (1_287_148_000_001, 144_384),
        ] {
            clocks.hear(at(nanoseconds, frame));
        }
        assert_eq!(
            document(&clocks),
            include_str!("../testdata/clocks.json"),
            "{}",
            document(&clocks)
        );
    }

    #[test]
    fn many_states_in_a_second_take_no_space_from_the_hours() {
        let clocks = Clocks::default();
        for tenth in 0..30 {
            clocks.hear(at(SECOND + tenth * SECOND / 10, tenth));
        }
        let kept: Vec<u64> = lock(&clocks.0).iter().map(|(_, frame)| *frame).collect();
        assert_eq!(kept, [0, 5, 10, 15, 20, 25]);
    }

    #[test]
    fn the_oldest_moment_leaves_when_there_is_no_space() {
        let clocks = Clocks::default();
        let most = MOST_CLOCKS as u64;
        for second in 0..most + 10 {
            clocks.hear(at(second * SECOND, second));
        }
        let kept = lock(&clocks.0);
        assert_eq!(kept.len(), MOST_CLOCKS);
        assert_eq!(kept.front(), Some(&(10 * SECOND, 10)));
        assert_eq!(kept.back(), Some(&((most + 9) * SECOND, most + 9)));
    }

    #[test]
    fn the_clocks_come_from_the_states_until_the_recorder_stops() {
        let state = |reason, clock| State {
            clock,
            ..State::not_capturing(reason, "Waiting")
        };
        let board = Board::new(state(Reason::Connecting, None));
        let clocks = Clocks::default();
        let follower = thread::spawn({
            let (clocks, board) = (clocks.clone(), board.clone());
            move || clocks.follow(&board)
        });
        board.publish(state(Reason::Stopped, Some(at(SECOND, 48_000))));
        follower.join().unwrap();
        assert_eq!(document(&clocks), "{\"clocks\":[[1000000000,48000]]}\n");
    }

    #[test]
    fn the_writer_goes_on_while_somebody_has_the_clocks() {
        let state = |second| State {
            clock: Some(at(second * SECOND, second)),
            ..State::not_capturing(Reason::Connecting, "Waiting")
        };
        let board = Board::new(state(0));
        let clocks = Clocks::default();
        let follower = thread::spawn({
            let (clocks, board) = (clocks.clone(), board.clone());
            move || clocks.follow(&board)
        });
        let (done, is_done) = mpsc::channel();
        let held = lock(&clocks.0);
        thread::spawn(move || {
            for second in 1..2000 {
                board.begin_step();
                board.publish(state(second));
                board.end_step();
            }
            board.publish(State {
                reason: Some(Reason::Stopped),
                ..state(3000)
            });
            done.send(()).unwrap();
        });
        assert_eq!(is_done.recv_timeout(Duration::from_secs(10)), Ok(()));
        drop(held);
        follower.join().unwrap();
        assert!(document(&clocks).contains("[3000000000000,3000]"));
    }

    #[test]
    fn a_thread_that_panicked_with_the_lock_takes_no_clocks_away() {
        let clocks = Clocks::default();
        let panicked = thread::spawn({
            let clocks = clocks.clone();
            move || {
                let _held = lock(&clocks.0);
                panic!("on purpose");
            }
        });
        assert!(panicked.join().is_err());
        clocks.hear(at(SECOND, 9));
        assert_eq!(document(&clocks), "{\"clocks\":[[1000000000,9]]}\n");
    }
}
