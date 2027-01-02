//! Serves the operator's questions about an outbox, or about a list of stars.

use std::io;
use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr};
use std::path::PathBuf;
use std::process::ExitCode;

use frames::log;
use frames::outbox::Outbox;
use frames::server::{self, Program};
use frames::solver::Solver;
use plate_solver_questions::client::Client;
use tokio::net::TcpListener;
use tokio::signal::unix::{SignalKind, signal};

const USAGE: &str = "usage: frames outbox --plate-solver SOCKET [--outbox DIRECTORY] [--port PORT]
       frames solver --plate-solver SOCKET [--port PORT]

frames outbox serves what is in an outbox and the stars of its frames over
HTTP, and deletes a centering frame.
frames solver serves where a list of stars points, and the star catalog.

  --plate-solver SOCKET  the path of plate-solver's socket
  --outbox DIRECTORY     where the outbox is mounted (default /outbox)
  --port PORT            the port to listen on (default 8080)";

type Error = Box<dyn std::error::Error>;

fn main() -> ExitCode {
    match run(std::env::args().skip(1)) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("frames: {error}");
            ExitCode::FAILURE
        }
    }
}

fn run(mut arguments: impl Iterator<Item = String>) -> Result<(), Error> {
    let mode = arguments.next().unwrap_or_default();
    let mut socket = None;
    let mut outbox = None;
    let mut port = 8080;
    if mode == "--help" {
        println!("{USAGE}");
        return Ok(());
    }
    if !matches!(mode.as_str(), "outbox" | "solver") {
        return Err(format!("{mode:?} is not outbox or solver\n{USAGE}").into());
    }
    while let Some(argument) = arguments.next() {
        let mut value = || {
            let value = arguments.next();
            value.ok_or_else(|| format!("{argument} needs a value"))
        };
        match argument.as_str() {
            "--plate-solver" => socket = Some(value()?),
            "--outbox" if mode == "outbox" => outbox = Some(value()?),
            "--port" => port = value()?.parse()?,
            other => return Err(format!("unknown argument {other:?}\n{USAGE}").into()),
        }
    }
    let plate_solver = Client::new(socket.ok_or("--plate-solver is missing")?);
    let log = log::to_standard_error();
    let program = match mode.as_str() {
        "solver" => Program::Solver(Solver::new(plate_solver, log)),
        _ => {
            let directory = PathBuf::from(outbox.as_deref().unwrap_or("/outbox"));
            Program::Outbox(Outbox::new(directory, plate_solver, log))
        }
    };
    until_stopped(port, program)
}

/// Serves until SIGTERM, which the kubelet sends, or SIGINT. The connections
/// close at once then, and the operator sends its request again.
fn until_stopped(port: u16, program: Program) -> Result<(), Error> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?;
    runtime.block_on(async {
        // The program is the first process of its container, and the kernel
        // drops a SIGTERM for that one until it has a handler.
        let mut terminate = signal(SignalKind::terminate())?;
        let mut interrupt = signal(SignalKind::interrupt())?;
        let listener = listen(port).await?;
        eprintln!(
            "frames: listening on port {}",
            listener.local_addr()?.port()
        );
        tokio::select! {
            () = server::serve(listener, program) => {}
            _ = terminate.recv() => {}
            _ = interrupt.recv() => {}
        }
        Ok(())
    })
}

/// Listens on every address, of IPv6 too when the machine has it.
async fn listen(port: u16) -> io::Result<TcpListener> {
    let any = [
        SocketAddr::from((Ipv6Addr::UNSPECIFIED, port)),
        SocketAddr::from((Ipv4Addr::UNSPECIFIED, port)),
    ];
    let listener = TcpListener::bind(&any[..]).await;
    listener.map_err(|error| io::Error::new(error.kind(), format!("port {port}: {error}")))
}
