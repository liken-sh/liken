//! The capture server of a node.
//!
//! `display-api` sends it one request in JSON for each capture, over mutual TLS. The server takes
//! the frames from the compositor through the capture socket, has ffmpeg encode them, and sends the
//! result while it is made. It keeps no connection to the compositor and no ffmpeg while nobody
//! captures.

mod capture;
mod compositor;
mod conversion;
mod encoder;
mod encoding;
mod failure;
mod feed;
pub mod log;
mod metrics;
pub mod panics;
mod region;
mod request;
mod server;
pub mod settings;
mod slots;
mod tail;

use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper_util::rt::{TokioIo, TokioTimer};
use podtls::PodTls;
use server::Server;
use settings::Settings;
use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;
use tokio::net::TcpListener;

/// How long a client can take for the head of a request, and how long its connection can stay
/// without one. It is longer than the 30 seconds after which `display-api` closes an idle
/// connection, so the server never closes one that the next request is on.
const IDLE: Duration = Duration::from_secs(120);

/// Serves captures on one listener, and the metrics and probes on the other. It runs until the
/// caller drops it.
pub async fn serve(settings: Settings, captures: TcpListener, probes: Option<TcpListener>) {
    let (credentials, trust) = (&settings.credentials, &settings.trust);
    let tls = Arc::new(PodTls::new(credentials, trust, settings.caller.as_str()));
    let server = Server::new(settings);
    // The test of the GPU takes a moment, and the first capture is not to wait for it.
    tokio::spawn({
        let server = server.clone();
        async move { server.conversion.graph().await }
    });
    let metrics = {
        let (server, tls) = (server.clone(), tls.clone());
        let ready = move || panics::or_end(|| tls.has_leaf());
        let scrape = {
            let ready = ready.clone();
            move || {
                let (metrics, known) = (&server.metrics, server.conversion.known());
                panics::or_end(|| metrics.scrape(ready(), known, version()))
            }
        };
        async move {
            if let Some(probes) = probes {
                metricsport::serve(probes, scrape, ready).await;
            }
        }
    };
    let seen = {
        let server = server.clone();
        move |result: Result<&'static str, &podtls::Refused>| {
            server.metrics.shook_hands(result.ok())
        }
    };
    let captures = podtls::serve(captures, tls, seen, move |stream| {
        let server = server.clone();
        async move {
            let service = service_fn(move |request| {
                let answer = server.clone().answer(request);
                async move { Ok::<_, Infallible>(answer.await) }
            });
            let _ = http1::Builder::new()
                .timer(TokioTimer::new())
                .header_read_timeout(IDLE)
                .serve_connection(TokioIo::new(stream), service)
                .await;
        }
    });
    tokio::join!(captures, metrics);
}

/// The release, which the build of the image gives.
fn version() -> &'static str {
    option_env!("VERSION")
        .filter(|version| !version.is_empty())
        .unwrap_or("dev")
}
