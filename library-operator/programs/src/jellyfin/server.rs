//! The server that Jellyfin posts its events to, and that the kubelet asks whether the role is well.

use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;

use http_body_util::{BodyExt, Full, Limited};
use hyper::body::{Bytes, Incoming};
use hyper::header::{ALLOW, CONTENT_TYPE, HeaderValue, X_CONTENT_TYPE_OPTIONS};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Method, Request, Response, StatusCode};
use hyper_util::rt::{TokioIo, TokioTimer};
use hyper_util::server::graceful::{GracefulConnection, GracefulShutdown};
use tokio::io::{AsyncRead, AsyncWrite};
use tokio::net::TcpListener;

use super::head_limit::HeadLimit;
use super::webhook::{Answer, Webhook};
use crate::log::Log;

/// The largest event, in bytes.
const LARGEST_EVENT: usize = 1 << 20;

/// How long a client can take to send the head of a request, and how long a stop waits for the
/// answers in progress.
const LONGEST: Duration = Duration::from_secs(10);

/// How long a connection stays open between two requests. Jellyfin posts the progress of a film
/// every 10 seconds, and a connection that the server closes at that moment loses the event.
const IDLE: Duration = Duration::from_secs(120);

/// Serves every connection until `stop` ends, and then finishes the answers in progress.
pub async fn serve(
    webhook: Arc<Webhook>,
    log: Log,
    listener: TcpListener,
    stop: impl Future<Output = ()>,
) {
    let connections = GracefulShutdown::new();
    tokio::pin!(stop);
    loop {
        tokio::select! {
            accepted = listener.accept() => match accepted {
                Ok((stream, _)) => {
                    let connection = connections.watch(connection(stream, Arc::clone(&webhook)));
                    // An error here is a client that went away.
                    tokio::spawn(async move { drop(connection.await) });
                }
                Err(error) => {
                    // The process has no more files. The open connections can end during the pause.
                    log.line(&format!("accepting a connection of the webhook: {error}"));
                    tokio::time::sleep(Duration::from_millis(100)).await;
                }
            },
            () = &mut stop => break,
        }
    }
    drop(listener);
    if tokio::time::timeout(LONGEST, connections.shutdown())
        .await
        .is_err()
    {
        log.line(
            "shutting the webhook server down: an answer was still in progress after 10 seconds",
        );
    }
}

/// Answers the requests of one client, one after the other.
pub fn connection<S>(
    stream: S,
    webhook: Arc<Webhook>,
) -> impl GracefulConnection<Error = hyper::Error> + Send + 'static
where
    S: AsyncRead + AsyncWrite + Send + Unpin + 'static,
{
    let (read, write) = tokio::io::split(stream);
    let (read, progress) = HeadLimit::new(read, LONGEST);
    let service = service_fn(move |request| {
        let (webhook, progress) = (Arc::clone(&webhook), progress.clone());
        async move { Ok::<_, Infallible>(progress.answering(answer(webhook, request)).await) }
    });
    http1::Builder::new()
        .timer(TokioTimer::new())
        .header_read_timeout(IDLE)
        .serve_connection(TokioIo::new(tokio::io::join(read, write)), service)
}

async fn answer(webhook: Arc<Webhook>, request: Request<Incoming>) -> Response<Full<Bytes>> {
    match (request.uri().path(), request.method()) {
        ("/webhook", &Method::POST) => status(match received(webhook, request).await {
            Answer::Taken => StatusCode::NO_CONTENT,
            Answer::Dropped => StatusCode::OK,
            Answer::Unreadable => StatusCode::BAD_REQUEST,
            Answer::Busy => StatusCode::SERVICE_UNAVAILABLE,
        }),
        ("/webhook", _) => not_allowed("POST"),
        ("/healthz", &Method::GET | &Method::HEAD) => status(StatusCode::OK),
        ("/healthz", _) => not_allowed("GET, HEAD"),
        _ => text(StatusCode::NOT_FOUND, "404 page not found\n"),
    }
}

async fn received(webhook: Arc<Webhook>, request: Request<Incoming>) -> Answer {
    let event = match Limited::new(request.into_body(), LARGEST_EVENT)
        .collect()
        .await
    {
        Ok(body) => body.to_bytes(),
        Err(error) => return webhook.unreadable(&error.to_string()),
    };
    // The event can wait for an answer of Jellyfin and for the broker, so it has a thread.
    let answer = tokio::task::spawn_blocking(move || webhook.receive(&event)).await;
    answer.unwrap_or(Answer::Busy)
}

fn status(status: StatusCode) -> Response<Full<Bytes>> {
    let mut response = Response::new(Full::default());
    *response.status_mut() = status;
    response
}

fn text(code: StatusCode, text: &'static str) -> Response<Full<Bytes>> {
    let mut response = status(code);
    *response.body_mut() = Full::from(text);
    let plain = HeaderValue::from_static("text/plain; charset=utf-8");
    response.headers_mut().insert(CONTENT_TYPE, plain);
    response
        .headers_mut()
        .insert(X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff"));
    response
}

fn not_allowed(methods: &'static str) -> Response<Full<Bytes>> {
    let mut response = text(StatusCode::METHOD_NOT_ALLOWED, "Method Not Allowed\n");
    response
        .headers_mut()
        .insert(ALLOW, HeaderValue::from_static(methods));
    response
}
