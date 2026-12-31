//! The programs of a studio that talk to the Kubernetes API, one for each first argument.

use std::process::ExitCode;
use std::sync::Arc;
use studio_control::cluster::InCluster;
use studio_control::follow_clock::{self, Program, Socket};
use tokio::net::TcpListener;
use tokio::signal::unix::{SignalKind, signal};

/// The port of `GET /state`. The operator reads it.
const STATE_PORT: u16 = 8080;

const USAGE: &str = "\
Usage: studio-control follow-clock

follow-clock  Tells the conductor of a MidiClock what its Recorder says. It needs
              RECORDER_NAME and POD_NAMESPACE.
";

#[tokio::main(flavor = "current_thread")]
async fn main() -> ExitCode {
    let arguments: Vec<_> = std::env::args().skip(1).collect();
    let arguments: Vec<_> = arguments.iter().map(String::as_str).collect();
    let result = match arguments[..] {
        ["follow-clock"] => follow_clock().await,
        ["--help"] => {
            print!("{USAGE}");
            Ok(())
        }
        _ => {
            eprint!("{USAGE}");
            return ExitCode::from(2);
        }
    };
    if let Err(error) = result {
        eprintln!("studio-control: {error}");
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

/// Ends when the kubelet or a person asks for it.
async fn asked_to_end() -> std::io::Result<()> {
    let mut terminate = signal(SignalKind::terminate())?;
    let mut interrupt = signal(SignalKind::interrupt())?;
    tokio::select! {
        _ = terminate.recv() => {}
        _ = interrupt.recv() => {}
    }
    Ok(())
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
    let program = Arc::new(Program::new(jiff::Timestamp::now, |line| {
        eprintln!("studio-control follow-clock: {line}");
    }));
    tokio::select! {
        () = follow_clock::run(program, Socket, &cluster, (&namespace, &name), listener) => Ok(()),
        ended = asked_to_end() => ended.map_err(|error| format!("waiting for the end: {error}")),
    }
}
