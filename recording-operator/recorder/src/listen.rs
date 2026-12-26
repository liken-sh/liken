//! `recorder listen`: serves what somebody plays, and saves nothing.
//!
//! One thread reads the ports into a [`Picture`](picture::Picture) of what
//! sounds now. Each reader of `GET /notes` gets the whole picture in every
//! line, and the notes that ended since its line before. So a line that a
//! reader skips loses no note off.

mod picture;

use std::collections::BTreeMap;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

use crate::midi::device::Stamp;
use crate::midi::parser::Heard;
use crate::midi::ports::{Devices, Ports, Source, Status, Wake};
use crate::time::{milliseconds, monotonic};
use picture::Picture;

/// The shortest time between two lines, so at most 50 come in a second.
const SHORTEST: Duration = Duration::from_millis(20);

/// The longest time between two lines. A reader can tell a room where nobody
/// plays from a listener that died.
const LONGEST: Duration = Duration::from_secs(1);

/// A note, its velocity, and when it began and ended.
pub type Sounded = (u8, u8, u64, Option<u64>);

/// One line of `GET /notes`. Every time is `CLOCK_MONOTONIC` in
/// milliseconds.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Line {
    pub now: u64,
    pub ports: Vec<Port>,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Port {
    pub name: String,
    /// Whether the device is open. A virtual cable stays open when the
    /// keyboard at its other end leaves.
    pub connected: bool,
    /// The channels that had a message.
    pub channels: Vec<Channel>,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Channel {
    /// From 1.
    pub channel: u8,
    /// Every note that sounded at any moment since the line before.
    pub notes: Vec<Sounded>,
    /// The last value of each controller that was heard.
    pub controllers: BTreeMap<u8, u8>,
    /// From -1 to 1.
    pub bend: f64,
    pub program: Option<u8>,
}

/// Reads the value of `LISTEN_PORTS`, such as
/// `keys=MIDI_DEVICE_KEYS,pads=MIDI_DEVICE_PADS`.
pub fn parse_ports(text: &str, devices: Devices) -> Result<Vec<Source>, String> {
    let mut sources: Vec<Source> = Vec::new();
    for part in text.split(',') {
        let (name, variable) = part.trim().split_once('=').unwrap_or_default();
        if name.is_empty() || variable.is_empty() || sources.iter().any(|s| s.name == name) {
            return Err(format!(
                "LISTEN_PORTS: got {text:?}, want name=VARIABLE for each port, with commas between them and no name twice"
            ));
        }
        let source = devices.source(name, variable);
        if let Err(message) = &source.path {
            return Err(format!("LISTEN_PORTS: the port {name}: {message}"));
        }
        sources.push(source);
    }
    Ok(sources)
}

#[derive(Clone)]
pub struct Listener(Arc<Shared>);

struct Shared {
    state: Mutex<State>,
    changed: Condvar,
    wake: Wake,
}

struct State {
    picture: Picture,
    closed: bool,
}

impl Listener {
    pub fn new(names: Vec<String>, wake: Wake) -> Self {
        Self(Arc::new(Shared {
            state: Mutex::new(State {
                picture: Picture::new(names),
                closed: false,
            }),
            changed: Condvar::new(),
            wake,
        }))
    }

    fn state(&self) -> MutexGuard<'_, State> {
        self.0.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Reads the ports until the listener is closed.
    pub fn run(&self, mut ports: Ports) {
        let mut known: Vec<Status> = Vec::new();
        loop {
            let mut state = self.state();
            if state.closed {
                return;
            }
            // Nothing in here waits, so the readers don't either.
            let picture = &mut state.picture;
            ports.read(|port, at, heard| match heard {
                Heard::Message(message) => picture.hear(port, milliseconds(at), message),
                Heard::Lost => picture.lose(port, milliseconds(at)),
            });
            let statuses: Vec<Status> = ports.statuses().cloned().collect();
            if statuses != known {
                for (port, status) in statuses.iter().enumerate() {
                    picture.connect(port, matches!(status, Status::Open(_)));
                    if known.get(port) != Some(status) {
                        eprintln!("recorder: {}: {}", picture.name(port), describe(status));
                    }
                }
                known = statuses;
            }
            drop(state);
            self.0.changed.notify_all();
            ports.wait(&self.0.wake, None);
        }
    }

    /// Ends the readers and [`run`](Self::run).
    pub fn close(&self) {
        self.state().closed = true;
        self.0.changed.notify_all();
        self.0.wake.wake();
    }

    pub fn join(&self) -> Reader {
        Reader {
            number: self.state().picture.join(),
            listener: self.clone(),
            last: None,
        }
    }
}

fn describe(status: &Status) -> String {
    match status {
        Status::Open(Stamp::Kernel) => "listening, with the kernel's times".into(),
        Status::Open(Stamp::Reader) => {
            "listening, with the time of each read, because the kernel gives no times".into()
        }
        Status::Missing(message) | Status::Failed(message) => message.clone(),
    }
}

/// One reader of the notes.
pub struct Reader {
    listener: Listener,
    number: u64,
    /// When the last line was made, and the version of the picture then.
    last: Option<(Instant, u64)>,
}

impl Iterator for Reader {
    type Item = Line;

    /// Waits for the next line. Returns `None` when there are no more.
    fn next(&mut self) -> Option<Line> {
        let mut state = self.listener.state();
        loop {
            if state.closed {
                return None;
            }
            let version = state.picture.version();
            let left = self.last.map_or(Duration::ZERO, |(at, seen)| {
                let wait = if version == seen { LONGEST } else { SHORTEST };
                wait.saturating_sub(at.elapsed())
            });
            if left.is_zero() {
                self.last = Some((Instant::now(), version));
                let ports = state.picture.take(self.number);
                return Some(Line {
                    now: milliseconds(monotonic()),
                    ports,
                });
            }
            state = self
                .listener
                .0
                .changed
                .wait_timeout(state, left)
                .unwrap_or_else(PoisonError::into_inner)
                .0;
        }
    }
}

impl Drop for Reader {
    fn drop(&mut self) {
        self.listener.state().picture.leave(self.number);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::midi::device::tests::Cable;
    use crate::midi::ports::tests::FRAMED;
    use std::thread;

    #[test]
    fn the_example_has_the_lines_that_the_listener_writes() {
        for text in include_str!("../testdata/listen.jsonl").lines() {
            let line: Line = serde_json::from_str(text).unwrap();
            assert_eq!(serde_json::to_string(&line).unwrap(), text);
        }
    }

    #[test]
    fn the_ports_come_from_one_variable() {
        let sources = parse_ports("keys=/dev/a, pads=/dev/b", FRAMED).unwrap();
        let sources: Vec<_> = sources
            .into_iter()
            .map(|source| (source.name, source.path.unwrap()))
            .collect();
        assert_eq!(
            sources,
            [
                ("keys".to_owned(), "/dev/a".into()),
                ("pads".to_owned(), "/dev/b".into())
            ]
        );
        for text in ["", "keys", "=A", "keys=", "keys=A,keys=B", "keys=A,"] {
            let error = parse_ports(text, FRAMED).unwrap_err();
            assert!(error.contains(&format!("got {text:?}")), "got {error}");
        }
        let error = parse_ports("keys=NO_CLAIM_SETS_THIS", Devices::CLAIMED).unwrap_err();
        assert!(
            error.contains("NO_CLAIM_SETS_THIS is not set"),
            "got {error}"
        );
    }

    /// The notes of the first channel of the first port.
    fn notes(line: &Line) -> Vec<Sounded> {
        let channels = line.ports.iter().flat_map(|port| &port.channels);
        channels.flat_map(|channel| channel.notes.clone()).collect()
    }

    #[test]
    fn a_reader_hears_the_cable_until_the_listener_ends() {
        let directory = tempfile::tempdir().unwrap();
        let mut cable = Cable::new(directory.path(), "keys");
        let wake = Wake::new().unwrap();
        let sources = vec![FRAMED.source("keys", cable.path.to_str().unwrap())];
        let listener = Listener::new(vec!["keys".into()], wake);
        let running = thread::spawn({
            let listener = listener.clone();
            let ports = Ports::new(sources, FRAMED);
            move || listener.run(ports)
        });
        let mut reader = listener.join();
        assert_eq!(notes(&reader.next().unwrap()), []);
        cable.play(5_000_000, &[0x90, 60, 100]);
        // The port can become connected in a line of its own.
        let line = reader.find(|line| !notes(line).is_empty()).unwrap();
        assert!(line.ports[0].connected);
        assert_eq!(notes(&line), [(60, 100, 5, None)]);
        listener.close();
        assert_eq!(reader.next(), None);
        running.join().unwrap();
    }

    #[test]
    fn lines_come_at_least_once_and_at_most_fifty_times_a_second() {
        let listener = Listener::new(vec!["keys".into()], Wake::new().unwrap());
        let mut reader = listener.join();
        reader.next().unwrap();
        let start = Instant::now();
        listener.state().picture.hear(0, 1, &[0x90, 60, 100]);
        assert_eq!(notes(&reader.next().unwrap()), [(60, 100, 1, None)]);
        assert!(start.elapsed() < LONGEST);
        let changed = Instant::now();
        listener.state().picture.hear(0, 2, &[0x90, 60, 0]);
        assert_eq!(notes(&reader.next().unwrap()), [(60, 100, 1, Some(2))]);
        assert!(changed.elapsed() >= SHORTEST / 2);
        // A reader that has seen everything a second ago gets a line anyway.
        reader.last = reader.last.map(|(at, seen)| (at - LONGEST, seen));
        assert_eq!(notes(&reader.next().unwrap()), []);
    }
}
