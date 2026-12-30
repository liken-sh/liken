//! The command line of `recorder conduct`, and its threads.

use std::path::PathBuf;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;
use std::{io, thread};

use playback::client::{Client, Line, Program, Trouble};
use playback::graph::Direction;

use crate::conductor::board::Board;
use crate::conductor::cable::{Cable, Device};
use crate::conductor::desk::{Desk, Room};
use crate::conductor::inbox::Inbox;
use crate::conductor::server::{self, Server};
use crate::conductor::sink::silence;
use crate::http::Readers;
use crate::player::tape::Bell;
use crate::time::monotonic;

/// How long the end waits for the readers of the state to get it.
const LAST_STATE_LIMIT: Duration = Duration::from_secs(1);

/// What the claims and the command line say.
#[derive(Debug, PartialEq)]
pub struct Flags {
    /// The PipeWire node of the Sink.
    pub sink: String,
    pub device: PathBuf,
    pub socket: PathBuf,
}

impl Flags {
    /// `find` returns an environment variable.
    pub fn parse(
        arguments: &[String],
        find: impl Fn(&str) -> Option<String>,
    ) -> Result<Self, String> {
        let mut socket = PathBuf::from("/run/conductor/clock.sock");
        let mut arguments = arguments.iter();
        while let Some(argument) = arguments.next() {
            let (name, value) = match argument.split_once('=') {
                Some((name, value)) => (name, Some(value.to_owned())),
                None => (argument.as_str(), None),
            };
            if name != "--socket" {
                return Err(format!("unknown argument {name:?}"));
            }
            socket = value
                .or_else(|| arguments.next().cloned())
                .ok_or_else(|| format!("{name} needs a value"))?
                .into();
        }
        let claimed = |name: &str, what: &str| {
            find(name)
                .filter(|value| !value.is_empty())
                .ok_or_else(|| format!("{name} is not set: the container needs a claim for {what}"))
        };
        Ok(Self {
            sink: claimed("PIPEWIRE_NODE", "a Sink")?,
            device: claimed("MIDI_DEVICE_CLOCK", "the Destination of a MidiClock")?.into(),
            socket,
        })
    }
}

/// Sends the clock until `wait` returns.
pub fn conduct(flags: Flags, wait: impl FnOnce()) -> io::Result<()> {
    let listener = server::listen(&flags.socket)?;
    let bell = Bell::new()?;
    let (tap, readings) = silence(bell.clone());
    let trouble = Trouble::new("conductor", "The conductor is linked to the Sink");
    let sink = flags.sink.clone();
    let client = Arc::new(Client::start(Program {
        name: "conductor",
        lines: vec![Line {
            device: flags.sink,
            direction: Direction::Input,
            used: Vec::new(),
            stream: "conductor",
            group: None,
            tap: Box::new(tap),
        }],
        offer: None,
        clocks: None,
        trouble: trouble.clone(),
    })?);
    let commands = Inbox::new(bell.clone());
    let board = Board::default();
    let opener = Arc::clone(&client);
    let device = flags.device;
    let mut desk = Desk::new(Room {
        commands: commands.clone(),
        readings,
        open: Box::new(move || {
            Device::open(&device).map(|device| Box::new(device) as Box<dyn Cable>)
        }),
        stream: Box::new(move |is_open| match is_open {
            true => opener.open(None),
            false => opener.close(),
        }),
        trouble,
        board: board.clone(),
        sink,
    });
    let server = Server {
        board: board.clone(),
        commands,
        readers: Readers::default(),
    };
    let readers = server.readers.clone();
    thread::spawn(move || server.serve(&listener));
    let is_over = Arc::new(AtomicBool::new(false));
    let turning = thread::spawn({
        let (is_over, bell) = (Arc::clone(&is_over), bell.clone());
        move || {
            let priority = if go_first() { "realtime" } else { "ordinary" };
            eprintln!("conductor: the ticks go out with {priority} priority");
            while !is_over.load(Ordering::Relaxed) {
                let rest = desk.turn(monotonic());
                bell.wait(rest);
            }
            desk.close(monotonic());
        }
    });
    wait();
    is_over.store(true, Ordering::Relaxed);
    bell.ring();
    let _ = turning.join();
    board.close();
    readers.wait(LAST_STATE_LIMIT);
    Ok(())
}

/// Lets the calling thread run as soon as it wakes up, also while other programs
/// keep every processor busy. It works only when the claim for the Sink is through
/// a DeviceClass that allows realtime priority. Without that, this returns false,
/// and the thread keeps its ordinary priority.
fn go_first() -> bool {
    /// PipeWire's threads have 83 and more, so a tick never holds up any sound.
    const PRIORITY: libc::c_int = 10;
    let wanted = libc::sched_param {
        sched_priority: PRIORITY,
    };
    // A thread that this one starts has an ordinary priority.
    let policy = libc::SCHED_FIFO | libc::SCHED_RESET_ON_FORK;
    // SAFETY: the call reads a `sched_param` from the pointer, which is valid for
    // it. The process 0 is the calling thread.
    unsafe { libc::sched_setscheduler(0, policy, &raw const wanted) == 0 }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_thread_that_asks_goes_first_and_it_knows_whether_it_may() {
        // SAFETY: the call takes no pointer.
        let policy = || unsafe { libc::sched_getscheduler(0) };
        let before = policy();
        let asked = thread::spawn(move || (go_first(), policy()));
        let (may, first) = asked.join().unwrap();
        // A machine that tests can refuse it, and then nothing changes.
        assert_eq!(may, first == libc::SCHED_FIFO | libc::SCHED_RESET_ON_FORK);
        assert!(may || first == before);
        assert_eq!(policy(), before);
    }

    fn parse(line: &str, claims: &[(&str, &str)]) -> Result<Flags, String> {
        let words: Vec<String> = line.split_whitespace().map(str::to_owned).collect();
        Flags::parse(&words, |name| {
            let claim = claims.iter().find(|(claim, _)| *claim == name);
            claim.map(|(_, value)| (*value).to_owned())
        })
    }

    const CLAIMS: [(&str, &str); 2] = [
        ("PIPEWIRE_NODE", "mixer"),
        ("MIDI_DEVICE_CLOCK", "/dev/snd/midiC1D3"),
    ];

    #[test]
    fn the_claims_name_the_sink_and_the_device() {
        let flags = parse("--socket /tmp/clock", &CLAIMS).unwrap();
        let want = Flags {
            sink: "mixer".into(),
            device: "/dev/snd/midiC1D3".into(),
            socket: "/tmp/clock".into(),
        };
        assert_eq!(flags, want);
        assert_eq!(parse("--socket=/tmp/clock", &CLAIMS), Ok(want));
    }

    #[test]
    fn a_wrong_command_line_or_a_missing_claim_says_why() {
        for (line, claims, why) in [
            ("--port 80", &CLAIMS[..], "unknown argument \"--port\""),
            ("--socket", &CLAIMS, "--socket needs a value"),
            ("", &CLAIMS[1..], "PIPEWIRE_NODE is not set"),
            ("", &CLAIMS[..1], "MIDI_DEVICE_CLOCK is not set"),
        ] {
            let refused = parse(line, claims).unwrap_err();
            assert!(refused.contains(why), "{refused}");
        }
    }
}
