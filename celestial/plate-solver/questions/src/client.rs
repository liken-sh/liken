//! Asks a server questions over its Unix socket. The server answers one
//! question at a time, and the others wait for their turn. Dropping the
//! future of a question closes its connection, and the server then ends the
//! work on it.

use std::fmt;
use std::path::PathBuf;

use http_body_util::{BodyExt, Full, Limited};
use hyper::body::Bytes;
use hyper::client::conn::http1;
use hyper::header::{CONNECTION, CONTENT_TYPE, HOST};
use hyper::{Method, Request, StatusCode};
use hyper_util::rt::TokioIo;
use serde::Serialize;
use tokio::net::UnixStream;

use crate::{ready, solve, stars};

/// Over the size of an answer with the most stars, in bytes.
const LARGEST_ANSWER: usize = 1 << 20;

/// Why a question has no answer.
#[derive(Debug, Clone, PartialEq)]
pub enum Failure {
    /// The question may be right, and can have an answer later. The server
    /// isn't there, went away, or failed, its answer doesn't have every
    /// field, or the file is only the start of a frame.
    NoAnswer { question: &'static str, why: String },
    /// The server refused the question, and refuses it each time.
    Refused { question: &'static str, why: String },
}

impl fmt::Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        match self {
            Self::NoAnswer { question, why } => {
                write!(
                    f,
                    "plate-solver gave no answer to the question {question}: {why}"
                )
            }
            Self::Refused { question, why } => {
                write!(f, "plate-solver refused the question {question}: {why}")
            }
        }
    }
}

/// Opens a connection for each question, which costs little on a Unix socket.
#[derive(Debug, Clone)]
pub struct Client {
    socket: PathBuf,
}

impl Client {
    pub fn new(socket: impl Into<PathBuf>) -> Self {
        let socket = socket.into();
        Self { socket }
    }

    /// Asks what the server answers from.
    pub async fn ready(&self) -> Result<ready::Answer, Failure> {
        let ask = self.ask("ready", Method::GET, String::new());
        answer("ready", ask.await, |text| serde_json::from_slice(text))
    }

    /// Finds the stars of a frame.
    pub async fn stars(&self, question: &stars::Question) -> Result<stars::Answer, Failure> {
        let ask = self.ask("stars", Method::POST, json(question));
        answer("stars", ask.await, |text| serde_json::from_slice(text))
    }

    /// Finds where a list of stars points. An answer that isn't solved is no
    /// failure.
    pub async fn solve(&self, question: &solve::Question) -> Result<solve::Answer, Failure> {
        let ask = self.ask("solve", Method::POST, json(question));
        answer("solve", ask.await, solve::Answer::read)
    }

    /// Returns the status and the body of a response, or why there is none.
    async fn ask(
        &self,
        name: &str,
        method: Method,
        question: String,
    ) -> Result<(StatusCode, Bytes), String> {
        let stream = UnixStream::connect(&self.socket)
            .await
            .map_err(|error| format!("connecting to {}: {error}", self.socket.display()))?;
        let (mut sender, connection) = http1::handshake(TokioIo::new(stream))
            .await
            .map_err(|error| error.to_string())?;
        let exchange = async move {
            let request = Request::builder()
                .method(method)
                .uri(format!("/{name}"))
                // HTTP needs a host, and nothing resolves it.
                .header(HOST, "plate-solver")
                .header(CONNECTION, "close")
                .header(CONTENT_TYPE, "application/json")
                .body(Full::<Bytes>::from(question))
                .map_err(|error| error.to_string())?;
            let response = sender.send_request(request).await;
            let response = response.map_err(|error| error.to_string())?;
            let status = response.status();
            let body = Limited::new(response.into_body(), LARGEST_ANSWER).collect();
            let body = body.await.map_err(|error| error.to_string())?;
            Ok((status, body.to_bytes()))
        };
        // The connection moves the bytes of the exchange, and ends with it.
        tokio::join!(exchange, connection).0
    }
}

/// A number that JSON doesn't have, such as an infinity, becomes a null, which
/// the server refuses.
fn json(question: &impl Serialize) -> String {
    serde_json::to_string(question).unwrap_or_default()
}

/// Reads the answer from a response.
fn answer<Answer>(
    question: &'static str,
    response: Result<(StatusCode, Bytes), String>,
    read: impl Fn(&[u8]) -> Result<Answer, serde_json::Error>,
) -> Result<Answer, Failure> {
    let no_answer = |why| Failure::NoAnswer { question, why };
    let (status, body) = response.map_err(no_answer)?;
    let line = || String::from_utf8_lossy(&body).trim().to_string();
    if status == StatusCode::CONFLICT {
        return Err(no_answer(format!("the frame is not complete: {}", line())));
    }
    if status.is_server_error() || status == StatusCode::REQUEST_TIMEOUT {
        return Err(no_answer(format!("{status}: {}", line())));
    }
    if status.is_client_error() {
        let why = line();
        return Err(Failure::Refused { question, why });
    }
    read(&body).map_err(|error| no_answer(format!("reading the answer: {error}")))
}
