//! The questions over HTTP. A question is a `POST` of its JSON to the
//! path with its name, and `GET /ready` says what the server answers from.

use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;

use http_body_util::{BodyExt, Full, Limited};
use hyper::body::{Bytes, Incoming};
use hyper::header::{ALLOW, CONTENT_TYPE, HeaderValue};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Method, Request, Response, StatusCode};
use hyper_util::rt::{TokioIo, TokioTimer};
use hyper_util::server::graceful::GracefulShutdown;
use serde::Serialize;
use tokio::net::UnixListener;

use crate::catalog::Description;
use crate::failure::{Failure, short};
use crate::worker::{QUESTIONS, Workers};

/// The largest question, in bytes. The longest list of stars fits with
/// the digits that an answer to `stars` has.
const LARGEST_QUESTION: usize = 1 << 20;

/// How long a client can take to send a question, first its head and then
/// its body. A question comes over a Unix socket from the same machine, so
/// this is long. It is shorter than [`LONGEST_STOP`], so a client that sent
/// half of a question doesn't hold up a stop.
const LONGEST_READ: Duration = Duration::from_secs(5);

/// How long a stop waits for the answers in progress. The kubelet kills a
/// container 30 seconds after it asks it to stop.
const LONGEST_STOP: Duration = Duration::from_secs(10);

/// What the server answers with.
pub struct Server {
    /// Whether the server has a directory of frames.
    pub frames: bool,
    pub catalog: Option<Description>,
    pub workers: Workers,
}

/// The answer to `GET /ready`.
#[derive(Serialize)]
pub struct Ready<'a> {
    pub frames: bool,
    /// Null without a catalog.
    pub catalog: &'a Option<Description>,
}

/// Serves every connection to the listener until `stop` ends, and then
/// finishes the answers in progress.
pub async fn serve(server: Arc<Server>, listener: UnixListener, stop: impl Future<Output = ()>) {
    let connections = GracefulShutdown::new();
    tokio::pin!(stop);
    loop {
        tokio::select! {
            accepted = listener.accept() => match accepted {
                Ok((stream, _)) => {
                    let server = Arc::clone(&server);
                    let service = service_fn(move |request| {
                        let server = Arc::clone(&server);
                        async move { Ok::<_, Infallible>(answer(&server, request).await) }
                    });
                    let connection = http1::Builder::new()
                        .timer(TokioTimer::new())
                        .header_read_timeout(LONGEST_READ)
                        .serve_connection(TokioIo::new(stream), service);
                    let connection = connections.watch(connection);
                    // An error here is a client that went away. hyper sees the
                    // end of its connection while the answer is in progress, and
                    // drops the future of the answer, which kills its process.
                    tokio::spawn(async move { let _ = connection.await; });
                }
                Err(error) => {
                    // The process is out of file descriptors, or of memory.
                    // The pause gives the open connections time to end.
                    eprintln!("plate-solver: accepting a connection: {error}");
                    tokio::time::sleep(Duration::from_millis(100)).await;
                }
            },
            () = &mut stop => break,
        }
    }
    drop(listener);
    if tokio::time::timeout(LONGEST_STOP, connections.shutdown())
        .await
        .is_err()
    {
        eprintln!("plate-solver: stopped with an answer still in progress after {LONGEST_STOP:?}");
    }
}

async fn answer(server: &Server, request: Request<Incoming>) -> Response<Full<Bytes>> {
    let name = request.uri().path().trim_start_matches('/').to_string();
    let method = if name == "ready" {
        Method::GET
    } else {
        Method::POST
    };
    if request.method() != method {
        let error = format!(
            "/{} takes {method}, and this was a {}",
            short(&name),
            short(request.method().as_str())
        );
        let mut refused = line(StatusCode::METHOD_NOT_ALLOWED, &error);
        let allow = HeaderValue::from_str(method.as_str());
        refused
            .headers_mut()
            .extend(allow.map(|method| (ALLOW, method)));
        return refused;
    }
    if name == "ready" {
        let (frames, catalog) = (server.frames, &server.catalog);
        return json(&Ready { frames, catalog });
    }
    if !QUESTIONS.contains(&name.as_str()) {
        return line(StatusCode::NOT_FOUND, "there is no such question");
    }
    let body = Limited::new(request.into_body(), LARGEST_QUESTION).collect();
    let question = match tokio::time::timeout(LONGEST_READ, body).await {
        Ok(Ok(body)) => body.to_bytes(),
        Err(_) => {
            let error = format!("the question did not end within {LONGEST_READ:?}");
            return line(StatusCode::REQUEST_TIMEOUT, &error);
        }
        Ok(Err(error)) => {
            let error = format!("reading a question of at most {LARGEST_QUESTION} bytes: {error}");
            return line(StatusCode::PAYLOAD_TOO_LARGE, &error);
        }
    };
    match server.workers.answer(&name, &question).await {
        Ok(answer) => json(&answer),
        Err(error @ Failure::Refused(_)) => line(StatusCode::BAD_REQUEST, &error.to_string()),
        Err(error @ Failure::Unfinished(_)) => line(StatusCode::CONFLICT, &error.to_string()),
        Err(error) => {
            eprintln!("plate-solver: answering /{name}: {error}");
            let status = match error {
                Failure::TimedOut(_) => StatusCode::GATEWAY_TIMEOUT,
                _ => StatusCode::INTERNAL_SERVER_ERROR,
            };
            line(status, &error.to_string())
        }
    }
}

fn json(answer: &impl Serialize) -> Response<Full<Bytes>> {
    match serde_json::to_string(answer) {
        Ok(text) => {
            let json = HeaderValue::from_static("application/json");
            respond(StatusCode::OK, json, text)
        }
        Err(error) => line(StatusCode::INTERNAL_SERVER_ERROR, &error.to_string()),
    }
}

/// A response of one line of text.
fn line(status: StatusCode, text: &str) -> Response<Full<Bytes>> {
    let plain = HeaderValue::from_static("text/plain; charset=utf-8");
    respond(status, plain, format!("{}\n", text.replace('\n', " ")))
}

fn respond(status: StatusCode, content: HeaderValue, body: String) -> Response<Full<Bytes>> {
    let mut response = Response::new(Full::new(body.into()));
    *response.status_mut() = status;
    response.headers_mut().insert(CONTENT_TYPE, content);
    response
}
