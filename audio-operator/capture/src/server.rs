//! The routes that `audio-api` calls.

#[cfg(test)]
mod tests;

use crate::failure::{Failure, Reason};
use crate::graph::Direction;
use crate::metrics::{Cause, Metrics};
use crate::panics;
use crate::recorder::{Job, Recorder};
use crate::request::Request;
use crate::settings::Settings;
use crate::tap::{self, Piece};
use bytes::Bytes;
use http::header::{CONTENT_TYPE, HeaderValue};
use http::{Method, StatusCode};
use http_body::{Body as HttpBody, Frame, SizeHint};
use hyper::Response;
use serde::Serialize;
use std::io;
use std::pin::Pin;
use std::sync::{Arc, mpsc as threads};
use std::task::{Context, Poll};
use tokio::sync::{Semaphore, mpsc};
use tokio::task::spawn_blocking;

/// The largest body of a request, which is a few hundred bytes.
const REQUEST_LIMIT: usize = 8 << 10;

/// What the requests share.
pub struct Server {
    /// The settings of the program.
    pub settings: Settings,
    /// The metrics.
    pub metrics: Metrics,
    /// PipeWire.
    pub recorder: Arc<dyn Recorder>,
    /// The taps that the node can still run.
    pub places: Arc<Semaphore>,
}

/// What a tap on a node records at.
#[derive(Debug, Serialize)]
struct Format {
    rate: u32,
    channels: u32,
}

impl Server {
    /// A server with these settings.
    pub fn new(settings: Settings, recorder: impl Recorder) -> Arc<Self> {
        Arc::new(Server {
            places: Arc::new(Semaphore::new(settings.taps)),
            metrics: Metrics::default(),
            recorder: Arc::new(recorder),
            settings,
        })
    }

    /// Answers a request.
    pub async fn answer<B>(self: Arc<Self>, request: http::Request<B>) -> Response<Body>
    where
        B: HttpBody<Data = Bytes> + Unpin,
    {
        let result = match (request.method(), request.uri().path()) {
            (&Method::POST, "/capture") => match read(request.into_body()).await {
                Ok(body) => match Request::read(&body) {
                    Ok(request) => tap::start(&self, request).await,
                    Err(failure) => Err(failure),
                },
                Err(failure) => Err(failure),
            },
            (method, path) => match node(path).filter(|_| method == Method::GET) {
                Some((direction, name)) => self.format(direction, name).await,
                None => {
                    let message = format!("the capture server has no route at {method} {path}");
                    Err(Failure::new(Reason::NotFound, message))
                }
            },
        };
        result.unwrap_or_else(|failure| {
            if let Some(cause) = Cause::of(failure.reason) {
                self.metrics.failed(cause);
            }
            json(failure.status(), &failure)
        })
    }

    /// Asks PipeWire about a node. A connection for each request leaves none behind while nobody
    /// asks.
    async fn format(
        self: &Arc<Self>,
        direction: Direction,
        node: String,
    ) -> Result<Response<Body>, Failure> {
        let (finds, found) = threads::channel();
        let job = Job {
            node,
            direction,
            takes: Box::new(move |found| {
                let _ = finds.send(found);
                None
            }),
        };
        let recorder = self.recorder.clone();
        let looked = spawn_blocking(move || recorder.run(job)).await;
        looked.map_err(|_| unavailable(panics::FAULT.to_string()))??;
        let found = found.try_recv();
        let found = found.map_err(|_| unavailable("PipeWire gave no answer".to_string()))?;
        let format = Format {
            rate: found.rate,
            channels: found.channels,
        };
        Ok(json(StatusCode::OK, &format))
    }
}

fn unavailable(why: String) -> Failure {
    Failure::new(Reason::PipeWireUnavailable, why)
}

/// Reads the path of a node, such as `/nodes/sink/alsa_output.usb`. `audio-api` escapes what a
/// path can't have.
fn node(path: &str) -> Option<(Direction, String)> {
    let (direction, name) = path.strip_prefix("/nodes/")?.split_once('/')?;
    let direction = match direction {
        "sink" => Direction::Sink,
        "source" => Direction::Source,
        _ => return None,
    };
    let name = unescape(name).filter(|name| !name.is_empty())?;
    Some((direction, name))
}

fn unescape(text: &str) -> Option<String> {
    let mut bytes = Vec::with_capacity(text.len());
    let mut rest = text.bytes();
    while let Some(byte) = rest.next() {
        bytes.push(match byte {
            b'%' => {
                let mut digit = || char::from(rest.next()?).to_digit(16);
                u8::try_from(digit()? * 16 + digit()?).ok()?
            }
            other => other,
        });
    }
    String::from_utf8(bytes).ok()
}

async fn read<B: HttpBody<Data = Bytes> + Unpin>(mut body: B) -> Result<Vec<u8>, Failure> {
    let mut read = Vec::new();
    while let Some(frame) =
        std::future::poll_fn(|context| Pin::new(&mut body).poll_frame(context)).await
    {
        let broken = |_| Failure::new(Reason::Invalid, "the request broke off");
        if let Ok(data) = frame.map_err(broken)?.into_data() {
            read.extend_from_slice(&data);
        }
        if read.len() > REQUEST_LIMIT {
            let message = format!("the request has more than {REQUEST_LIMIT} bytes");
            return Err(Failure::new(Reason::Invalid, message));
        }
    }
    Ok(read)
}

fn json(status: StatusCode, document: &impl Serialize) -> Response<Body> {
    let text = serde_json::to_vec(document).unwrap_or_default();
    let mut response = Response::new(Body::Whole(Some(text.into())));
    *response.status_mut() = status;
    let kind = HeaderValue::from_static("application/json");
    response.headers_mut().insert(CONTENT_TYPE, kind);
    response
}

/// The body of a response.
#[derive(Debug)]
pub enum Body {
    /// A document.
    Whole(Option<Bytes>),
    /// A tap, while it runs.
    Pieces(mpsc::Receiver<Piece>),
}

impl HttpBody for Body {
    type Data = Bytes;
    type Error = io::Error;

    fn poll_frame(
        self: Pin<&mut Self>,
        context: &mut Context<'_>,
    ) -> Poll<Option<io::Result<Frame<Bytes>>>> {
        match self.get_mut() {
            Body::Whole(text) => Poll::Ready(text.take().map(|text| Ok(Frame::data(text)))),
            Body::Pieces(pieces) => pieces.poll_recv(context).map(|piece| match piece {
                Some(piece) => piece.map(|piece| Ok(Frame::data(piece))),
                // The error closes the connection with no last chunk.
                None => Some(Err(io::Error::other("the tap broke off"))),
            }),
        }
    }

    fn is_end_stream(&self) -> bool {
        matches!(self, Body::Whole(None))
    }

    fn size_hint(&self) -> SizeHint {
        match self {
            Body::Whole(text) => SizeHint::with_exact(text.as_ref().map_or(0, Bytes::len) as u64),
            Body::Pieces(_) => SizeHint::default(),
        }
    }
}
