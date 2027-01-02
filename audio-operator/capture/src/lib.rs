//! The capture server of a node.
//!
//! `audio-api` sends it one request in JSON for each tap, over mutual TLS. The server records the
//! Sink or the Source from PipeWire, has flac or opusenc encode the sound, and sends the result
//! while it is made. It keeps no connection to PipeWire and no encoder while nobody listens.

mod encoder;
mod failure;
mod graph;
pub mod log;
mod metrics;
pub mod panics;
pub mod pipewire;
mod recorder;
mod request;
mod samples;
mod server;
pub mod settings;
mod tap;
mod wav;

use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper_util::rt::{TokioIo, TokioTimer};
use metrics::Cause;
use pipewire::PipeWire;
use podtls::PodTls;
use server::Server;
use settings::Settings;
use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;
use tokio::net::TcpListener;

/// How long a client can take for the head of a request, and how long its connection can stay
/// without one. It is longer than the 60 seconds after which `audio-api` closes an idle
/// connection, so the server never closes one that the next request is on.
const IDLE: Duration = Duration::from_secs(120);

/// Serves taps on one listener, and the metrics and probes on the other. It runs until the caller
/// drops it.
pub async fn serve(settings: Settings, captures: TcpListener, probes: TcpListener) {
    let (credentials, trust) = (&settings.credentials, &settings.trust);
    let tls = Arc::new(PodTls::new(credentials, trust, settings.caller.as_str()));
    let server = Server::new(settings, PipeWire);
    let ready = {
        let tls = tls.clone();
        move || panics::or_end(|| tls.has_leaf())
    };
    let scrape = {
        let (server, ready) = (server.clone(), ready.clone());
        move || panics::or_end(|| server.metrics.scrape(ready(), version()))
    };
    let metrics = metricsport::serve(probes, scrape, ready.clone());
    let seen = {
        let server = server.clone();
        move |result: Result<&'static str, &podtls::Refused>| {
            server.metrics.shook_hands(result.ok());
            if result.is_err() && !ready() {
                server.metrics.failed(Cause::Certificate);
            }
        }
    };
    let taps = podtls::serve(captures, tls, seen, move |stream| {
        let server = server.clone();
        async move {
            let service = service_fn(move |request| {
                let answer = server.clone().answer(request);
                async move { Ok::<_, Infallible>(answer.await) }
            });
            let _ = http1::Builder::new()
                // Without a limit, 400 KB of a slow client wait here too.
                .max_buf_size(2 * samples::PIECE)
                .timer(TokioTimer::new())
                .header_read_timeout(IDLE)
                .serve_connection(TokioIo::new(stream), service)
                .await;
        }
    });
    tokio::join!(taps, metrics);
}

/// The release, which the build of the image gives.
fn version() -> &'static str {
    option_env!("VERSION")
        .filter(|version| !version.is_empty())
        .unwrap_or("dev")
}
