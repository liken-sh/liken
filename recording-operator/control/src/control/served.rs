//! What the other container of the pod asks for: `GET /screen`, the stream of lines,
//! `GET /overview` (`overview.rs`), and `GET /waves`. It listens only on the pod's loopback
//! address.
//!
//! The stream never repeats a line by itself. The loop does that, so the stream goes silent and
//! the screen shows Unknown when the loop hangs.

use std::io;
use std::sync::Arc;

use bytes::Bytes;
use futures::{Stream, stream};
use http::{HeaderValue, Method, Request, Response, StatusCode, header};
use http_body_util::combinators::UnsyncBoxBody;
use http_body_util::{BodyExt, Full, StreamBody};
use hyper::body::Frame;
use tokio::net::TcpListener;
use tokio::sync::watch;

use super::overview::Overview;
use crate::feeds::http::Client;
use crate::feeds::waves::{Asked, Waves};
use crate::state_lines::accept;

/// A part that fails breaks the connection, so nobody takes half of an answer for the whole.
pub type Body = UnsyncBoxBody<Bytes, io::Error>;

/// What the loop tells the screen.
pub struct Served {
    line: watch::Sender<Bytes>,
    pub(super) overview: Overview,
    pub(super) waves: Waves,
}

/// Returns a short answer.
pub(super) fn short(status: StatusCode, text: impl Into<Bytes>) -> Response<Body> {
    let text = text.into();
    let kind = (!text.is_empty()).then(|| HeaderValue::from_static("text/plain; charset=utf-8"));
    let text = Full::new(text).map_err(|never| match never {});
    let mut answer = Response::new(text.boxed_unsync());
    *answer.status_mut() = status;
    answer
        .headers_mut()
        .extend(kind.map(|kind| (header::CONTENT_TYPE, kind)));
    answer
}

pub(super) fn not_found() -> Response<Body> {
    short(StatusCode::NOT_FOUND, "404 page not found\n")
}

/// Returns an answer that comes in parts.
pub(super) fn streamed(
    kind: &'static str,
    parts: impl Stream<Item = io::Result<Bytes>> + Send + 'static,
) -> Response<Body> {
    use futures::StreamExt;

    let frames = parts.map(|part| part.map(Frame::data));
    let mut answer = Response::new(BodyExt::boxed_unsync(StreamBody::new(frames)));
    let kind = HeaderValue::from_static(kind);
    answer.headers_mut().insert(header::CONTENT_TYPE, kind);
    answer
}

impl Served {
    #[must_use]
    pub fn new(programs: Client) -> Self {
        Self {
            line: watch::Sender::default(),
            overview: Overview::new(programs.clone()),
            waves: Waves::new(programs),
        }
    }

    pub(super) fn publish(&self, line: String) {
        self.line.send_replace((line + "\n").into());
    }

    /// Answers the requests of a listener. It returns why the listener can't go on.
    pub async fn answer(self: Arc<Self>, listener: TcpListener) -> io::Error {
        let answer = move |request| {
            let served = Arc::clone(&self);
            async move { served.answer_one(&request).await }
        };
        accept(listener, answer).await
    }

    /// Answers one request.
    pub async fn answer_one<B>(&self, request: &Request<B>) -> Response<Body> {
        let path = request.uri().path();
        if !matches!(path, "/screen" | "/overview" | "/waves") {
            return not_found();
        }
        if request.method() != Method::GET {
            let mut answer = short(StatusCode::METHOD_NOT_ALLOWED, "");
            let allowed = HeaderValue::from_static("GET");
            answer.headers_mut().insert(header::ALLOW, allowed);
            return answer;
        }
        match path {
            "/overview" => self.overview.answer().await,
            "/waves" => self.wave(request.uri().query().unwrap_or_default()).await,
            _ => self.lines(),
        }
    }

    /// Returns the last line and every one after it. A reader that is slow misses some.
    fn lines(&self) -> Response<Body> {
        let mut lines = self.line.subscribe();
        lines.mark_changed();
        let next = |mut lines: watch::Receiver<Bytes>| async move {
            loop {
                lines.changed().await.ok()?;
                let line = lines.borrow_and_update().clone();
                // The first line comes a moment after the listener.
                if !line.is_empty() {
                    return Some((Ok(line), lines));
                }
            }
        };
        streamed("application/x-ndjson", stream::unfold(lines, next))
    }

    async fn wave(&self, query: &str) -> Response<Body> {
        let mut asked = Asked::default();
        // As in Go, the first of two values counts.
        for (name, value) in form_urlencoded::parse(query.as_bytes()) {
            let field = match &*name {
                "wave" => &mut asked.wave,
                "from" => &mut asked.from,
                "step" => &mut asked.step,
                "count" => &mut asked.count,
                _ => continue,
            };
            if field.is_empty() {
                *field = value.into_owned();
            }
        }
        let wave = match self.waves.ask(&asked).await {
            Ok(wave) => wave,
            Err(refusal) => return short(refusal.status, refusal.text),
        };
        let lines = stream::unfold(Some(wave), |wave| async move {
            let mut wave = wave?;
            match wave.next().await {
                Ok(line) => {
                    let mut line = line?;
                    line.extend_from_slice(b"\n");
                    Some((Ok(line.freeze()), Some(wave)))
                }
                Err(_) => Some((Err(io::ErrorKind::UnexpectedEof.into()), None)),
            }
        });
        streamed("application/x-ndjson", lines)
    }
}

#[cfg(test)]
pub(super) mod tests;
