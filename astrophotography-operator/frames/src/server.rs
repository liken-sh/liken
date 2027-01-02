//! Serves the operator's requests over HTTP, and the kubelet's probes.
//!
//! A request that fails gets a status other than 2xx and a line of text that
//! gives the reason. 503 means that plate-solver gave no answer, or that the
//! frame isn't complete yet, so the same request can succeed later. The
//! operator sends it again after a 503, and after no other status.

use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;

use http_body_util::{BodyExt, Full, Limited};
use hyper::body::{Bytes, Incoming};
use hyper::header::{CONTENT_TYPE, HeaderValue, X_CONTENT_TYPE_OPTIONS};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Method, Request, Response, StatusCode};
use hyper_util::rt::{TokioIo, TokioTimer};
use plate_solver_questions::client::Failure;
use serde::Serialize;
use serde::de::DeserializeOwned;
use tokio::net::TcpListener;

use crate::outbox::Outbox;
use crate::solver::Solver;

/// How long a connection can wait for a request. The operator closes a
/// connection that it doesn't use after 90 seconds. This is longer, so the
/// operator never sends a request on a connection that the server just closed.
const LONGEST_WAIT: Duration = Duration::from_secs(120);

/// What a pod answers.
pub enum Program {
    Outbox(Outbox),
    Solver(Solver),
}

pub type Answer = Response<Full<Bytes>>;

/// A request that gets no answer: its status, and the line that says why.
#[derive(Debug)]
pub struct Refused(pub StatusCode, pub String);

impl From<Failure> for Refused {
    fn from(failure: Failure) -> Self {
        let status = match failure {
            Failure::NoAnswer { .. } => StatusCode::SERVICE_UNAVAILABLE,
            Failure::Refused { .. } => StatusCode::BAD_REQUEST,
        };
        Self(status, failure.to_string())
    }
}

/// Serves every connection to the listener, for as long as the program runs.
pub async fn serve(listener: TcpListener, program: Program) {
    let program = Arc::new(program);
    loop {
        let stream = match listener.accept().await {
            Ok((stream, _)) => stream,
            Err(error) => {
                // The process is out of file descriptors, or of memory. The
                // pause gives the open connections time to end.
                eprintln!("frames: accepting a connection: {error}");
                tokio::time::sleep(Duration::from_millis(100)).await;
                continue;
            }
        };
        // An answer is one write, and waits for nothing. A connection on which
        // this fails still works.
        let _ = stream.set_nodelay(true);
        let program = Arc::clone(&program);
        let service = service_fn(move |request| {
            let program = Arc::clone(&program);
            async move { Ok::<_, Infallible>(answer(&program, request).await) }
        });
        let connection = http1::Builder::new()
            .timer(TokioTimer::new())
            .header_read_timeout(LONGEST_WAIT)
            .serve_connection(TokioIo::new(stream), service);
        // An error is a client that went away. hyper then drops the future of
        // its answer, which ends its question to plate-solver too.
        tokio::spawn(async move {
            let _ = connection.await;
        });
    }
}

async fn answer(program: &Program, request: Request<Incoming>) -> Answer {
    let Some(path) = decoded(request.uri().path()) else {
        let error = "the path has a % without two hexadecimal digits";
        return line(StatusCode::BAD_REQUEST, error);
    };
    let (head, body) = request.into_parts();
    let answer = match program {
        Program::Outbox(outbox) => outbox.answer(&head.method, &path, body).await,
        Program::Solver(solver) => solver.answer(&head.method, &path, body).await,
    };
    answer.unwrap_or_else(|Refused(status, why)| line(status, &why))
}

/// Reads the escapes of a path, such as `%2F`.
fn decoded(path: &str) -> Option<String> {
    let mut bytes = Vec::with_capacity(path.len());
    let mut rest = path.bytes();
    while let Some(byte) = rest.next() {
        if byte != b'%' {
            bytes.push(byte);
            continue;
        }
        let mut digit = || char::from(rest.next()?).to_digit(16);
        bytes.push((digit()? * 16 + digit()?) as u8);
    }
    Some(String::from_utf8_lossy(&bytes).into_owned())
}

/// Refuses a request for a path, or for a method that the path doesn't take.
pub fn unknown(method: &Method, path: &str, known: bool) -> Refused {
    if known {
        let why = format!("{method} is not allowed on {path}");
        return Refused(StatusCode::METHOD_NOT_ALLOWED, why);
    }
    Refused(StatusCode::NOT_FOUND, "404 page not found".into())
}

/// Reads the JSON of a request of at most `largest` bytes.
pub async fn read<T: DeserializeOwned>(body: Incoming, largest: usize) -> Result<T, Refused> {
    let refused = |error: &dyn std::fmt::Display| {
        let why = format!("reading the request: {error}");
        Refused(StatusCode::BAD_REQUEST, why)
    };
    let body = Limited::new(body, largest).collect().await;
    let body = body.map_err(|error| refused(&error))?.to_bytes();
    serde_json::from_slice(&body).map_err(|error| refused(&error))
}

pub fn json(answer: &impl Serialize) -> Result<Answer, Refused> {
    let text = serde_json::to_string(answer)
        .map_err(|error| Refused(StatusCode::INTERNAL_SERVER_ERROR, error.to_string()))?;
    let json = HeaderValue::from_static("application/json");
    Ok(respond(StatusCode::OK, json, text + "\n"))
}

pub fn no_content() -> Answer {
    let mut response = Response::new(Full::default());
    *response.status_mut() = StatusCode::NO_CONTENT;
    response
}

fn line(status: StatusCode, text: &str) -> Answer {
    let plain = HeaderValue::from_static("text/plain; charset=utf-8");
    let mut response = respond(status, plain, format!("{text}\n"));
    let headers = response.headers_mut();
    headers.insert(X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff"));
    response
}

fn respond(status: StatusCode, content: HeaderValue, body: String) -> Answer {
    let mut response = Response::new(Full::new(body.into()));
    *response.status_mut() = status;
    response.headers_mut().insert(CONTENT_TYPE, content);
    response
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_path_is_read_without_its_escapes() {
        let cases = [
            ("/outbox", Some("/outbox")),
            ("/centering/%2e%2E%2fm42", Some("/centering/../m42")),
            ("/centering/%C3%A9", Some("/centering/é")),
            ("/centering/%", None),
            ("/centering/%4", None),
            ("/centering/%zz", None),
        ];
        for (path, want) in cases {
            assert_eq!(decoded(path).as_deref(), want, "{path}");
        }
    }
}
