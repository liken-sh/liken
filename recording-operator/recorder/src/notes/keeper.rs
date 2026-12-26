//! The thread that keeps what belongs beside the audio: the log of the
//! notes, and the overview.
//!
//! It shares no lock with the audio's threads that anyone holds during a
//! read, a write, or a sync. A port that hangs, a disk that stalls, or a
//! fault in here leaves the audio as it is.

use std::io;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::path::Path;
use std::sync::mpsc::{Receiver, channel};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::Duration;

use crate::beside::{Anchor, Beside};
use crate::journal::{self, Journal};
use crate::midi::device::Stamp;
use crate::midi::parser::Heard;
use crate::midi::ports::{Devices, Ports, Status, Wake};
use crate::midi::{Action, action};
use crate::notes::{self, Line, to_hex};
use crate::overview::{self, lock};
use crate::session::{Instrument, Session};
use crate::state::{Board, InstrumentState, NotesReason};

/// How long to wait before writing to a failed outbox again. A filesystem
/// sends no event when space returns.
const RETRY: Duration = Duration::from_secs(1);

/// The most changes of notes that wait for the first audio.
const MOST_EARLY: usize = 10_000;

const STARTING: &str = "The recorder is starting";

/// The notes of the overview, which the HTTP server reads.
pub type Overview = Arc<Mutex<overview::Notes>>;

/// Puts every instrument into the state, before anything else is known.
pub fn announce(board: &Board, instruments: &[Instrument]) {
    if !instruments.is_empty() {
        board.publish_notes(everywhere(instruments, NotesReason::Starting, STARTING));
    }
}

fn everywhere(
    instruments: &[Instrument],
    reason: NotesReason,
    message: &str,
) -> crate::state::Notes {
    let state = InstrumentState::not_capturing(reason, message);
    let names = instruments.iter().map(|i| i.name.clone());
    names.map(|name| (name, state.clone())).collect()
}

/// The running thread.
pub struct Handle {
    beside: Beside,
    ended: Receiver<()>,
}

impl Handle {
    /// Starts the thread. `beside` must know the length of the files, so
    /// this comes after the files are open.
    pub fn start(
        directory: &Path,
        session: &Session,
        overview: Overview,
        beside: Beside,
        wake: Wake,
        board: Board,
        devices: Devices,
    ) -> Self {
        let (ending, ended) = channel();
        let handle = Self {
            beside: beside.clone(),
            ended,
        };
        let directory = directory.to_owned();
        let instruments = session.instruments.clone();
        let run = move || {
            let result = catch_unwind(AssertUnwindSafe(|| {
                let board = board.clone();
                Keeper::new(&directory, &instruments, overview, beside, board, devices).run(&wake);
            }));
            if result.is_err() && !instruments.is_empty() {
                let message = "The part of the recorder that saves the notes failed";
                board.publish_notes(everywhere(&instruments, NotesReason::Failed, message));
            }
            let _ = ending.send(());
        };
        // Without a thread there are no notes, and the audio goes on. The
        // state then keeps the reason Starting.
        if let Err(error) = thread::Builder::new().name("keeper".into()).spawn(run) {
            eprintln!("recorder: starting the thread for the notes: {error}");
        }
        handle
    }

    /// Saves what is there, for at most `limit`.
    pub fn finish(self, limit: Duration) {
        self.beside.close();
        let _ = self.ended.recv_timeout(limit);
    }
}

/// One port, as the log knows it.
struct Port {
    instrument: usize,
    name: String,
    id: String,
    /// When something was lost that the log doesn't say yet, because too
    /// much was waiting for the disk.
    owed: Option<u64>,
}

#[derive(Clone, Copy, Default)]
struct Counts {
    notes: u64,
    lost: u64,
}

/// What a message does to the keys, before the first audio gives it a place.
struct Early {
    port: usize,
    at: u64,
    message: Option<(u8, Action)>,
}

struct Keeper {
    names: Vec<String>,
    ports: Vec<Port>,
    midi: Ports,
    counts: Vec<Counts>,
    log: Journal,
    fault: Option<(NotesReason, String)>,
    overview: Overview,
    overview_log: Journal,
    overview_failed: bool,
    beside: Beside,
    anchor: Option<Anchor>,
    early: Vec<Early>,
    board: Board,
    published: crate::state::Notes,
}

impl Keeper {
    fn new(
        directory: &Path,
        instruments: &[Instrument],
        overview: Overview,
        beside: Beside,
        board: Board,
        devices: Devices,
    ) -> Self {
        let mut ports = Vec::new();
        let mut sources = Vec::new();
        for (index, instrument) in instruments.iter().enumerate() {
            for port in &instrument.ports {
                sources.push(devices.source(&port.name, &port.device));
                ports.push(Port {
                    instrument: index,
                    name: port.name.clone(),
                    id: instrument.port_id(port),
                    owed: None,
                });
            }
        }
        let mut keeper = Self {
            names: instruments.iter().map(|i| i.name.clone()).collect(),
            ports,
            // The ports come before everything that can take long, because a
            // virtual cable delivers only what comes after the first read.
            midi: Ports::new(sources, devices),
            counts: vec![Counts::default(); instruments.len()],
            log: Journal::new(directory.join(notes::FILE_NAME)),
            fault: None,
            overview,
            overview_log: Journal::new(directory.join(overview::FILE_NAME)),
            overview_failed: false,
            beside,
            anchor: None,
            early: Vec::new(),
            board,
            published: crate::state::Notes::new(),
        };
        // A pod that has none of the ports ends the run of the one before it
        // too, so that a note that was held doesn't go on.
        if !keeper.names.is_empty() || directory.join(notes::FILE_NAME).exists() {
            keeper.log.push(&Line::Run {
                frame: keeper.beside.begun_at(),
            });
        }
        // The state says what the ports are before it can have counts.
        keeper.publish();
        keeper.read_ports();
        keeper.restore(directory);
        keeper
    }

    /// Goes on where an earlier recorder of the session ended.
    fn restore(&mut self, directory: &Path) {
        let restored = journal::read(&directory.join(overview::FILE_NAME), |line| {
            lock(self.beside.tracks()).restore(&line);
            lock(&self.overview).restore(&line);
        });
        if let Err(error) = restored {
            eprintln!("recorder: reading the overview of the session so far: {error}");
        }
        if self.names.is_empty() {
            return;
        }
        let (ports, counts) = (&self.ports, &mut self.counts);
        let instrument = |id: &str| ports.iter().find(|p| p.id == id).map(|p| p.instrument);
        let counted = journal::read(&directory.join(notes::FILE_NAME), |line| match line {
            Line::Message { port, bytes, .. } => {
                let message = notes::from_hex(&bytes);
                let is_note = message.is_some_and(|message| is_note_on(&message));
                if let (true, Some(index)) = (is_note, instrument(&port)) {
                    counts[index].notes += 1;
                }
            }
            Line::Lost { port, .. } => {
                if let Some(index) = instrument(&port) {
                    counts[index].lost += 1;
                }
            }
            Line::Run { .. } | Line::Anchor { .. } => {}
        });
        if let Err(error) = counted {
            eprintln!("recorder: counting the notes of the session so far: {error}");
        }
    }

    fn run(mut self, wake: &Wake) {
        while self.turn() {
            let retry = self.fault.is_some().then_some(RETRY);
            self.midi.wait(wake, retry);
        }
    }

    /// Saves what has arrived. Returns false after the last time.
    fn turn(&mut self) -> bool {
        // This comes before the ports, so the last turn has every note that
        // came before the end.
        let due = self.beside.due();
        self.anchor = due.newest.or(self.anchor);
        self.read_ports();
        self.place_early();
        if due.anchor {
            if let (Some(anchor), false) = (self.anchor, self.names.is_empty()) {
                self.log.push(&Line::Anchor {
                    at: anchor.at,
                    frame: anchor.frame,
                });
            }
            self.save_overview();
        }
        let saved = if due.anchor || self.fault.is_some() || self.log.is_failing() {
            self.log.sync()
        } else {
            self.log.write()
        };
        self.fault = saved.err().map(|error| {
            let reason = match error.kind() {
                io::ErrorKind::StorageFull | io::ErrorKind::QuotaExceeded => {
                    NotesReason::OutboxFull
                }
                _ => NotesReason::OutboxFailed,
            };
            (
                reason,
                format!("Writing {} failed: {error}", notes::FILE_NAME),
            )
        });
        self.publish();
        !due.closing
    }

    fn read_ports(&mut self) {
        let (ports, log) = (&mut self.ports, &mut self.log);
        // A loss that found no space comes before the messages after it.
        for port in ports.iter_mut() {
            port.owed = port.owed.filter(|at| {
                !log.push(&Line::Lost {
                    at: *at,
                    port: port.id.clone(),
                })
            });
        }
        let (counts, early) = (&mut self.counts, &mut self.early);
        self.midi.read(|index, at, heard| {
            let port = &mut ports[index];
            let counts = &mut counts[port.instrument];
            let id = &port.id;
            let (line, message) = match heard {
                Heard::Message(bytes) => {
                    counts.notes += u64::from(is_note_on(bytes));
                    let line = Line::Message {
                        at,
                        port: id.clone(),
                        bytes: to_hex(bytes),
                    };
                    (line, action(bytes))
                }
                Heard::Lost => {
                    counts.lost += 1;
                    let line = Line::Lost {
                        at,
                        port: id.clone(),
                    };
                    (line, None)
                }
            };
            let is_loss = heard == Heard::Lost;
            if port.owed.is_some() || !log.push(&line) {
                counts.lost += u64::from(port.owed.is_none() && !is_loss);
                port.owed.get_or_insert(at);
            }
            if is_loss || message.is_some() {
                early.push(Early {
                    port: index,
                    at,
                    message,
                });
            }
        });
    }

    /// Gives the changes of the keys their place in the overview, once there
    /// is audio.
    fn place_early(&mut self) {
        let Some(anchor) = self.anchor else {
            // The log has all of them. A note from before the first audio
            // has no place in the overview.
            let extra = self.early.len().saturating_sub(MOST_EARLY);
            self.early.drain(..extra);
            return;
        };
        let place = |at: u64| {
            let end = i128::from(anchor.frame) * 1000 / i128::from(anchor.sample_rate.max(1));
            let after = (i128::from(at) - i128::from(anchor.at)) / 1_000_000;
            u64::try_from(end + after).unwrap_or(0)
        };
        let mut overview = lock(&self.overview);
        for Early { port, at, message } in self.early.drain(..) {
            let (at, instrument) = (place(at), self.ports[port].instrument);
            match message {
                None => overview.release_all(instrument, port, None, at),
                Some((channel, Action::NoteOn { note, .. })) => {
                    overview.press(instrument, port, channel, note, at);
                }
                Some((channel, Action::NoteOff { note })) => {
                    overview.release(instrument, port, channel, note, at);
                }
                Some((channel, action)) if action.ends_notes() => {
                    overview.release_all(instrument, port, Some(channel), at);
                }
                Some(_) => {}
            }
        }
        overview.advance(place(anchor.at));
    }

    fn save_overview(&mut self) {
        let mut lines = lock(self.beside.tracks()).unsaved();
        lines.extend(lock(&self.overview).unsaved());
        let pushed = lines.iter().all(|line| self.overview_log.push(line));
        let saved = self.overview_log.sync();
        let failed = !pushed || saved.is_err();
        if failed && !self.overview_failed {
            let error = saved
                .err()
                .map_or("too much is waiting".into(), |e| e.to_string());
            eprintln!(
                "recorder: writing {}, which a later recorder would show: {error}",
                overview::FILE_NAME
            );
        }
        self.overview_failed = failed;
    }

    fn publish(&mut self) {
        if self.names.is_empty() {
            return;
        }
        let states: crate::state::Notes = self
            .names
            .iter()
            .enumerate()
            .map(|(index, name)| (name.clone(), self.state(index)))
            .collect();
        for (name, state) in &states {
            let before = self.published.get(name).map(|s| (s.reason, &s.message));
            if before != Some((state.reason, &state.message)) {
                let message = state.message.as_deref().unwrap_or("saving the notes");
                eprintln!("recorder: {name}: {message}");
            }
        }
        if states != self.published {
            self.board.publish_notes(states.clone());
            self.published = states;
        }
    }

    fn state(&self, instrument: usize) -> InstrumentState {
        let ports = || {
            let ports = self.ports.iter().zip(self.midi.statuses());
            ports.filter(|(port, _)| port.instrument == instrument)
        };
        let failure = ports().find_map(|(port, status)| {
            let (reason, message) = match status {
                Status::Open(_) => return None,
                Status::Missing(message) => (NotesReason::PortMissing, message),
                Status::Failed(message) => (NotesReason::PortFailed, message),
            };
            Some((reason, format!("The port {}: {message}", port.name)))
        });
        let late = ports()
            .find(|(_, status)| **status == Status::Open(Stamp::Reader))
            .map(|(port, _)| {
                format!(
                    "The kernel gives no times for the port {}, so its notes have the time at which the recorder read them",
                    port.name
                )
            });
        let (reason, message) = self.fault.clone().or(failure).unzip();
        let counts = self.counts[instrument];
        InstrumentState {
            capturing: reason.is_none(),
            reason,
            message: message.or(late),
            count: counts.notes,
            lost: counts.lost,
        }
    }
}

fn is_note_on(message: &[u8]) -> bool {
    matches!(action(message), Some((_, Action::NoteOn { .. })))
}

#[cfg(test)]
mod tests;
