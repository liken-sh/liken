//! Serves the sky on a Unix socket, or asks a server that runs whether it
//! is ready.

use std::path::PathBuf;
use std::process::ExitCode;
use std::sync::Arc;

use sky::orientation::Orientation;
use sky::sky::Sky;
use sky::{server, socket};
use tokio::signal::unix::{SignalKind, signal};

const USAGE: &str = "usage: sky [ready] [--socket PATH]

sky answers questions about the sky over HTTP on a Unix socket.
sky ready exits with 0 when the server on the socket is ready.

  --socket PATH  the path of the socket (default /run/sky/sky.sock)";

type Error = Box<dyn std::error::Error>;

fn main() -> ExitCode {
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("sky: {error}");
            ExitCode::FAILURE
        }
    }
}

fn run() -> Result<(), Error> {
    let mut path = PathBuf::from("/run/sky/sky.sock");
    let mut ready = false;
    let mut arguments = std::env::args().skip(1);
    while let Some(argument) = arguments.next() {
        match argument.as_str() {
            "ready" => ready = true,
            "--socket" => path = arguments.next().ok_or("--socket needs a path")?.into(),
            "--help" => {
                println!("{USAGE}");
                return Ok(());
            }
            other => return Err(format!("unknown argument {other:?}\n{USAGE}").into()),
        }
    }
    let at = |error| format!("{}: {error}", path.display());
    if ready {
        return Ok(socket::ready(&path).map_err(at)?);
    }
    // Loads the table before the socket exists, so a server that accepts a
    // connection can answer it.
    let earth = Orientation::bundled().map_err(|error| error.to_string())?;
    let end = earth.end();
    let listener = socket::listen(&path).map_err(at)?;
    eprintln!(
        "sky: listening on {}, with the Earth's orientation until {end}",
        path.display()
    );
    // The socket stays when the server ends. By then the next server can
    // have a socket at the same path, and this one would remove that.
    serve(Sky::new(earth), listener)
}

/// The fewest questions that the server computes at once. With one thread
/// for one CPU, a `rise` of a thousand targets would hold up every quick
/// question. With more threads, the kernel divides the CPU among them.
const FEWEST_THREADS: usize = 4;

/// Serves until SIGTERM, which the kubelet sends, or SIGINT.
///
/// One thread serves the connections, and tokio's blocking threads compute
/// the answers. There is one of those for each CPU, and at least
/// [`FEWEST_THREADS`], so a burst of questions waits and doesn't slow every
/// answer down.
fn serve(sky: Sky, listener: std::os::unix::net::UnixListener) -> Result<(), Error> {
    let cpus = std::thread::available_parallelism()?.get();
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .max_blocking_threads(cpus.max(FEWEST_THREADS))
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
        server::serve(Arc::new(sky), listener, stop).await;
        Ok(())
    })
}
