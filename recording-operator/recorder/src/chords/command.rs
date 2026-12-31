//! The command line of `recorder chords`, and its life.

use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;
use std::{io, thread};

use hearing::capture::Program as Client;
use hearing::listener::{Listener, Wish};

use super::finder::{Input, channels};
use super::program::Chords;
use crate::http::{self, Server};

/// The chord finder in PipeWire's graph and in its messages.
const PROGRAM: Client = Client {
    name: "chords",
    description: "recording-operator's chord finder",
    takes: "the Studio names",
};

/// How many blocks of sound a second has. Each one can change the state.
const BLOCKS_PER_SECOND: u32 = 20;

/// How long the end waits for the readers of the state to get the end of the stream.
const LAST_STATE_LIMIT: Duration = Duration::from_secs(1);

/// The arguments of `recorder chords`.
#[derive(Clone, Debug, PartialEq)]
pub struct Flags {
    /// The name of the Source, for the log.
    pub source: String,
    /// The name of its node in PipeWire.
    pub node: String,
    pub inputs: Vec<Input>,
    /// The directory of another net than the program's own.
    pub model: Option<PathBuf>,
    /// Where the outbox is mounted, for a Recorder with `spec.layers`.
    pub outbox: Option<PathBuf>,
    pub port: u16,
}

/// Splits arguments such as `--uid=a` and `--uid a` into names and values.
pub fn pairs<'a>(
    arguments: &'a [String],
    known: &'a [&'a str],
) -> impl Iterator<Item = Result<(&'a str, &'a str), String>> {
    let mut arguments = arguments.iter();
    std::iter::from_fn(move || {
        let argument = arguments.next()?;
        let (name, value) = match argument.split_once('=') {
            Some((name, value)) => (name, Some(value)),
            None => (argument.as_str(), None),
        };
        if !known.contains(&name) {
            return Some(Err(format!("unknown argument {name:?}")));
        }
        let value = value.or_else(|| arguments.next().map(String::as_str));
        let pair = value.map(|value| (name, value));
        Some(pair.ok_or_else(|| format!("{name} needs a value")))
    })
}

impl Flags {
    pub fn parse(arguments: &[String]) -> Result<Self, String> {
        let mut flags = Self {
            source: String::new(),
            node: String::new(),
            inputs: Vec::new(),
            model: None,
            outbox: None,
            port: 8080,
        };
        let known = [
            "--source",
            "--source-node",
            "--input",
            "--splitter",
            "--model",
            "--outbox",
            "--port",
        ];
        for argument in pairs(arguments, &known) {
            let (name, value) = argument?;
            match name {
                "--source" => flags.source = value.to_owned(),
                "--source-node" => flags.node = value.to_owned(),
                "--input" => flags.inputs.push(input(value)?),
                "--splitter" => {
                    let mut inputs = flags.inputs.iter_mut();
                    let input = inputs.find(|input| input.name == value);
                    input
                        .ok_or_else(|| {
                            format!("--splitter: no --input before it has the name {value:?}")
                        })?
                        .splits = true;
                }
                "--model" => flags.model = Some(value.into()),
                "--outbox" => flags.outbox = Some(value.into()),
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
            ("--input", flags.inputs.is_empty()),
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
            channels: channels(&self.inputs),
            blocks_per_second: BLOCKS_PER_SECOND,
        }
    }
}

/// Reads an input with its channels of the Source, such as `phone=17,18`.
fn input(text: &str) -> Result<Input, String> {
    let (name, list) = text.split_once('=').unwrap_or_default();
    let number = |number: &str| number.parse().ok().filter(|number| *number >= 1);
    let numbers: Option<Vec<u32>> = list.split(',').map(number).collect();
    match numbers {
        Some(numbers) if !name.is_empty() => Ok(Input {
            name: name.to_owned(),
            numbers,
            splits: false,
        }),
        _ => Err(format!(
            "--input: got {text:?}, want a name, an equals sign, and numbers from 1 on, such as phone=17,18"
        )),
    }
}

/// Serves the state until `wait` returns.
pub fn find(flags: Flags, wait: impl FnOnce()) -> io::Result<()> {
    let socket = http::listen(flags.port)?;
    let wish = flags.wish();
    let chords = Chords::new(
        flags.inputs,
        flags.model.as_deref(),
        flags.outbox,
        Arc::new(move || Listener::start(wish.clone())),
    );
    let server = Server::of_chords(&chords);
    thread::spawn({
        let server = server.clone();
        move || server.serve(&socket)
    });
    wait();
    chords.close();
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
        let file = include_str!("../../testdata/chords-arguments.json");
        let arguments: Vec<String> = serde_json::from_str(file).unwrap();
        assert_eq!(arguments[0], "chords");
        let input = |name: &str, numbers: &[u32], splits| Input {
            name: name.into(),
            numbers: numbers.into(),
            splits,
        };
        let want = Flags {
            source: "node-1-usb-mixer".into(),
            node: "alsa_input.usb-mixer.pro-input-0".into(),
            inputs: vec![
                input("phone", &[17, 18], true),
                input("guitar", &[9], false),
            ],
            model: Some("/model".into()),
            outbox: Some("/outbox".into()),
            port: 8080,
        };
        let flags = Flags::parse(&arguments[1..]).unwrap();
        assert_eq!(flags, want);
        assert_eq!(flags.wish().channels, [16, 17, 8]);
    }

    #[test]
    fn a_channel_of_two_inputs_comes_once() {
        let flags = parse("--source a --source-node b --input one=2,3 --input two=3,1").unwrap();
        assert_eq!(flags.wish().channels, [1, 2, 0]);
    }

    #[test]
    fn a_wrong_command_line_says_why() {
        for (line, want) in [
            ("", "--source is required"),
            ("--source a --input b=1", "--source-node is required"),
            ("--source a --source-node b", "--input is required"),
            ("--input", "--input needs a value"),
            ("--input phone", "--input: got \"phone\", want"),
            ("--input =1", "--input: got \"=1\", want"),
            ("--input phone=1,0", "--input: got \"phone=1,0\", want"),
            ("--input phone=1,,2", "--input: got \"phone=1,,2\", want"),
            ("--splitter phone", "--splitter: no --input before it"),
            ("--port x", "--port: got \"x\", want 0 to 65535"),
            ("more", "unknown argument \"more\""),
        ] {
            let error = parse(line).unwrap_err();
            assert!(error.starts_with(want), "{line:?} says {error:?}");
        }
    }
}
