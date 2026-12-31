//! The HTTP client for the programs in the pods of a studio.
//!
//! Each request has a connection of its own, as the servers want it: they close it
//! after the answer. An answer can be a stream that lasts as long as a session, so
//! only the connection and the headers have a time limit here.

use std::fmt::{self, Display};
use std::future::Future;
use std::io;
use std::pin::Pin;
use std::sync::Arc;
use std::time::Duration;

use bytes::Bytes;
use http_body_util::{BodyExt, Full};
use hyper::body::Incoming;
use hyper::client::conn::http1;
use hyper::header::{CONNECTION, CONTENT_TYPE, HOST};
use hyper::{Method, Request, StatusCode};
use hyper_util::rt::TokioIo;
use rustix::net::sockopt;
use tokio::io::{AsyncRead, AsyncWrite};
use tokio::net::TcpStream;
use tokio::task::JoinHandle;
use tokio::time::{sleep, timeout};

/// How long a connection can take.
const DIAL_PATIENCE: Duration = Duration::from_secs(5);

/// How long the headers of an answer can take.
const HEADERS_PATIENCE: Duration = Duration::from_secs(10);

/// How much of a refusal is read.
const MOST_SAID: usize = 512;

/// A connection to a program.
pub trait Stream: AsyncRead + AsyncWrite + Send + Unpin {}

impl<T: AsyncRead + AsyncWrite + Send + Unpin> Stream for T {}

pub type Dialing = Pin<Box<dyn Future<Output = io::Result<Box<dyn Stream>>> + Send>>;

/// Opens a connection to an address with a port.
pub type Dial = Arc<dyn Fn(String) -> Dialing + Send + Sync>;

/// Connects over TCP.
#[must_use]
pub fn tcp() -> Dial {
    Arc::new(|address| {
        Box::pin(async move {
            let stream = TcpStream::connect(&address).await?;
            stream.set_nodelay(true)?;
            watch_the_other_end(&stream)?;
            Ok(Box::new(stream) as Box<dyn Stream>)
        })
    })
}

/// Ends a connection after 150 seconds whose machine is gone. An answer that takes
/// minutes has no other sign of that.
fn watch_the_other_end(stream: &TcpStream) -> io::Result<()> {
    const EVERY: Duration = Duration::from_secs(15);
    sockopt::set_socket_keepalive(stream, true)?;
    sockopt::set_tcp_keepidle(stream, EVERY)?;
    sockopt::set_tcp_keepintvl(stream, EVERY)?;
    sockopt::set_tcp_keepcnt(stream, 9)?;
    Ok(())
}

/// Why there is no answer, or why it ended early.
#[derive(Debug)]
pub enum Failure {
    /// The address or the path isn't one.
    Request(String),
    Dial(String, String),
    Headers,
    Slow,
    /// The connection ended in the middle of an answer.
    Cut,
    Other(String),
}

impl Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Request(why) | Self::Other(why) => f.write_str(why),
            Self::Dial(address, why) => write!(f, "dial tcp {address}: {why}"),
            Self::Headers => f.write_str("timeout awaiting response headers"),
            Self::Slow => f.write_str("context deadline exceeded"),
            Self::Cut => f.write_str("EOF"),
        }
    }
}

impl From<hyper::Error> for Failure {
    fn from(error: hyper::Error) -> Self {
        if error.is_incomplete_message() {
            return Self::Cut;
        }
        let mut inner: &dyn std::error::Error = &error;
        while let Some(source) = inner.source() {
            inner = source;
        }
        match inner.downcast_ref::<io::Error>() {
            Some(error) if error.kind() == io::ErrorKind::UnexpectedEof => Self::Cut,
            Some(error) => Self::Other(words(error)),
            None => Self::Other(inner.to_string()),
        }
    }
}

/// The text of an error of the system without its number, such as "connection
/// refused".
#[must_use]
pub fn words(error: &io::Error) -> String {
    let text = error.to_string();
    let Some((words, _)) = text.split_once(" (os error ") else {
        return text;
    };
    let mut letters = words.chars();
    letters
        .next()
        .map(|first| first.to_lowercase().chain(letters).collect())
        .unwrap_or_default()
}

/// Gives a whole request a time limit. When its dial takes as long, the limit of the request
/// is the reason, so the same fault always has the same text.
pub(super) async fn within<T>(
    limit: Duration,
    request: impl Future<Output = Result<T, Failure>>,
) -> Result<T, Failure> {
    tokio::select! {
        biased;
        () = sleep(limit) => Err(Failure::Slow),
        answer = request => answer,
    }
}

/// Sends requests to the programs.
#[derive(Clone)]
pub struct Client {
    dial: Dial,
    headers: Duration,
}

impl Client {
    #[must_use]
    pub fn new(dial: Dial) -> Self {
        Self {
            dial,
            headers: HEADERS_PATIENCE,
        }
    }

    /// The same client with another limit for the headers, for an answer that a
    /// program computes first.
    #[must_use]
    pub fn patient(&self, headers: Duration) -> Self {
        Self {
            dial: self.dial.clone(),
            headers,
        }
    }

    pub async fn get(&self, address: &str, path: &str) -> Result<Answer, Failure> {
        self.ask(address, Method::GET, path, None).await
    }

    /// Sends one request and returns when the headers of its answer are there. A body
    /// is JSON.
    pub async fn ask(
        &self,
        address: &str,
        method: Method,
        path: &str,
        body: Option<Bytes>,
    ) -> Result<Answer, Failure> {
        let mut request = Request::builder()
            .method(method)
            .uri(path)
            .header(HOST, address)
            .header(CONNECTION, "close");
        if body.is_some() {
            request = request.header(CONTENT_TYPE, "application/json");
        }
        let request = request
            .body(Full::new(body.unwrap_or_default()))
            .map_err(|error| Failure::Request(error.to_string()))?;

        let refused = |why: String| Failure::Dial(address.to_owned(), why);
        let stream = timeout(DIAL_PATIENCE, (self.dial)(address.to_owned()))
            .await
            .map_err(|_| refused("i/o timeout".to_owned()))?
            .map_err(|error| refused(format!("connect: {}", words(&error))))?;
        let (mut sender, connection) = http1::handshake(TokioIo::new(stream)).await?;
        let connection = Task(tokio::spawn(async move {
            // The answer has the reason.
            let _ = connection.await;
        }));
        let answer = timeout(self.headers, sender.send_request(request))
            .await
            .map_err(|_| Failure::Headers)??;
        let status = answer.status();
        Ok(Answer {
            status,
            body: answer.into_body(),
            _connection: connection,
        })
    }
}

/// A task that ends with its owner.
pub(crate) struct Task(pub(crate) JoinHandle<()>);

impl Drop for Task {
    fn drop(&mut self) {
        self.0.abort();
    }
}

/// An answer whose body can still be on its way. The connection closes with it.
pub struct Answer {
    pub status: StatusCode,
    body: Incoming,
    _connection: Task,
}

impl Answer {
    /// Returns the next part of the body as soon as it is there, and `None` at the end.
    pub async fn part(&mut self) -> Result<Option<Bytes>, Failure> {
        while let Some(frame) = self.body.frame().await {
            if let Ok(data) = frame?.into_data()
                && !data.is_empty()
            {
                return Ok(Some(data));
            }
        }
        Ok(None)
    }

    /// Reads the body to its end, or as far as it arrives.
    pub async fn whole(&mut self) -> Vec<u8> {
        let mut body = Vec::new();
        while let Ok(Some(part)) = self.part().await {
            body.extend_from_slice(&part);
        }
        body
    }

    /// Returns what a program says about a refusal, as far as it arrives.
    pub async fn said(&mut self) -> Bytes {
        let mut said = Vec::new();
        while said.len() < MOST_SAID
            && let Ok(Some(part)) = self.part().await
        {
            said.extend_from_slice(&part);
        }
        said.truncate(MOST_SAID);
        said.into()
    }
}

/// A status with its words, such as `503 Service Unavailable`.
#[must_use]
pub fn status_words(status: StatusCode) -> String {
    match status.canonical_reason() {
        Some(reason) => format!("{} {reason}", status.as_u16()),
        None => status.as_u16().to_string(),
    }
}

/// Writes the fields of a query.
#[must_use]
pub fn query(fields: &[(&str, &str)]) -> String {
    let fields: Vec<_> = fields
        .iter()
        .map(|(name, value)| format!("{}={}", escaped(name), escaped(value)))
        .collect();
    fields.join("&")
}

fn escaped(text: &str) -> String {
    use fmt::Write;
    let mut whole = String::new();
    for byte in text.bytes() {
        match byte {
            b' ' => whole.push('+'),
            b'-' | b'_' | b'.' | b'~' => whole.push(byte.into()),
            _ if byte.is_ascii_alphanumeric() => whole.push(byte.into()),
            _ => {
                // Writing into a text can't fail.
                let _ = write!(whole, "%{byte:02X}");
            }
        }
    }
    whole
}
