//! The routes that `display-api` calls.

#[cfg(test)]
mod tests;

use crate::capture::{self, Piece};
use crate::compositor::{Change, Fault, Session};
use crate::conversion::Conversion;
use crate::encoding::codecs_of_a_screen;
use crate::failure::{Failure, Reason};
use crate::metrics::{Cause, Metrics};
use crate::panics;
use crate::request::Request;
use crate::settings::Settings;
use crate::slots::Slots;
use bytes::Bytes;
use http::header::{CONTENT_TYPE, HeaderValue};
use http::{Method, StatusCode};
use http_body::{Body as HttpBody, Frame, SizeHint};
use hyper::Response;
use serde::Serialize;
use std::io;
use std::pin::Pin;
use std::sync::Arc;
use std::task::{Context, Poll};
use tokio::sync::mpsc;
use tokio::task::spawn_blocking;

/// The largest body of a request, which is a few hundred bytes.
const REQUEST_LIMIT: usize = 8 << 10;

/// What the requests share.
pub struct Server {
    /// The settings of the program.
    pub settings: Settings,
    /// The metrics.
    pub metrics: Metrics,
    /// Where this node converts pixels.
    pub conversion: Conversion,
    /// The captures that run.
    pub slots: Arc<Slots>,
}

/// What the server says of an output. `display-api` adds the formats.
#[derive(Debug, Serialize)]
struct Facts {
    width: u32,
    height: u32,
    scale: i32,
    refresh: u32,
    codecs: &'static str,
    conversion: &'static str,
}

impl Server {
    /// A server with these settings.
    pub fn new(settings: Settings) -> Arc<Self> {
        Arc::new(Server {
            conversion: Conversion::new(settings.conversion, &settings.devices, &settings.ffmpeg),
            slots: Slots::new(settings.per_output),
            metrics: Metrics::default(),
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
                    Ok(request) => capture::start(&self, request).await,
                    Err(failure) => Err(failure),
                },
                Err(failure) => Err(failure),
            },
            (&Method::GET, path) if path.starts_with("/screens/") => {
                let connector = path["/screens/".len()..].to_string();
                self.facts(connector).await
            }
            (method, path) => {
                let message = format!("the capture server has no route at {method} {path}");
                Err(Failure::new(Reason::NotFound, message))
            }
        };
        result.unwrap_or_else(|failure| {
            if let Some(cause) = Cause::of(failure.reason) {
                self.metrics.failed(cause);
            }
            json(failure.status(), &failure)
        })
    }

    /// Asks the compositor about an output. A connection for each request leaves none behind while
    /// nobody asks.
    async fn facts(self: &Arc<Self>, connector: String) -> Result<Response<Body>, Failure> {
        let (server, name) = (self.clone(), connector.clone());
        let looked = spawn_blocking(move || {
            let session = Session::open(&server.settings.socket, &name, Change::Follow)?;
            Ok(session.screen().clone())
        });
        let screen = looked
            .await
            .unwrap_or_else(|_| Err(Fault::Lost(panics::FAULT.to_string())));
        let screen = screen.map_err(|fault| capture::compositor(&connector, fault))?;
        let facts = Facts {
            width: screen.size.width,
            height: screen.size.height,
            scale: screen.scale,
            refresh: screen.size.refresh,
            codecs: codecs_of_a_screen(screen.size.width, screen.size.height),
            conversion: self.conversion.graph().await.name(),
        };
        Ok(json(StatusCode::OK, &facts))
    }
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
    /// A capture, while it is made.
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
                None => Some(Err(io::Error::other("the capture broke off"))),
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
