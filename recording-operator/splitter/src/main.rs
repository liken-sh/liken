//! The command line of the splitter.

use std::path::PathBuf;
use std::process::ExitCode;
use std::time::{Duration, Instant};
use std::{env, io, mem, ptr, thread};

use playback::client::{Client, Trouble};
use splitter::client::{self, Target};
use splitter::desk::Desk;
use splitter::engine::Engine;
use splitter::feed::{self, Feeder, Without};
use splitter::http::{self, Server};
use splitter::model::Model;
use splitter::state::{Board, Condition, Line};
use splitter::time::{milliseconds, monotonic};
use splitter::{ring, work};

const USAGE: &str = "\
Splits a song into its parts while it plays, and sends it back without the
parts that are out.

Usage:
  splitter run [flags]  Run until SIGTERM. PIPEWIRE_NODE names the Sink's node.

Flags:
  --source-node NAME  The node of the Source that has the song. Required
  --in CHANNELS       The Source's one or two channels with the song, such as
                      17,18. The channels count from 1. Required
  --return CHANNELS   The Sink's one or two channels to send it back on, such
                      as 15,16. Required
  --model PATH        The directory with model.json and the weights
                      (default /model)
  --port NUMBER       The port of GET /state, PUT /without, and PUT /direct
                      (default 8080)
  --threads NUMBER    How many threads split the song (default 5)
  --silence DBFS      Below this level, the input is silent and no song plays
                      (default -60)
  --help              Show this text

Exit status:
  0  The splitter was stopped
  1  A failure that another run can fix
  2  The command line or the environment is wrong
";

/// The priority of the threads that split. Everything else on the machine,
/// such as a recorder, comes first.
const NICE: i32 = 10;

/// The rate before PipeWire has said its own. The first block changes it.
const FIRST_RATE: u32 = 48_000;

/// How much the rings hold, in frames: 2 seconds at 48 kHz.
const RING: usize = 96_000;

/// How long the end waits for the clients to get the end of their streams.
const LAST_STATE_LIMIT: Duration = Duration::from_secs(1);

#[derive(Debug, PartialEq)]
struct Flags {
    source: String,
    inputs: Vec<u32>,
    returns: Vec<u32>,
    model: PathBuf,
    port: u16,
    threads: usize,
    /// In dBFS.
    silence: f32,
}

/// Reads one or two channels, which count from 1, and returns them from 0.
fn parse_channels(name: &str, value: &str) -> Result<Vec<u32>, String> {
    let wrong = || format!("{name}: got {value:?}, want one or two channels from 1, such as 17,18");
    let channels: Vec<u32> = value
        .split(',')
        .map(|channel| channel.parse::<u32>().ok()?.checked_sub(1))
        .collect::<Option<_>>()
        .ok_or_else(wrong)?;
    let is_one_twice = channels.len() == 2 && channels[0] == channels[1];
    if channels.len() > 2 || is_one_twice || channels.iter().any(|channel| *channel >= 64) {
        return Err(wrong());
    }
    Ok(channels)
}

fn parse_flags(mut arguments: impl Iterator<Item = String>) -> Result<Flags, String> {
    let (mut source, mut inputs, mut returns) = (None, None, None);
    let mut flags = Flags {
        source: String::new(),
        inputs: Vec::new(),
        returns: Vec::new(),
        model: "/model".into(),
        port: 8080,
        threads: 5,
        silence: -60.0,
    };
    while let Some(argument) = arguments.next() {
        let (name, value) = match argument.split_once('=') {
            Some((name, value)) => (name.to_owned(), Some(value.to_owned())),
            None => (argument, None),
        };
        if ![
            "--source-node",
            "--in",
            "--return",
            "--model",
            "--port",
            "--threads",
            "--silence",
        ]
        .contains(&name.as_str())
        {
            return Err(format!("unknown argument {name:?}"));
        }
        let value = value
            .or_else(|| arguments.next())
            .ok_or_else(|| format!("{name} needs a value"))?;
        match name.as_str() {
            "--source-node" => source = Some(value).filter(|name| !name.is_empty()),
            "--in" => inputs = Some(parse_channels(&name, &value)?),
            "--return" => returns = Some(parse_channels(&name, &value)?),
            "--model" => flags.model = value.into(),
            "--port" => {
                flags.port = value
                    .parse()
                    .map_err(|error| format!("--port: got {value:?}, want 0 to 65535: {error}"))?;
            }
            "--silence" => {
                flags.silence = value
                    .parse()
                    .ok()
                    .filter(|level| (-100.0..=-20.0).contains(level))
                    .ok_or_else(|| format!("--silence: got {value:?}, want -100 to -20"))?;
            }
            _ => {
                flags.threads = value
                    .parse()
                    .ok()
                    .filter(|threads| (1..=64).contains(threads))
                    .ok_or_else(|| format!("--threads: got {value:?}, want 1 to 64"))?;
            }
        }
    }
    flags.source = source.ok_or("--source-node is required")?;
    flags.inputs = inputs.ok_or("--in is required")?;
    flags.returns = returns.ok_or("--return is required")?;
    Ok(flags)
}

/// An error, and the exit status for it.
struct Failure(u8, String);

fn main() -> ExitCode {
    let mut arguments = env::args().skip(1);
    let command = arguments.next().unwrap_or_default();
    let rest: Vec<String> = arguments.collect();
    if command == "--help" || rest.iter().any(|argument| argument == "--help") {
        print!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    if command != "run" {
        eprintln!("splitter: got command {command:?}, want run\n\n{USAGE}");
        return ExitCode::from(2);
    }
    let flags = match parse_flags(rest.into_iter()) {
        Ok(flags) => flags,
        Err(message) => {
            eprintln!("splitter: {message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    match run(flags) {
        Ok(()) => ExitCode::SUCCESS,
        Err(Failure(status, message)) => {
            eprintln!("splitter: {message}");
            ExitCode::from(status)
        }
    }
}

fn run(flags: Flags) -> Result<(), Failure> {
    let sink = env::var("PIPEWIRE_NODE")
        .ok()
        .filter(|node| !node.is_empty())
        .ok_or_else(|| {
            let message = "PIPEWIRE_NODE is not set: the container needs a claim for a Sink";
            Failure(2, message.into())
        })?;
    // libpipewire would send every stream to this node, the one that
    // captures the Source too.
    // SAFETY: the process has only this thread.
    unsafe { env::remove_var("PIPEWIRE_NODE") };
    // Every thread inherits this, so it comes before the first of them.
    let signals = block_signals();
    let failed =
        |doing: &'static str| move |error: io::Error| Failure(1, format!("{doing}: {error}"));

    let listener = http::listen(flags.port).map_err(failed("listening for HTTP requests"))?;
    let board = Board::default();
    let model = Model::read(&flags.model);
    let song = model.as_ref().ok().map(|model| {
        let desk = Desk::new(
            FIRST_RATE,
            model.window_seconds(),
            model.parts.len(),
            10f32.powf(flags.silence / 20.0),
        );
        (Without::new(model), desk)
    });
    let (without, desk) = song.clone().unzip();
    let server = Server::new(board.clone(), without, desk);
    let serving = server.clone();
    thread::spawn(move || serving.serve(&listener));

    let client = match (model, song) {
        (Ok(model), Some(song)) => Some(start(flags, sink, model, song, &board)?),
        (model, _) => {
            // Only another image can fix this, and a program that ends would
            // not say it to anyone who looks at the state.
            let message = model.err().unwrap_or_default();
            eprintln!("splitter: {message}");
            let board = board.clone();
            thread::spawn(move || {
                loop {
                    board.publish(Line {
                        now: milliseconds(monotonic()),
                        ..Line::quiet(Condition::Failed, Some(message.clone()))
                    });
                    thread::sleep(feed::LONGEST);
                }
            });
            None
        }
    };
    wait_for_signal(&signals);
    if let Some(client) = client {
        client.stop();
    }
    board.close();
    server.wait(LAST_STATE_LIMIT);
    Ok(())
}

/// Starts the threads that split the song and move it.
fn start(
    flags: Flags,
    sink: String,
    model: Model,
    (without, desk): (Without, Desk),
    board: &Board,
) -> Result<Client, Failure> {
    let failed =
        |doing: &'static str| move |error: io::Error| Failure(1, format!("{doing}: {error}"));
    let parts = model.parts.len();
    let (phone, phone_reader) = ring::inlet(RING).map_err(failed("creating a ring"))?;
    let (sink_writer, sink_ring) = ring::outlet(2, RING);
    let (node_writer, node) = ring::outlet(2 + 2 * parts, RING);
    let (played, played_reader) = rtrb::RingBuffer::new(1024);
    let trouble = Trouble::new("splitter", "the Source and the Sink are linked");
    let ends = feed::Ends {
        phone: phone_reader,
        sink: sink_writer,
        node: node_writer,
        played: played_reader,
    };
    let shared = (without, trouble.clone(), board.clone());
    let feeder = Feeder::new(
        model.clone(),
        ends,
        desk.clone(),
        shared,
        FIRST_RATE,
        Instant::now(),
    );
    thread::Builder::new()
        .name("feeder".into())
        .spawn(move || feeder.run())
        .map_err(failed("starting the feeder"))?;
    let (directory, threads) = (flags.model, flags.threads);
    thread::Builder::new()
        .name("split".into())
        .spawn(move || {
            lower_priority();
            work::run(&desk, &model, || Engine::load(&model, &directory, threads))
        })
        .map_err(failed("starting the thread that splits"))?;
    let target = Target {
        source: flags.source,
        inputs: flags.inputs,
        sink,
        returns: flags.returns,
    };
    let ends = client::Ends {
        phone,
        sink: sink_ring,
        node,
        played,
    };
    client::start(target, ends, trouble).map_err(failed("starting the PipeWire client"))
}

/// Lowers the priority of this thread. The threads that it starts inherit
/// it, so OpenVINO's have it too.
fn lower_priority() {
    // SAFETY: the call takes numbers only. In Linux, 0 is this thread and
    // not the process.
    if unsafe { libc::setpriority(libc::PRIO_PROCESS, 0, NICE) } != 0 {
        eprintln!(
            "splitter: lowering the priority of the thread that splits: {}",
            io::Error::last_os_error()
        );
    }
}

/// Blocks SIGTERM and SIGINT, so that only `wait_for_signal` gets them.
fn block_signals() -> libc::sigset_t {
    // SAFETY: sigemptyset initializes the set before anything reads it, and
    // every pointer is valid for the call.
    unsafe {
        let mut signals = mem::zeroed();
        libc::sigemptyset(&mut signals);
        libc::sigaddset(&mut signals, libc::SIGTERM);
        libc::sigaddset(&mut signals, libc::SIGINT);
        libc::pthread_sigmask(libc::SIG_BLOCK, &signals, ptr::null_mut());
        signals
    }
}

fn wait_for_signal(signals: &libc::sigset_t) {
    let mut signal = 0;
    // SAFETY: both pointers are valid for the call.
    unsafe { libc::sigwait(signals, &mut signal) };
}

#[cfg(test)]
mod tests {
    use super::*;

    const NEEDED: [&str; 3] = ["--source-node=mixer", "--in=17,18", "--return=15"];

    fn parse(arguments: &[&str]) -> Result<Flags, String> {
        parse_flags(arguments.iter().map(|argument| (*argument).to_owned()))
    }

    #[test]
    fn channels_count_from_one_and_the_rest_has_defaults() {
        let flags =
            parse(&[&NEEDED[..], &["--port", "9000", "--silence", "-55.5"]].concat()).unwrap();
        let want = Flags {
            source: "mixer".into(),
            inputs: vec![16, 17],
            returns: vec![14],
            model: "/model".into(),
            port: 9000,
            threads: 5,
            silence: -55.5,
        };
        assert_eq!(flags, want);
    }

    #[test]
    fn a_wrong_flag_is_named_in_the_error() {
        for (arguments, want) in [
            (&["--input", "1"][..], "unknown argument \"--input\""),
            (&["--in"], "--in needs a value"),
            (&["--in", "0,1"], "--in: got \"0,1\", want one or two"),
            (&["--in", "1,2,3"], "--in: got \"1,2,3\""),
            (&["--return", "2,2"], "--return: got \"2,2\""),
            (&["--return", "65"], "--return: got \"65\""),
            (&["--port", "x"], "--port: got \"x\", want 0 to 65535"),
            (
                &["--silence", "0"],
                "--silence: got \"0\", want -100 to -20",
            ),
            (&["--threads", "0"], "--threads: got \"0\", want 1 to 64"),
            (&["--in", "1", "--return", "1"], "--source-node is required"),
            (&["--source-node=", "--in=1"], "--source-node is required"),
            (&["--source-node=a", "--return=1"], "--in is required"),
            (&["--source-node=a", "--in=1"], "--return is required"),
        ] {
            let error = parse(arguments).unwrap_err();
            assert!(error.starts_with(want), "got {error:?}, want {want:?}");
        }
    }
}
