//! The command line of the tuner, and its life.

use std::sync::Arc;
use std::time::Duration;
use std::{io, thread};

use hearing::capture::Program as Client;
use hearing::listener::{Listener, Wish};

use super::ear::BLOCKS_PER_SECOND;
use super::program::Tuner;
use super::state::Input;
use crate::http::{self, Server};

/// The tuner in PipeWire's graph and in its messages.
const PROGRAM: Client = Client {
    name: "tuner",
    description: "recording-operator's tuner",
    takes: "the Studio names",
};

/// How long the end waits for the readers of the state to get the end of the stream.
const LAST_STATE_LIMIT: Duration = Duration::from_secs(1);

/// The arguments of `recorder tuner`.
#[derive(Clone, Debug, PartialEq)]
pub struct Flags {
    /// The name of the Source, which each line repeats.
    pub source: String,
    /// The name of its node in PipeWire.
    pub node: String,
    pub channels: Vec<Input>,
    pub port: u16,
}

impl Flags {
    pub fn parse(arguments: &[String]) -> Result<Self, String> {
        let mut flags = Self {
            source: String::new(),
            node: String::new(),
            channels: Vec::new(),
            port: 8080,
        };
        let mut arguments = arguments.iter();
        while let Some(argument) = arguments.next() {
            let (name, value) = match argument.split_once('=') {
                Some((name, value)) => (name, Some(value.to_owned())),
                None => (argument.as_str(), None),
            };
            if !["--source", "--source-node", "--channel", "--port"].contains(&name) {
                return Err(format!("unknown argument {name:?}"));
            }
            let value = value
                .or_else(|| arguments.next().cloned())
                .ok_or_else(|| format!("{name} needs a value"))?;
            match name {
                "--source" => flags.source = value,
                "--source-node" => flags.node = value,
                "--channel" => flags.channels.push(channel(&value)?),
                _ => {
                    flags.port = value.parse().map_err(|error| {
                        format!("--port: got {value:?}, want 0 to 65535: {error}")
                    })?;
                }
            }
        }
        for (name, is_missing) in [
            ("--source", flags.source.is_empty()),
            ("--source-node", flags.node.is_empty()),
            ("--channel", flags.channels.is_empty()),
        ] {
            if is_missing {
                return Err(format!("{name} is required"));
            }
        }
        Ok(flags)
    }

    fn wish(&self) -> Wish {
        Wish {
            program: PROGRAM,
            node: self.node.clone(),
            channels: self.channels.iter().map(|each| each.number - 1).collect(),
            blocks_per_second: BLOCKS_PER_SECOND,
        }
    }
}

/// Reads a channel such as `4=trumpet`.
fn channel(text: &str) -> Result<Input, String> {
    let (number, name) = text.split_once('=').unwrap_or_default();
    match number.parse() {
        Ok(number @ 1..) if !name.is_empty() => Ok(Input {
            number,
            name: name.to_owned(),
        }),
        _ => Err(format!(
            "--channel: got {text:?}, want a number from 1 on, an equals sign, and a name, such as 4=trumpet"
        )),
    }
}

/// Serves the state until `wait` returns.
pub fn tune(flags: Flags, wait: impl FnOnce()) -> io::Result<()> {
    let socket = http::listen(flags.port)?;
    let wish = flags.wish();
    let tuner = Tuner::new(
        flags.source,
        flags.channels,
        Arc::new(move || Listener::start(wish.clone())),
    );
    let server = Server::of_tuner(tuner.clone());
    thread::spawn({
        let server = server.clone();
        move || server.serve(&socket)
    });
    wait();
    tuner.close();
    server.wait(LAST_STATE_LIMIT);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn parse(line: &str) -> Result<Flags, String> {
        let words: Vec<String> = line.split_whitespace().map(str::to_owned).collect();
        Flags::parse(&words)
    }

    /// The operator's tests write the same arguments.
    #[test]
    fn the_arguments_of_the_operator() {
        let file = include_str!("../../testdata/tuner-arguments.json");
        let arguments: Vec<String> = serde_json::from_str(file).unwrap();
        assert_eq!(arguments[0], "tuner");
        let input = |number, name: &str| Input {
            number,
            name: name.to_owned(),
        };
        let want = Flags {
            source: "node-1-usb-mixer".into(),
            node: "alsa_input.usb-mixer.pro-input-0".into(),
            channels: vec![input(4, "trumpet"), input(11, "a=b")],
            port: 8080,
        };
        let flags = Flags::parse(&arguments[1..]).unwrap();
        assert_eq!(flags, want);
        assert_eq!(flags.wish().channels, [3, 10]);
    }

    #[test]
    fn a_wrong_command_line_says_why() {
        for (line, want) in [
            ("", "--source is required"),
            ("--source a --channel 1=kick", "--source-node is required"),
            ("--source a --source-node b", "--channel is required"),
            (
                "--source a --source-node b --channel",
                "--channel needs a value",
            ),
            ("--channel 0=kick", "--channel: got \"0=kick\", want"),
            ("--channel kick", "--channel: got \"kick\", want"),
            ("--channel 1=", "--channel: got \"1=\", want"),
            ("--channel -1=kick", "--channel: got \"-1=kick\", want"),
            ("--port x", "--port: got \"x\", want 0 to 65535"),
            ("more", "unknown argument \"more\""),
            ("--volume 3", "unknown argument \"--volume\""),
        ] {
            let error = parse(line).unwrap_err();
            assert!(error.starts_with(want), "{line:?} says {error:?}");
        }
    }
}
