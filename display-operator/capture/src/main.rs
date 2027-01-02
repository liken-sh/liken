//! `display-capture`, the program of the capture pod of a node.

use display_capture::{log, panics, serve, settings::Settings};
use std::process::ExitCode;
use tokio::net::TcpListener;
use tokio::runtime::Builder;
use tokio::signal::unix::{SignalKind, signal};

const USAGE: &str = "\
Usage: display-capture

Serves the screens of this node to display-api: one frame, a clip, or a stream. It reads its
settings from the environment.

  CAPTURE_ADDR         the address of the captures, with mutual TLS (:9201)
  METRICS_ADDR         the address of the metrics and the probes, or nothing for none (:9200)
  POD_NAMESPACE        the namespace of display-api (liken-system)
  CAPTURE_SOCKET       the compositor's capture socket
  CAPTURE_CREDENTIALS  the key and the certificate that the kubelet writes
  CAPTURE_TRUST        the CAs that the kubelet writes
  CAPTURE_PER_OUTPUT   how many captures one output can have at the same time (1)
  CAPTURE_CONVERSION   vaapi or software, in place of a test of the GPU
  CAPTURE_FFMPEG       the program that encodes (/usr/bin/ffmpeg)
";

fn main() -> ExitCode {
    if std::env::args().nth(1).as_deref() == Some("--help") {
        print!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    panics::log_each();
    let result = Builder::new_current_thread()
        .enable_all()
        // A capture works with the compositor in a thread of its own, which ends soon after
        // the capture. So an idle server has one thread.
        .thread_keep_alive(std::time::Duration::from_secs(1))
        .build()
        .map_err(|error| format!("starting the runtime: {error}"))
        .and_then(|runtime| {
            let result = panics::or_end(|| runtime.block_on(run()));
            runtime.shutdown_background();
            result
        });
    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            log::line(&format!("display-capture: {error}"));
            ExitCode::FAILURE
        }
    }
}

async fn run() -> Result<(), String> {
    // The kernel drops a signal to the first process of a container when the process has no
    // handler for it, so the handlers come first.
    let mut terminate = signal(SignalKind::terminate()).map_err(|error| error.to_string())?;
    let mut interrupt = signal(SignalKind::interrupt()).map_err(|error| error.to_string())?;
    let settings = Settings::read(|name| std::env::var(name).ok());
    let captures = listen(&settings.captures).await?;
    let probes = match &settings.metrics {
        Some(address) => Some(listen(address).await?),
        None => None,
    };
    log::line(&format!(
        "display-capture: serving captures on {} through {}",
        settings.captures,
        settings.socket.display()
    ));
    tokio::select! {
        () = serve(settings, captures, probes) => Ok(()),
        _ = terminate.recv() => Ok(()),
        _ = interrupt.recv() => Ok(()),
    }
}

/// Listens on an address such as `:9201`, which stands for each address of the pod. A machine
/// without IPv6 has only the addresses of IPv4.
async fn listen(address: &str) -> Result<TcpListener, String> {
    let bound = match address.strip_prefix(':') {
        None => TcpListener::bind(address).await,
        Some(port) => match TcpListener::bind(format!("[::]:{port}")).await {
            Ok(listener) => Ok(listener),
            Err(_) => TcpListener::bind(format!("0.0.0.0:{port}")).await,
        },
    };
    bound.map_err(|error| format!("listening on {address}: {error}"))
}
