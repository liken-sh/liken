//! The programs of a studio that talk to the Kubernetes API, one for each first argument.

use std::io::Write;
use std::process::ExitCode;
use std::sync::Arc;
use studio_control::cluster::InCluster;
use studio_control::control::{self, Connections, Served};
use studio_control::feeds::{http, meters};
use studio_control::follow_clock::{self, Program, Socket};
use studio_control::keyboard;
use studio_control::now::Clock;
use studio_control::panics;
use studio_control::requests::PRESS_TIME;
use tokio::net::TcpListener;
use tokio::runtime::Builder;
use tokio::signal::unix::{Signal, SignalKind, signal};

/// The port of `GET /state`. The operator reads it.
const STATE_PORT: u16 = 8080;

/// Where the other container of the pod gets what it draws.
const SCREEN_ADDRESS: &str = "127.0.0.1:8081";

const USAGE: &str = "\
Usage: studio-control follow-clock
       studio-control control

follow-clock  Tells the conductor of a MidiClock what its Recorder says. It needs
              RECORDER_NAME and POD_NAMESPACE.
control       Reads the keyboard and the cluster for the screen of a Recorder, and serves
              what the screen draws. It needs the same two.
";

/// Writes a line to the log. A session goes on without a log, and `eprintln!` would panic when
/// nobody reads it any more.
fn say(line: &str) {
    let _ = writeln!(std::io::stderr(), "{line}");
}

fn main() -> ExitCode {
    panics::end_the_process();
    let runtime = match Builder::new_current_thread().enable_all().build() {
        Ok(runtime) => runtime,
        Err(error) => {
            say(&format!("studio-control: starting the runtime: {error}"));
            return ExitCode::FAILURE;
        }
    };
    let code = runtime.block_on(answer());
    // The kernel can still be opening a keyboard, and nobody needs it any more.
    runtime.shutdown_background();
    code
}

async fn answer() -> ExitCode {
    let arguments: Vec<_> = std::env::args().skip(1).collect();
    let arguments: Vec<_> = arguments.iter().map(String::as_str).collect();
    let result = match arguments[..] {
        ["follow-clock"] => follow_clock().await,
        ["control"] => control().await,
        ["--help"] => {
            print!("{USAGE}");
            Ok(())
        }
        _ => {
            say(USAGE.trim_end());
            return ExitCode::from(2);
        }
    };
    if let Err(error) = result {
        say(&format!("studio-control: {error}"));
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}

/// Returns what the operator put into the environment of the pod.
fn recorder() -> Result<(String, String), String> {
    let read = |name| std::env::var(name).unwrap_or_default();
    let (recorder, namespace) = (read("RECORDER_NAME"), read("POD_NAMESPACE"));
    if recorder.is_empty() || namespace.is_empty() {
        return Err("RECORDER_NAME and POD_NAMESPACE must be set".to_string());
    }
    Ok((namespace, recorder))
}

/// The signals of the kubelet and of a person who ask for the end.
fn signals() -> std::io::Result<(Signal, Signal)> {
    Ok((
        signal(SignalKind::terminate())?,
        signal(SignalKind::interrupt())?,
    ))
}

/// Ends when one of them comes.
async fn any((mut terminate, mut interrupt): (Signal, Signal)) {
    tokio::select! {
        _ = terminate.recv() => {}
        _ = interrupt.recv() => {}
    }
}

/// Listens on every address. A machine without IPv6 has only the second one.
async fn listen() -> std::io::Result<TcpListener> {
    match TcpListener::bind(("::", STATE_PORT)).await {
        Ok(listener) => Ok(listener),
        Err(_) => TcpListener::bind(("0.0.0.0", STATE_PORT)).await,
    }
}

async fn follow_clock() -> Result<(), String> {
    let (namespace, name) = recorder()?;
    let cluster = InCluster::from_environment()
        .and_then(|pod| pod.connect())
        .map_err(|error| format!("building the watch client: {error}"))?;
    let listener = listen()
        .await
        .map_err(|error| format!("listening for the operator: {error}"))?;
    let signals = signals().map_err(|error| format!("waiting for the end: {error}"))?;
    let program = Arc::new(Program::new(jiff::Timestamp::now, |line| {
        say(&format!("studio-control follow-clock: {line}"));
    }));
    tokio::select! {
        error = follow_clock::run(program, Socket, &cluster, (&namespace, &name), listener) => {
            Err(format!("serving the state of the clock: {error}"))
        }
        () = any(signals) => Ok(()),
    }
}

async fn control() -> Result<(), String> {
    let (namespace, name) = recorder()?;
    let cluster = InCluster::from_environment()
        .and_then(|pod| pod.connect())
        .map_err(|error| format!("building the API client: {error}"))?;
    let screen = TcpListener::bind(SCREEN_ADDRESS)
        .await
        .map_err(|error| format!("listening for the screen: {error}"))?;
    let programs = http::Client::new(http::tcp());
    let served = Arc::new(Served::new(programs.clone()));
    let with = Connections {
        cluster: cluster.limited(PRESS_TIME),
        programs,
        mixers: meters::udp(),
        keyboard: Arc::new(|| Box::pin(keyboard::open())),
        clock: Clock::of_the_wall(),
        log: Arc::new(|line| say(&format!("studio-control control: {line}"))),
    };
    // Without the signals nothing could end the program in order.
    let signals = signals().map_err(|error| format!("waiting for the end: {error}"))?;
    let server = Arc::clone(&served).answer(screen);
    tokio::select! {
        error = server => Err(format!("serving the screen: {error}")),
        () = control::run(with, (&namespace, &name), served, any(signals)) => Ok(()),
    }
}
