//! `audio-capture`, the program of the capture pod of a node.

use audio_capture::{log, panics, serve, settings::Settings};
use std::process::ExitCode;
use tokio::net::TcpListener;
use tokio::runtime::Builder;
use tokio::signal::unix::{SignalKind, signal};

const USAGE: &str = "\
Usage: audio-capture

Serves the sound of this node's Sinks and Sources to audio-api, as WAV, FLAC, or Opus. It reads
its settings from the environment.

  CAPTURE_ADDRESS           the address of the taps, with mutual TLS (:9201)
  METRICS_ADDRESS           the address of the metrics and the probes (:9200)
  POD_NAMESPACE             the namespace of audio-api (liken-system)
  PIPEWIRE_RUNTIME_DIR      the directory with the socket of PipeWire
  CAPTURE_CREDENTIALS_FILE  the key and the certificate that the kubelet writes
  CAPTURE_TRUST_FILE        the CAs that the kubelet writes
  CAPTURE_TAPS              how many taps the node can run at the same time (4)
  CAPTURE_STDBUF            the library that makes an encoder write each byte at once
";

fn main() -> ExitCode {
    if std::env::args().nth(1).as_deref() == Some("--help") {
        print!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    panics::log_each();
    let result = Builder::new_current_thread()
        .enable_all()
        // A tap works with PipeWire in a thread of its own, which ends soon after the tap. So an
        // idle server has one thread.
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
            log::line(&format!("audio-capture: {error}"));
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
    let probes = listen(&settings.metrics).await?;
    log::line(&format!(
        "audio-capture: serving captures on {} and metrics on {}",
        settings.captures, settings.metrics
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
