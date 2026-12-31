//! The command line of the recorder.

use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use std::{env, fs, io, mem, ptr, thread};

use jiff::Timestamp;

use recorder::align::Reference;
use recorder::beside::Beside;
use recorder::capture::{Capture, Does, Link, Scheduling, Status, Target};
use recorder::chords::command::{self as chords, Flags as ChordsFlags};
use recorder::chords::job::name_chords;
use recorder::clocks::Clocks;
use recorder::conductor::command::{self as conductor, Flags as ConductorFlags};
use recorder::gaps;
use recorder::http::{self, Server};
use recorder::levels::Levels;
use recorder::listen::{self, Listener};
use recorder::lock::Lock;
use recorder::midi::ports::{Devices, Ports, Wake};
use recorder::notes::keeper;
use recorder::outbox::Outbox;
use recorder::player::command::{self as player, Flags as PlayerFlags};
use recorder::player::measure;
use recorder::record::{Recording, Stop};
use recorder::report::Report;
use recorder::ring::{self, Consumer};
use recorder::session::Session;
use recorder::state::{Board, Reason, State};
use recorder::time::monotonic;
use recorder::tuner::command::{self as tuner, Flags as TunerFlags};
use recorder::volume::Disk;
use recorder::writer::{Now, Writer};
use recorder::{archive, bug, capture, discard, overview};

const USAGE: &str = "\
Records the tracks of a session from PipeWire, and archives or discards them.
Also serves the notes of MIDI ports without a session, plays the layers of a
song on a mixer, sends a MIDI clock at the speed of that mixer, and finds the
pitch and the chords of what people play.

Usage:
  recorder record [flags]   Record until SIGTERM. The source is the node that
                            PIPEWIRE_NODE names, or the session file.
  recorder archive [flags]  Move a finished session to the archive.
  recorder discard [flags]  Delete a session from the outbox.
  recorder listen [flags]   Serve the notes of the ports in LISTEN_PORTS until
                            SIGTERM, and save nothing. An example is
                            keys=MIDI_DEVICE_KEYS, where the variable
                            MIDI_DEVICE_KEYS has the path of the device.
  recorder play [flags]     Play the layers of a song on the Sink that
                            PIPEWIRE_NODE names, until SIGTERM.
  recorder measure [flags]  Measure how long a sound takes from the return of
                            that Sink to an input of the Source.
  recorder conduct [flags]  Send a MIDI clock to the device in MIDI_DEVICE_CLOCK
                            until SIGTERM, at the speed of the Sink that
                            PIPEWIRE_NODE names. A client of the socket starts
                            and stops it.
  recorder tuner [flags]    Find the pitch of channels of the Source until
                            SIGTERM, while somebody reads GET /state.
  recorder chords [flags]   Find the chords of inputs of the Source until
                            SIGTERM, while somebody reads GET /state.
  recorder name-chords [flags]
                            Write the chords of an archived session to
                            chords.yaml beside its tracks.

Flags:
  --session PATH  The session file (default /etc/recorder/session.json)
  --outbox PATH   The directory with a directory for each session
                  (default /outbox). chords: the same, and without it
                  there is no GET /chords
  --archive PATH  archive, play, name-chords: the root of the archive
                  (default /archive)
  --port NUMBER   record: the port of GET /state, GET /levels, and
                  GET /overview. listen: the port of GET /notes
                  play: the port of its requests
                  tuner, chords: the port of GET /state (default 8080)
  --source-node NAME
                  play, measure, tuner, chords: the PipeWire node of the Source
                  that is recorded. Required
  --source NAME   tuner, chords: the name of the Source. Required
  --channel NUMBER=NAME
                  tuner: a channel of the Source, such as 4=trumpet. Required,
                  and can come again for more channels
  --input NAME=LIST
                  chords: an input with its channels of the Source, such as
                  phone=17,18. name-chords: an input with its tracks, such as
                  piano=piano-left,piano-right. Required, and can come again
  --splitter NAME chords: an --input before it that people hear through the
                  splitter. Can come again
  --model PATH    chords, name-chords: the directory of another net than the
                  program's own
  --directory NAME
                  name-chords: the directory of the session in the archive.
                  Required
  --uid UID       name-chords: the uid of the Recording. Required
  --return CHANNELS
                  play, measure: the Sink's one or two channels to play on, such
                  as 15,16. Required
  --in CHANNEL    measure: the channel of the Source that the sound comes back
                  on. Required
  --socket PATH   conduct: the Unix socket for its client
                  (default /run/conductor/clock.sock)
  --report PATH   Where the report of archive, discard, measure, or name-chords, or
                  the reason of a failure, goes (default /dev/termination-log)
  --help          Show this text

Exit status:
  0  The recording was stopped and saved, everything is archived, the
     session is deleted, the player, the clock, the tuner, or the chord
     finder was stopped, the time is measured, or chords.yaml is written
  1  A failure that another run can fix
  2  The command line, the environment, or the session file is wrong
  3  A failure of the archive that only a person can fix
";

/// How long to wait before opening the outbox again. Neither a lock that
/// is released nor a volume that gets space again sends an event. The first
/// audio of another session does, but the operator starts a recorder that
/// lines up with one only after that, so this wait is rare.
const OUTBOX_RETRY: Duration = Duration::from_secs(1);

/// How long the end waits for the last notes, after the audio is finished.
const LAST_NOTES_LIMIT: Duration = Duration::from_secs(2);

/// How long the end waits for the readers of the state to get it.
const LAST_STATE_LIMIT: Duration = Duration::from_secs(1);

/// The recorder in PipeWire's graph and in its messages.
const PROGRAM: capture::Program = capture::Program {
    name: "recorder",
    description: "recording-operator's recorder",
    takes: "the session records",
};

struct Flags {
    session: PathBuf,
    outbox: PathBuf,
    archive: PathBuf,
    port: u16,
    report: PathBuf,
}

/// An error, and the exit status for it.
struct Failure(u8, String);

fn parse_flags(mut arguments: impl Iterator<Item = String>) -> Result<Flags, String> {
    let mut flags = Flags {
        session: "/etc/recorder/session.json".into(),
        outbox: "/outbox".into(),
        archive: "/archive".into(),
        port: 8080,
        report: "/dev/termination-log".into(),
    };
    while let Some(argument) = arguments.next() {
        let (name, value) = match argument.split_once('=') {
            Some((name, value)) => (name.to_owned(), Some(value.to_owned())),
            None => (argument, None),
        };
        if !["--session", "--outbox", "--archive", "--port", "--report"].contains(&name.as_str()) {
            return Err(format!("unknown argument {name:?}"));
        }
        let value = value
            .or_else(|| arguments.next())
            .ok_or_else(|| format!("{name} needs a value"))?;
        match name.as_str() {
            "--session" => flags.session = value.into(),
            "--outbox" => flags.outbox = value.into(),
            "--archive" => flags.archive = value.into(),
            "--report" => flags.report = value.into(),
            _ => {
                flags.port = value
                    .parse()
                    .map_err(|error| format!("--port: got {value:?}, want 0 to 65535: {error}"))?;
            }
        }
    }
    Ok(flags)
}

fn main() -> ExitCode {
    let mut arguments = env::args().skip(1);
    let command = arguments.next().unwrap_or_default();
    let rest: Vec<String> = arguments.collect();
    if command == "--help" || rest.iter().any(|argument| argument == "--help") {
        print!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    if command == "conduct" {
        return conduct(&rest);
    }
    if command == "play" || command == "measure" {
        return play_or_measure(&command, &rest);
    }
    if command == "tuner" {
        return tune(&rest);
    }
    if command == "chords" {
        return find_chords(&rest);
    }
    if command == "name-chords" {
        return ExitCode::from(name_chords(&rest));
    }
    if !["record", "archive", "discard", "listen"].contains(&command.as_str()) {
        eprintln!(
            "recorder: got command {command:?}, want record, archive, discard, listen, play, measure, conduct, tuner, chords, or name-chords\n\n{USAGE}"
        );
        return ExitCode::from(2);
    }
    let flags = match parse_flags(rest.into_iter()) {
        Ok(flags) => flags,
        Err(message) => {
            eprintln!("recorder: {message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    let result = if command == "listen" {
        listen(&flags).map(|()| 0)
    } else {
        read_session(&flags.session).and_then(|session| match command.as_str() {
            "record" => record(&flags, session).map(|()| 0),
            "archive" => {
                let report = archive::run(&session, &flags.outbox, &flags.archive);
                Ok(finish_job(&flags, &report))
            }
            _ => Ok(finish_job(&flags, &discard::run(&session, &flags.outbox))),
        })
    };
    match result {
        Ok(status) => ExitCode::from(status),
        Err(Failure(status, message)) => {
            eprintln!("recorder: {message}");
            write_report(&flags.report, &message);
            ExitCode::from(status)
        }
    }
}

/// Sends a MIDI clock until the process is told to stop.
fn conduct(arguments: &[String]) -> ExitCode {
    let flags = ConductorFlags::parse(arguments, |name| env::var(name).ok());
    // libpipewire would send every stream to this node.
    // SAFETY: no other thread runs yet that could read the environment.
    unsafe { env::remove_var("PIPEWIRE_NODE") };
    let flags = match flags {
        Ok(flags) => flags,
        Err(message) => {
            eprintln!("recorder: {message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    // Every thread inherits this, so it comes before the first of them.
    let signals = block_signals();
    match conductor::conduct(flags, || wait_for_signal(&signals)) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("recorder: starting the conductor: {error}");
            ExitCode::from(1)
        }
    }
}

/// Finds the pitch of what people play until the process is told to stop.
fn tune(arguments: &[String]) -> ExitCode {
    hear(TunerFlags::parse(arguments), "the tuner", tuner::tune)
}

/// Finds the chords of what people play until the process is told to stop.
fn find_chords(arguments: &[String]) -> ExitCode {
    hear(
        ChordsFlags::parse(arguments),
        "the chord finder",
        chords::find,
    )
}

/// Runs a program that hears the Source and serves what it finds. Its `run` ends when the function
/// that it gets returns.
fn hear<F>(
    flags: Result<F, String>,
    program: &str,
    run: impl FnOnce(F, Box<dyn FnOnce()>) -> io::Result<()>,
) -> ExitCode {
    // The claim is for a Sink of the same machine, and libpipewire would send every stream to
    // its node.
    // SAFETY: no other thread runs yet that could read the environment.
    unsafe { env::remove_var("PIPEWIRE_NODE") };
    let flags = match flags {
        Ok(flags) => flags,
        Err(message) => {
            eprintln!("recorder: {message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    bug::ends_the_process();
    // Every thread inherits this, so it comes before the first of them.
    let signals = block_signals();
    match run(flags, Box::new(move || wait_for_signal(&signals))) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("recorder: starting {program}: {error}");
            ExitCode::from(1)
        }
    }
}

/// Runs one of the two commands that play on a Sink.
fn play_or_measure(command: &str, arguments: &[String]) -> ExitCode {
    let sink = env::var("PIPEWIRE_NODE").unwrap_or_default();
    // libpipewire would send every stream to this node.
    // SAFETY: no other thread runs yet that could read the environment.
    unsafe { env::remove_var("PIPEWIRE_NODE") };
    let is_play = command == "play";
    let flags = if is_play {
        PlayerFlags::of_play(arguments)
    } else {
        PlayerFlags::of_measure(arguments)
    };
    let flags = match flags {
        Ok(flags) => flags,
        Err(message) => {
            eprintln!("recorder: {message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    if sink.is_empty() {
        eprintln!("recorder: PIPEWIRE_NODE is not set: the container needs a claim for a Sink");
        return ExitCode::from(2);
    }
    let report = flags.report.clone();
    let result = if is_play {
        // Every thread inherits this, so it comes before the first of them.
        let signals = block_signals();
        player::play(flags, sink, || wait_for_signal(&signals))
            .map_err(|error| format!("starting the player: {error}"))
    } else {
        measure::run(flags.cable(sink)).map(|measured| {
            let json = serde_json::to_string(&measured).unwrap_or_default();
            write_report(&report, &json);
            let _ = writeln!(io::stdout(), "{json}");
        })
    };
    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(message) => {
            eprintln!("recorder: {message}");
            write_report(&report, &message);
            ExitCode::from(1)
        }
    }
}

fn read_session(path: &Path) -> Result<Session, Failure> {
    let failure = |error: String| Failure(2, format!("reading {}: {error}", path.display()));
    let json = fs::read(path).map_err(|error| failure(error.to_string()))?;
    Session::parse(&json).map_err(|error| failure(error.to_string()))
}

/// Writes the text that the kubelet copies to the container's status. The
/// kubelet creates the file. Outside of a pod nothing reads it, so a
/// failure here is only logged.
fn write_report(path: &Path, text: &str) {
    if let Err(error) = fs::write(path, text) {
        eprintln!(
            "recorder: writing the report to {}: {error}",
            path.display()
        );
    }
}

/// Writes the report of a `Job`, and returns its exit status.
fn finish_job(flags: &Flags, report: &Report) -> u8 {
    for failure in &report.failed {
        eprintln!("recorder: {}", failure.message);
    }
    let json = report.to_termination_message();
    write_report(&flags.report, &json);
    let _ = writeln!(io::stdout(), "{json}");
    report.exit_status()
}

fn record(flags: &Flags, session: Session) -> Result<(), Failure> {
    let claimed = env::var("PIPEWIRE_NODE").ok();
    // SAFETY: no other thread runs yet that could read the environment.
    unsafe {
        // libpipewire links every stream to the node in this variable,
        // whatever target the stream has.
        env::remove_var("PIPEWIRE_NODE");
    }
    let comes_and_goes = session.node.is_some();
    let node = session
        .node
        .clone()
        .or(claimed)
        .filter(|node| !node.is_empty())
        .ok_or_else(|| {
            let message = "PIPEWIRE_NODE is not set: the container needs a claim for a Source";
            Failure(2, message.into())
        })?;
    // Every thread inherits this, so it comes before the first of them.
    let signals = block_signals();
    let failed =
        |doing: &'static str| move |error: io::Error| Failure(1, format!("{doing}: {error}"));

    let levels = Levels::new(session.tracks.len());
    let (producer, consumer) = ring::ring(ring::samples_for(session.tracks.len()), levels.meter())
        .map_err(failed("creating the ring"))?;
    let stop = Stop::default();
    thread::spawn({
        let (stop, waker) = (stop.clone(), consumer.waker());
        move || {
            wait_for_signal(&signals);
            stop.request(monotonic());
            waker.wake();
        }
    });
    let is_stopped = || stop.requested().is_some();

    let board = Board::new(State::not_capturing(
        Reason::Connecting,
        "The recorder is starting",
    ));
    keeper::announce(&board, &session.instruments);
    let wake = Wake::new().map_err(failed("creating an eventfd"))?;
    let beside = Beside::new(session.tracks.len(), levels.clone(), wake.clone());
    let instruments = session.instruments.iter().map(|i| i.name.clone());
    let notes = Arc::new(Mutex::new(overview::Notes::new(instruments.collect())));
    let listener = http::listen(flags.port).map_err(failed("listening for HTTP requests"))?;
    let overview = http::Overview {
        names: session.tracks.iter().map(|t| t.name.clone()).collect(),
        beside: beside.clone(),
        notes: Arc::clone(&notes),
    };
    let clocks = Clocks::default();
    let server = Server::of_session(board.clone(), levels.clone(), overview, clocks.clone());
    thread::spawn({
        let server = server.clone();
        move || server.serve(&listener)
    });
    thread::spawn({
        let levels = levels.clone();
        move || levels.run()
    });
    thread::spawn({
        let board = board.clone();
        move || clocks.follow(&board)
    });

    let directory = flags.outbox.join(&session.uid);
    let Some((_lock, writer)) = open(&flags.outbox, &session, &consumer, &board, is_stopped) else {
        return Ok(());
    };
    let writer = writer.telling(beside.clone());
    let keeper = keeper::Handle::start(
        &directory,
        &session,
        notes,
        beside,
        wake,
        board.clone(),
        Devices::CLAIMED,
    );
    let status = Status::new(PROGRAM.name, consumer.waker());
    let target = Target {
        program: PROGRAM,
        // A session needs each cycle, so the graph waits for the recorder.
        scheduling: Scheduling::Synchronous,
        node: node.clone(),
        channels: session.tracks.iter().map(|t| t.channel - 1).collect(),
        sample_rate: writer.sample_rate(),
        comes_and_goes,
        does: if session.tracks.is_empty() {
            Does::KeepTime
        } else {
            Does::Capture
        },
    };
    let capture = Capture::start(target, producer, status.clone())
        .map_err(failed("starting the PipeWire client"))?;
    let mut recording = Recording::new(writer, consumer, board, node, now, stop.clone());
    let missing = loop {
        recording.turn(&status.get());
        if is_stopped() {
            break None;
        }
        if let Link::SourceMissing(message) = status.get() {
            break Some(message);
        }
        recording.wait();
    };
    capture.stop();
    levels.close();
    let finished = recording.finish(missing.as_deref().unwrap_or("The recorder was stopped"));
    keeper.finish(LAST_NOTES_LIMIT);
    finished.map_err(failed("finishing the files"))?;
    server.wait(LAST_STATE_LIMIT);
    match missing {
        Some(message) => Err(Failure(1, message)),
        None => Ok(()),
    }
}

/// Serves the notes of the ports until the process is told to stop.
fn listen(flags: &Flags) -> Result<(), Failure> {
    let ports = env::var("LISTEN_PORTS").unwrap_or_default();
    let sources =
        listen::parse_ports(&ports, Devices::CLAIMED).map_err(|message| Failure(2, message))?;
    let failed =
        |doing: &'static str| move |error: io::Error| Failure(1, format!("{doing}: {error}"));
    let signals = block_signals();
    let wake = Wake::new().map_err(failed("creating an eventfd"))?;
    let names = sources.iter().map(|source| source.name.clone()).collect();
    let listener = Listener::new(names, wake);
    let socket = http::listen(flags.port).map_err(failed("listening for HTTP requests"))?;
    let server = Server::of_notes(listener.clone());
    thread::spawn({
        let server = server.clone();
        move || server.serve(&socket)
    });
    thread::spawn({
        let listener = listener.clone();
        move || {
            wait_for_signal(&signals);
            listener.close();
        }
    });
    listener.run(Ports::new(sources, Devices::CLAIMED));
    server.wait(LAST_STATE_LIMIT);
    Ok(())
}

/// What an attempt to open a session's directory found.
enum Opened<'a> {
    Files(Lock, Box<Writer<Disk>>),
    /// Another process has the directory.
    Locked,
    /// The session that the files should line up with has no first frame yet.
    TooEarly(&'a str),
}

/// Opens the session's directory, and tries again until that succeeds or
/// the recorder is stopped. Exiting instead would make the kubelet wait
/// longer after each failure, up to five minutes.
fn open(
    outbox: &Path,
    session: &Session,
    consumer: &Consumer,
    board: &Board,
    is_stopped: impl Fn() -> bool,
) -> Option<(Lock, Writer<Disk>)> {
    let names: Vec<String> = session.tracks.iter().map(|t| t.file_name()).collect();
    let directory = &outbox.join(&session.uid);
    let open_once = || -> io::Result<Opened> {
        fs::create_dir_all(directory)?;
        let Some(lock) = Lock::try_acquire(directory)? else {
            return Ok(Opened::Locked);
        };
        let mut align_to = None;
        if let Some(uid) = &session.align_to
            && gaps::read(&directory.join(gaps::FILE_NAME))?.is_none()
        {
            align_to = Reference::read(&outbox.join(uid).join(gaps::FILE_NAME))?;
            if align_to.is_none() {
                return Ok(Opened::TooEarly(uid));
            }
        }
        let files = Outbox::open(Disk, directory, &names)?;
        let writer = Writer::new(files, names.len())?
            .aligned_to(align_to)
            .logging_clock(session.log_clock);
        // Without a rate, there is no session whose space this could be.
        let kept = session.keep_free.zip(writer.sample_rate());
        let writer = writer.keeping_free(kept.map_or(0, |(kept, rate)| kept.bytes(rate)));
        Ok(Opened::Files(lock, Box::new(writer)))
    };
    while !is_stopped() {
        board.begin_step();
        let result = open_once();
        board.end_step();
        let (reason, message) = match result {
            Ok(Opened::Files(lock, writer)) => return Some((lock, *writer)),
            Ok(Opened::TooEarly(uid)) => (
                Reason::Connecting,
                format!("Waiting for the first audio of the session {uid}"),
            ),
            Ok(Opened::Locked) => (
                Reason::OutboxLocked,
                format!("Another process has {}", directory.display()),
            ),
            Err(error) => (
                match error.kind() {
                    io::ErrorKind::StorageFull | io::ErrorKind::QuotaExceeded => Reason::OutboxFull,
                    _ => Reason::OutboxFailed,
                },
                format!("Opening {} failed: {error}", directory.display()),
            ),
        };
        let state = State::not_capturing(reason, message);
        if state != board.current() {
            eprintln!("recorder: {}", state.message.as_deref().unwrap_or_default());
            board.publish(state);
        }
        consumer.wait(OUTBOX_RETRY);
    }
    None
}

fn now() -> Now {
    Now {
        wall: Timestamp::now(),
        monotonic: monotonic(),
    }
}

/// Blocks SIGTERM and SIGINT, so that only `wait_for_signal` gets them.
fn block_signals() -> libc::sigset_t {
    // SAFETY: sigemptyset initializes the set before anything reads it,
    // and every pointer is valid for the call.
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

    fn parse(arguments: &[&str]) -> Result<Flags, String> {
        parse_flags(arguments.iter().map(|argument| (*argument).to_owned()))
    }

    #[test]
    fn a_flag_takes_its_value_after_a_space_or_an_equals_sign() {
        let flags = parse(&["--port", "9000", "--outbox=/tmp/outbox"])
            .ok()
            .unwrap();
        assert_eq!((flags.port, flags.outbox), (9000, "/tmp/outbox".into()));
        assert_eq!(flags.archive, Path::new("/archive"));
    }

    #[test]
    fn a_wrong_flag_is_named_in_the_error() {
        for (arguments, want) in [
            (&["--ports", "1"][..], "unknown argument \"--ports\""),
            (&["--port"], "--port needs a value"),
            (&["--port", "x"], "--port: got \"x\", want 0 to 65535"),
        ] {
            let error = parse(arguments).err().unwrap();
            assert!(error.starts_with(want), "got {error:?}, want {want:?}");
        }
    }
}
