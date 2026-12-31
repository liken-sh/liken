//! What the operator can see while a session runs: one line of JSON for
//! each state, streamed over HTTP.

use std::collections::BTreeMap;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::capture::Wait;

/// Why no audio is being written.
#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
pub enum Reason {
    /// The recorder isn't connected to PipeWire, or its stream isn't
    /// linked to the source yet.
    Connecting,
    /// Another process has the session's directory.
    OutboxLocked,
    /// The outbox has no space left.
    OutboxFull,
    /// The recorder leaves the space that is left to another session.
    OutboxReserved,
    /// The outbox failed for another reason.
    OutboxFailed,
    /// The outbox doesn't finish a write, or is so slow that audio is being
    /// lost.
    OutboxStalled,
    /// The source has fewer channels than the session needs.
    ChannelMissing,
    /// The source delivers no audio.
    SignalLost,
    /// The recorder is ending, and its files are finished.
    Stopped,
}

impl From<Wait> for Reason {
    fn from(wait: Wait) -> Self {
        match wait {
            Wait::Connecting => Self::Connecting,
            Wait::SignalLost => Self::SignalLost,
            Wait::ChannelMissing { .. } => Self::ChannelMissing,
        }
    }
}

/// Why the notes of an instrument aren't all being saved.
#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
pub enum NotesReason {
    /// The recorder hasn't opened the ports yet.
    Starting,
    /// A port has no device, or its device left.
    PortMissing,
    /// A port's device refused to open, or failed a read.
    PortFailed,
    /// The outbox has no space left.
    OutboxFull,
    /// The outbox failed for another reason.
    OutboxFailed,
    /// The recorder can't save notes any more, because of a fault of its own.
    Failed,
    /// The recorder is ending.
    Stopped,
}

/// How the notes of one instrument are doing. Nothing here says anything
/// about the audio.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct InstrumentState {
    /// Whether the notes of every port of the instrument are being saved.
    pub capturing: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reason: Option<NotesReason>,
    /// Why not. While `capturing` is true, a warning.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    /// The notes that were struck since the session began.
    pub count: u64,
    /// How many times something was lost, and maybe a note with it.
    pub lost: u64,
}

impl InstrumentState {
    pub fn not_capturing(reason: NotesReason, message: impl Into<String>) -> Self {
        Self {
            capturing: false,
            reason: Some(reason),
            message: Some(message.into()),
            count: 0,
            lost: 0,
        }
    }
}

/// The instruments of a session, by name.
pub type Notes = BTreeMap<String, InstrumentState>;

/// A moment on the clock of PipeWire's graph, and the frame of the files that
/// belongs to it. Both are the end of the last block that was saved.
///
/// `frame` minus `position` stays the same for as long as the files and the
/// clock run together, so one line is enough to place any frame. The difference
/// changes with a gap whose length is an estimate, and with a new clock.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct FilesClock {
    /// The clock of the graph's driver, as in [`crate::gaps::Clock`].
    pub id: u32,
    pub cookie: u32,
    /// In frames at the sample rate of the session.
    pub position: u64,
    /// The same moment on `CLOCK_MONOTONIC`.
    pub nanoseconds: u64,
    /// The first frame of the files after that moment.
    pub frame: u64,
}

impl FilesClock {
    /// The clock without its progress. Two moments of one run are the same
    /// here.
    fn run(self) -> (u32, u32, i128) {
        let offset = i128::from(self.frame) - i128::from(self.position);
        (self.id, self.cookie, offset)
    }
}

/// One line of `GET /state`.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct State {
    /// Whether audio is being written now.
    pub capturing: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reason: Option<Reason>,
    /// Why no audio is being written. While it is, a warning that this may
    /// end soon.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub started_at: Option<Timestamp>,
    /// The length of every track, including the silence of the gaps.
    pub frames: u64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sample_rate: Option<u32>,
    pub gaps: u64,
    pub gap_frames: u64,
    /// Absent when the outbox can't be read.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub outbox_free_bytes: Option<u64>,
    /// Absent until this recorder has saved a block.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub clock: Option<FilesClock>,
    /// Absent when the session has no instruments. The [`Board`] adds this,
    /// because another thread than the audio's knows it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub notes: Option<Notes>,
}

impl State {
    /// The state before any audio.
    pub fn not_capturing(reason: Reason, message: impl Into<String>) -> Self {
        Self {
            capturing: false,
            reason: Some(reason),
            message: Some(message.into()),
            started_at: None,
            frames: 0,
            sample_rate: None,
            gaps: 0,
            gap_frames: 0,
            outbox_free_bytes: None,
            clock: None,
            notes: None,
        }
    }

    /// Whether a reader learns something from this state besides the
    /// progress of the audio and of the free space.
    pub fn differs_from(&self, other: &Self) -> bool {
        let without_progress = |state: &Self| Self {
            frames: 0,
            outbox_free_bytes: None,
            clock: None,
            ..state.clone()
        };
        let run = |state: &Self| state.clock.map(FilesClock::run);
        run(self) != run(other) || without_progress(self) != without_progress(other)
    }
}

/// How long the outbox may take for one step before the state says so.
/// The ring keeps the audio for longer than this, so nothing is lost yet.
const STALL_LIMIT: Duration = Duration::from_secs(3);

struct Current {
    number: u64,
    state: State,
    notes: Option<Notes>,
    /// When the writer's thread began the step that it's in. `None` while
    /// it waits for something to do.
    step_began: Option<Instant>,
}

impl Current {
    fn stalled(&self, limit: Duration) -> bool {
        self.step_began
            .is_some_and(|began| began.elapsed() >= limit)
    }

    /// The state with the notes. After the last state, nothing saves notes
    /// either.
    fn whole(&self) -> State {
        let mut notes = self.notes.clone();
        if self.state.reason == Some(Reason::Stopped) {
            let capturing = notes.iter_mut().flatten().filter(|(_, i)| i.capturing);
            for (_, instrument) in capturing {
                instrument.capturing = false;
                instrument.reason = Some(NotesReason::Stopped);
                instrument.message.clone_from(&self.state.message);
            }
        }
        State {
            notes,
            ..self.state.clone()
        }
    }
}

/// What a reader has seen: the number of a state, and whether it was shown
/// as stalled.
pub type Seen = (u64, bool);

/// The current state, and a way to wait for the next one.
///
/// The writer's thread can't report that it's stuck in a write. So it
/// notes when each step begins, and a reader finds out from that.
#[derive(Clone)]
pub struct Board {
    shared: Arc<(Mutex<Current>, Condvar)>,
    stall_limit: Duration,
}

impl Board {
    pub fn new(state: State) -> Self {
        Self {
            shared: Arc::new((
                Mutex::new(Current {
                    number: 1,
                    state,
                    notes: None,
                    step_began: None,
                }),
                Condvar::new(),
            )),
            stall_limit: STALL_LIMIT,
        }
    }

    fn lock(&self) -> MutexGuard<'_, Current> {
        self.shared.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn publish(&self, state: State) {
        let mut current = self.lock();
        current.number += 1;
        current.state = state;
        self.shared.1.notify_all();
    }

    /// Replaces what the state says about the notes. More notes alone are no
    /// news, and the next line has their number.
    pub fn publish_notes(&self, notes: Notes) {
        let mut current = self.lock();
        let without_count = |notes: &Notes| -> Notes {
            let instruments = notes.iter().map(|(name, instrument)| {
                let instrument = InstrumentState {
                    count: 0,
                    ..instrument.clone()
                };
                (name.clone(), instrument)
            });
            instruments.collect()
        };
        let is_news = current.notes.as_ref().map(without_count) != Some(without_count(&notes));
        current.notes = Some(notes);
        if is_news {
            current.number += 1;
            self.shared.1.notify_all();
        }
    }

    /// Notes that the writer's thread begins a step that can block.
    pub fn begin_step(&self) {
        self.set_step(Some(Instant::now()));
    }

    /// Notes that the writer's thread has nothing to do.
    pub fn end_step(&self) {
        self.set_step(None);
    }

    fn set_step(&self, began: Option<Instant>) {
        let mut current = self.lock();
        let was_stalled = current.stalled(self.stall_limit);
        current.step_began = began;
        // A reader that waits must learn of the end of a stall. The other steps
        // come with each block of the audio, and are of no interest to it.
        if was_stalled {
            self.shared.1.notify_all();
        }
    }

    /// The last state that was published.
    pub fn current(&self) -> State {
        self.lock().whole()
    }

    /// Returns the newest state, once it isn't the one that was `seen`. A
    /// slow reader skips the states in between. Returns `None` when
    /// nothing changed for `limit`.
    pub fn next(&self, seen: Seen, limit: Duration) -> Option<(Seen, State)> {
        let until = Instant::now() + limit;
        let mut current = self.lock();
        loop {
            let stalled = current.stalled(self.stall_limit);
            if (current.number, stalled) != seen {
                let state = if stalled {
                    self.stalled_state(current.whole())
                } else {
                    current.whole()
                };
                return Some(((current.number, stalled), state));
            }
            let left = until.checked_duration_since(Instant::now())?;
            // A step that doesn't end sends no event, and neither does the
            // beginning of one. One that begins later can't be a stall before
            // the limit is over.
            let stall = match current.step_began {
                _ if stalled => left,
                Some(began) => self.stall_limit.saturating_sub(began.elapsed()),
                None => self.stall_limit,
            };
            current = self
                .shared
                .1
                .wait_timeout(current, left.min(stall))
                .unwrap_or_else(PoisonError::into_inner)
                .0;
        }
    }

    fn stalled_state(&self, last: State) -> State {
        State {
            capturing: false,
            reason: Some(Reason::OutboxStalled),
            message: Some(format!(
                "The outbox hasn't finished a write for {} seconds, and the recorder keeps the audio in memory",
                self.stall_limit.as_secs()
            )),
            ..last
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_example_lines_are_what_the_recorder_writes() {
        let examples = [
            include_str!("../testdata/state.jsonl"),
            include_str!("../testdata/state-notes.jsonl"),
        ];
        for line in examples.iter().flat_map(|example| example.lines()) {
            let state: State = serde_json::from_str(line).unwrap();
            assert_eq!(serde_json::to_string(&state).unwrap(), line);
        }
    }

    #[test]
    fn only_a_change_besides_progress_is_news() {
        let state = State::not_capturing(Reason::Connecting, "Waiting");
        let progress = State {
            frames: 9,
            outbox_free_bytes: Some(4),
            ..state.clone()
        };
        let gap = State {
            gaps: 1,
            ..state.clone()
        };
        assert!(!progress.differs_from(&state));
        assert!(gap.differs_from(&state));
    }

    #[test]
    fn a_clock_that_runs_with_the_files_is_no_news() {
        let first = FilesClock {
            id: 52,
            cookie: 7,
            position: 1000,
            nanoseconds: 5,
            frame: 24,
        };
        let at = |clock| State {
            clock,
            ..State::not_capturing(Reason::Connecting, "Waiting")
        };
        let later = |frame| FilesClock {
            position: 3000,
            nanoseconds: 9,
            frame,
            ..first
        };
        for (clock, news) in [
            (Some(later(2024)), false),
            (Some(later(2025)), true),
            (Some(FilesClock { cookie: 8, ..first }), true),
            (None, true),
        ] {
            assert_eq!(at(clock).differs_from(&at(Some(first))), news, "{clock:?}");
        }
    }

    #[test]
    fn a_reader_gets_the_newest_state_once() {
        let board = Board::new(State::not_capturing(Reason::Connecting, "one"));
        let (first, _) = board.next((0, false), Duration::ZERO).unwrap();
        assert_eq!(board.next(first, Duration::ZERO), None);
        board.publish(State::not_capturing(Reason::Connecting, "two"));
        board.publish(State::not_capturing(Reason::Connecting, "three"));
        let (second, state) = board.next(first, Duration::ZERO).unwrap();
        assert_eq!(state, board.current());
        assert_eq!(state.message.as_deref(), Some("three"));
        assert_eq!(board.next(second, Duration::ZERO), None);
    }

    #[test]
    fn the_notes_are_a_part_of_each_state_and_only_a_change_of_them_is_news() {
        let board = Board::new(State::not_capturing(Reason::Connecting, "Waiting"));
        let notes = |count, lost| {
            let state = InstrumentState {
                capturing: true,
                reason: None,
                message: None,
                count,
                lost,
            };
            Notes::from([("synth".to_owned(), state)])
        };
        let next = |seen| board.next(seen, Duration::ZERO);
        let (seen, state) = next((0, false)).unwrap();
        assert_eq!(state.notes, None);
        board.publish_notes(notes(0, 0));
        let (seen, state) = next(seen).unwrap();
        assert_eq!(state.notes, Some(notes(0, 0)));
        board.publish_notes(notes(9, 0));
        assert_eq!(next(seen), None);
        board.publish_notes(notes(9, 1));
        let (_, state) = next(seen).unwrap();
        assert_eq!(state.notes, Some(notes(9, 1)));

        board.publish(State::not_capturing(Reason::Stopped, "Done"));
        let synth = board.current().notes.unwrap()["synth"].clone();
        assert_eq!(
            (synth.capturing, synth.reason, synth.count),
            (false, Some(NotesReason::Stopped), 9)
        );
    }

    #[test]
    fn a_reader_sleeps_while_the_steps_go_on() {
        let board = Board::new(State::not_capturing(Reason::Connecting, "one"));
        let (seen, _) = board.next((0, false), Duration::ZERO).unwrap();
        let sleeps = || {
            // SAFETY: zeros are a valid rusage, and the pointer is valid for
            // the call.
            unsafe {
                let mut usage: libc::rusage = std::mem::zeroed();
                libc::getrusage(libc::RUSAGE_THREAD, &mut usage);
                usage.ru_nvcsw
            }
        };
        let reader = std::thread::spawn({
            let board = board.clone();
            move || {
                let before = sleeps();
                board.next(seen, Duration::from_secs(60)).unwrap();
                sleeps() - before
            }
        });
        for _ in 0..20_000 {
            board.begin_step();
            board.end_step();
        }
        board.publish(State::not_capturing(Reason::Connecting, "two"));
        let slept = reader.join().unwrap();
        assert!(slept < 10, "the reader woke up {slept} times");
    }

    #[test]
    fn a_step_that_does_not_end_shows_as_a_stall_until_the_next_step() {
        let board = Board {
            stall_limit: Duration::from_millis(1),
            ..Board::new(State {
                capturing: true,
                reason: None,
                message: None,
                ..State::not_capturing(Reason::Connecting, "")
            })
        };
        let limit = Duration::from_secs(60);
        let (seen, state) = board.next((0, false), limit).unwrap();
        assert!(state.capturing);

        board.begin_step();
        let (seen, state) = board.next(seen, limit).unwrap();
        assert_eq!(
            (state.capturing, state.reason),
            (false, Some(Reason::OutboxStalled))
        );
        assert_eq!(board.next(seen, Duration::ZERO), None);

        board.end_step();
        let (_, state) = board.next(seen, limit).unwrap();
        assert!(state.capturing);
    }
}
