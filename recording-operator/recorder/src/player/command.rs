//! The command lines of `recorder play` and `recorder measure`, and the
//! threads of `play`.

use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use std::{io, thread};

use playback::client::{Client, Program, Trouble};

use crate::http;
use crate::player::board::Board;
use crate::player::deck::{Deck, Ear};
use crate::player::files::Files;
use crate::player::measure::{Cable, line, listen};
use crate::player::server::Server;
use crate::player::shelf::Shelf;
use crate::player::tape::{Bell, tape};
use crate::time::monotonic;

/// How long the end waits for the readers of the state to get it.
const LAST_STATE_LIMIT: Duration = Duration::from_secs(1);

/// The most channels that a stream can have.
const MOST_CHANNELS: u32 = 64;

/// What the command line of `play` or `measure` says. The channels count from
/// 0.
#[derive(Debug, PartialEq)]
pub struct Flags {
    pub source: String,
    pub returns: Vec<u32>,
    /// Only for `measure`.
    pub input: u32,
    pub outbox: PathBuf,
    pub archive: PathBuf,
    pub port: u16,
    pub report: PathBuf,
}

impl Flags {
    pub fn of_play(arguments: &[String]) -> Result<Self, String> {
        let known = [
            "--source-node",
            "--return",
            "--outbox",
            "--archive",
            "--port",
        ];
        Self::parse(arguments, &known)
    }

    pub fn of_measure(arguments: &[String]) -> Result<Self, String> {
        let known = ["--source-node", "--return", "--in", "--report"];
        let flags = Self::parse(arguments, &known)?;
        if flags.input == u32::MAX {
            return Err("--in is required".into());
        }
        Ok(flags)
    }

    fn parse(arguments: &[String], known: &[&str]) -> Result<Self, String> {
        let mut flags = Self {
            source: String::new(),
            returns: Vec::new(),
            input: u32::MAX,
            outbox: "/outbox".into(),
            archive: "/archive".into(),
            port: 8080,
            report: "/dev/termination-log".into(),
        };
        let mut arguments = arguments.iter();
        while let Some(argument) = arguments.next() {
            let (name, value) = match argument.split_once('=') {
                Some((name, value)) => (name, Some(value.to_owned())),
                None => (argument.as_str(), None),
            };
            if !known.contains(&name) {
                return Err(format!("unknown argument {name:?}"));
            }
            let value = value
                .or_else(|| arguments.next().cloned())
                .ok_or_else(|| format!("{name} needs a value"))?;
            match name {
                "--source-node" => flags.source = value,
                "--return" => flags.returns = channels(name, &value, 2)?,
                "--in" => flags.input = channels(name, &value, 1)?[0],
                "--outbox" => flags.outbox = value.into(),
                "--archive" => flags.archive = value.into(),
                "--report" => flags.report = value.into(),
                _ => {
                    flags.port = value.parse().map_err(|error| {
                        format!("--port: got {value:?}, want 0 to 65535: {error}")
                    })?;
                }
            }
        }
        if flags.source.is_empty() {
            return Err("--source-node is required".into());
        }
        if flags.returns.is_empty() {
            return Err("--return is required".into());
        }
        Ok(flags)
    }

    /// The way from the return to the input.
    pub fn cable(self, sink: String) -> Cable {
        Cable {
            sink,
            returns: self.returns,
            source: self.source,
            input: self.input,
        }
    }
}

/// Parses channels that count from 1.
fn channels(name: &str, value: &str, most: usize) -> Result<Vec<u32>, String> {
    let example = if most == 1 {
        "one channel from 1, such as 3"
    } else {
        "one or two channels from 1, such as 15,16"
    };
    let wrong = || format!("{name}: got {value:?}, want {example}");
    let channels: Vec<u32> = value
        .split(',')
        .map(|channel| channel.parse::<u32>().ok()?.checked_sub(1))
        .collect::<Option<_>>()
        .ok_or_else(wrong)?;
    let is_one_twice = channels.len() == 2 && channels[0] == channels[1];
    let is_known = channels.iter().all(|channel| *channel < MOST_CHANNELS);
    if channels.len() > most || is_one_twice || !is_known {
        return Err(wrong());
    }
    Ok(channels)
}

/// Plays until `wait` returns.
pub fn play(flags: Flags, sink: String, wait: impl FnOnce()) -> io::Result<()> {
    let listener = http::listen(flags.port)?;
    let bell = Bell::new()?;
    let files = Files {
        outbox: flags.outbox,
        archive: flags.archive,
    };
    let shelf = Shelf::new(files, bell.clone());
    let left = flags.returns.first().copied().unwrap_or_default();
    let right = flags.returns.last().copied().unwrap_or_default();
    let (tape, reel) = tape(left, right, bell.clone());
    let ear = Ear::default();
    let trouble = Trouble::new("player", "The player is linked to the Sink");
    let client = Arc::new(Client::start(Program {
        name: "player",
        lines: vec![line(sink, flags.returns, reel)],
        offer: None,
        clocks: Some(listen(flags.source, &ear)),
        trouble: trouble.clone(),
    })?);
    shelf.start();
    let board = Board::default();
    let opener = Arc::clone(&client);
    let deck = Arc::new(Mutex::new(Deck::new(
        tape,
        shelf.clone(),
        board.clone(),
        trouble,
        ear,
        Box::new(move |rate| match rate {
            Some(rate) => opener.open(Some(rate)),
            None => opener.close(),
        }),
    )));
    let server = Server::new(board.clone(), shelf.clone(), Arc::clone(&deck));
    thread::spawn({
        let server = server.clone();
        move || server.serve(&listener)
    });
    let is_over = Arc::new(AtomicBool::new(false));
    let turning = thread::spawn({
        let (is_over, bell) = (Arc::clone(&is_over), bell.clone());
        move || {
            while !is_over.load(Ordering::Relaxed) {
                let rest = {
                    let mut deck = deck.lock().unwrap_or_else(PoisonError::into_inner);
                    deck.turn(monotonic());
                    deck.rest()
                };
                bell.wait(rest);
            }
        }
    });
    wait();
    client.close();
    is_over.store(true, Ordering::Relaxed);
    bell.ring();
    let _ = turning.join();
    shelf.close();
    board.close();
    server.wait(LAST_STATE_LIMIT);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn words(line: &str) -> Vec<String> {
        line.split_whitespace().map(str::to_owned).collect()
    }

    #[test]
    fn channels_count_from_one_and_the_rest_has_defaults() {
        let flags = Flags::of_play(&words("--source-node mixer --return=15,16")).unwrap();
        let want = Flags {
            source: "mixer".into(),
            returns: vec![14, 15],
            input: u32::MAX,
            outbox: "/outbox".into(),
            archive: "/archive".into(),
            port: 8080,
            report: "/dev/termination-log".into(),
        };
        assert_eq!(flags, want);
        let line = "--source-node mixer --return 3 --in 4 --report /tmp/report";
        let flags = Flags::of_measure(&words(line)).unwrap();
        assert_eq!((flags.returns, flags.input), (vec![2], 3));
    }

    #[test]
    fn a_wrong_command_line_says_why() {
        for (line, why) in [
            ("--return 1", "--source-node is required"),
            ("--source-node mixer", "--return is required"),
            ("--source-node mixer --return 0", "want one or two"),
            ("--source-node mixer --return 1,1", "want one or two"),
            ("--source-node mixer --return 1,2,3", "want one or two"),
            ("--source-node mixer --return 65", "want one or two"),
            ("--source-node mixer --return 1 --port x", "want 0 to 65535"),
            ("--source-node", "needs a value"),
            ("--in 3", "unknown argument"),
        ] {
            let refused = Flags::of_play(&words(line)).unwrap_err();
            assert!(refused.contains(why), "{refused}");
        }
        for (line, why) in [
            ("--source-node mixer --return 1", "--in is required"),
            (
                "--source-node mixer --return 1 --in 1,2",
                "want one channel",
            ),
            ("--port 80", "unknown argument"),
        ] {
            let refused = Flags::of_measure(&words(line)).unwrap_err();
            assert!(refused.contains(why), "{refused}");
        }
    }
}
