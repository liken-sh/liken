//! Serves the questions on a Unix socket, answers one, or asks a server
//! that runs whether it is ready.

use std::path::PathBuf;
use std::process::ExitCode;
use std::sync::Arc;
use std::time::Duration;

use plate_solver::server::{self, Server};
use plate_solver::worker::{self, QUESTIONS, Sources, Workers};
use plate_solver::{catalog, socket};
use plate_solver_questions::ready;
use tokio::signal::unix::{SignalKind, signal};

const USAGE: &str = "usage: plate-solver [ready] [--socket PATH] [--frames DIRECTORY]
                    [--catalog FILE] [--limit SECONDS]
       plate-solver answer stars --frames DIRECTORY
       plate-solver answer solve --catalog FILE

plate-solver finds the stars of a frame, and where a list of stars
points, over HTTP on a Unix socket.
plate-solver ready exits with 0 when the server on the socket is ready.
plate-solver answer reads one question from standard input.

  --socket PATH       the path of the socket
                      (default /run/plate-solver/plate-solver.sock)
  --frames DIRECTORY  the directory of the frames, for the question stars
  --catalog FILE      the star catalog, for the question solve
  --limit SECONDS     the longest time for one answer (default 60)
  --server PID        end with this parent process. The server gives it to
                      the process of a question";

type Error = Box<dyn std::error::Error>;

fn main() -> ExitCode {
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("plate-solver: {error}");
            ExitCode::FAILURE
        }
    }
}

struct Arguments {
    socket: PathBuf,
    sources: Sources,
    limit: Duration,
}

fn run() -> Result<(), Error> {
    let mut given = Arguments {
        socket: PathBuf::from("/run/plate-solver/plate-solver.sock"),
        sources: Sources::default(),
        limit: Duration::from_secs(60),
    };
    let mut ready = false;
    let mut question = None;
    let mut parent = None;
    let mut arguments = std::env::args().skip(1);
    while let Some(argument) = arguments.next() {
        let mut value = |what| {
            let value = arguments.next();
            value.ok_or_else(|| format!("{argument} needs {what}"))
        };
        match argument.as_str() {
            "ready" => ready = true,
            "answer" => question = Some(value("a question")?),
            "--socket" => given.socket = value("a path")?.into(),
            "--frames" => given.sources.frames = Some(value("a directory")?.into()),
            "--catalog" => given.sources.catalog = Some(value("a file")?.into()),
            "--server" => parent = Some(value("a process ID")?.parse()?),
            "--limit" => given.limit = seconds(&value("a number of seconds")?)?,
            "--help" => {
                println!("{USAGE}");
                return Ok(());
            }
            other => return Err(format!("unknown argument {other:?}\n{USAGE}").into()),
        }
    }
    if ready {
        let path = &given.socket;
        return Ok(socket::ready(path).map_err(|error| format!("{}: {error}", path.display()))?);
    }
    match question {
        None => serve(given),
        Some(name) if QUESTIONS.contains(&name.as_str()) => {
            Ok(worker::run(&given.sources, &name, parent)?)
        }
        Some(name) => Err(format!("there is no question {name:?}").into()),
    }
}

fn seconds(text: &str) -> Result<Duration, Error> {
    match text.parse() {
        Ok(seconds) if seconds > 0 => Ok(Duration::from_secs(seconds)),
        _ => Err(format!("--limit {text:?} is not a whole number of seconds above 0").into()),
    }
}

fn serve(given: Arguments) -> Result<(), Error> {
    // Opening the catalog here makes a wrong path end the server at once,
    // and not at the first solve.
    let catalog = match &given.sources.catalog {
        Some(path) => Some(catalog::describe(
            &catalog::open(path).map_err(|e| e.to_string())?,
        )),
        None => None,
    };
    let path = given.socket;
    let listener = socket::listen(&path).map_err(|error| format!("{}: {error}", path.display()))?;
    eprintln!("plate-solver: listening on {}", path.display());
    let server = Server {
        ready: ready::Answer {
            frames: given.sources.frames.is_some(),
            catalog,
        },
        workers: Workers::new(given.sources, given.limit),
    };
    // The socket stays when the server ends. By then the next server can
    // have a socket at the same path, and this one would remove that.
    until_stopped(server, listener)
}

/// Serves until SIGTERM, which the kubelet sends, or SIGINT.
fn until_stopped(server: Server, listener: std::os::unix::net::UnixListener) -> Result<(), Error> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?;
    runtime.block_on(async {
        let listener = tokio::net::UnixListener::from_std(listener)?;
        let mut terminate = signal(SignalKind::terminate())?;
        let mut interrupt = signal(SignalKind::interrupt())?;
        let stop = async {
            tokio::select! {
                _ = terminate.recv() => {}
                _ = interrupt.recv() => {}
            }
        };
        server::serve(Arc::new(server), listener, stop).await;
        Ok(())
    })
}
