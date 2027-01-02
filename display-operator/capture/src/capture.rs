//! One capture, from the request to the last byte.

use crate::compositor::{Change, Fault, Screen, Session};
use crate::encoder::Encoder;
use crate::encoding::Encoding;
use crate::failure::{Failure, Reason};
use crate::feed::{self, Feed};
use crate::log;
use crate::metrics::Cause;
use crate::request::Request;
use crate::server::{Body, Server};
use crate::slots::Slot;
use bytes::Bytes;
use http::header::{CONTENT_TYPE, HeaderName, HeaderValue, X_CONTENT_TYPE_OPTIONS};
use hyper::Response;
use std::io;
use std::sync::{Arc, mpsc as threads};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
use tokio::io::AsyncReadExt;
use tokio::sync::{mpsc, oneshot};
use tokio::task::{JoinHandle, spawn_blocking};

/// How much of the output of ffmpeg goes to the client at a time.
const PIECE: usize = 64 << 10;

/// The part of a body that the client gets next, or the error that breaks the response off.
pub type Piece = io::Result<Bytes>;

const HEADERS: [(HeaderName, HeaderValue); 1] =
    [(X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff"))];

/// Starts a capture and returns its response as soon as ffmpeg runs, also when the request has a
/// later begin. The arrival of the request is the zero of its times, and a client that puts sound
/// to the picture takes the arrival of the headers for that zero.
///
/// The capture is a task of its own. When the client leaves, the task still ends ffmpeg and the
/// connection to the compositor in order.
pub async fn start(server: &Arc<Server>, request: Request) -> Result<Response<Body>, Failure> {
    // Each clip waits for the test of the GPU, which runs once.
    server.conversion.graph().await;
    let ends = request
        .ends()
        .and_then(|after| SystemTime::now().checked_add(after));
    let ends = ends.and_then(|ends| ends.duration_since(UNIX_EPOCH).ok());
    let slot = server
        .slots
        .take(&request.connector, ends.map(|ends| ends.as_secs()))?;
    let (answer, answered) = oneshot::channel();
    tokio::spawn(run(server.clone(), request, slot, answer));
    answered.await.unwrap_or_else(|_| {
        Err(Failure::new(
            Reason::EncoderFailed,
            "the capture ended before it began",
        ))
    })
}

type Answer = oneshot::Sender<Result<Response<Body>, Failure>>;

async fn run(server: Arc<Server>, request: Request, slot: Slot, answer: Answer) {
    let arrived = Instant::now();
    let capture = match begin(&server, &request, arrived).await {
        Ok(capture) => capture,
        Err(failure) => {
            drop(slot);
            let _ = answer.send(Err(failure));
            return;
        }
    };
    let (body, pieces) = mpsc::channel(1);
    let mut response = Response::new(Body::Pieces(pieces));
    response
        .headers_mut()
        .extend(HEADERS.map(|(name, value)| (Some(name), value)));
    if let Ok(kind) = HeaderValue::from_str(&capture.content_type) {
        response.headers_mut().insert(CONTENT_TYPE, kind);
    }
    // A client that left before this has dropped the other end, and then the first piece finds
    // nobody.
    let _ = answer.send(Ok(response));
    server.metrics.began();
    let ended = capture.serve(&server, &request, arrived, &body).await;
    drop(slot);
    if ended.is_err() {
        // The client has the last piece when it takes this one's place. The error then closes the
        // connection with no last chunk, so the client can't take a broken capture for a whole one.
        if let Ok(place) = body.reserve().await {
            place.send(Err(io::Error::other("the capture broke off")));
        }
    }
}

/// A capture whose ffmpeg runs.
struct Capture {
    content_type: String,
    screen: Screen,
    encoder: Encoder,
    /// The thread with the compositor.
    frames: JoinHandle<Result<(), String>>,
    /// The end of this ends the thread.
    feed: threads::Sender<Feed>,
}

async fn begin(
    server: &Arc<Server>,
    request: &Request,
    arrived: Instant,
) -> Result<Capture, Failure> {
    let (feed, feeds) = threads::channel();
    let (opened, screen) = oneshot::channel();
    let still = request.format.is_still();
    let change = if still { Change::Follow } else { Change::End };
    let frames = spawn_blocking({
        let (server, connector, format) =
            (server.clone(), request.connector.clone(), request.format);
        move || {
            let framed = || server.metrics.framed(format);
            feed::run(
                &server.settings.socket,
                &connector,
                change,
                opened,
                &feeds,
                framed,
            )
        }
    });
    let gone = || Fault::Lost("the capture ended".to_string());
    let screen = screen.await.unwrap_or_else(|_| Err(gone()));
    let screen = screen.map_err(|fault| compositor(&request.connector, fault))?;
    let crop = request.of(screen.size)?;

    let graph = server.conversion.graph().await;
    let device = server.conversion.device.as_deref().unwrap_or_default();
    let encoding = Encoding::new(request, crop, screen.pixels, graph, device);
    log::line(&format!(
        "the capture of {}: {} at {}x{} scale {}, fourcc {} ({:#010x}) as {}, {}, {} conversion",
        request.connector,
        request.format.media_type(),
        screen.size.width,
        screen.size.height,
        screen.scale,
        screen.fourcc_name(),
        screen.fourcc,
        screen.pixels,
        server.settings.socket.display(),
        graph.name(),
    ));
    let (encoder, input) = Encoder::start(&server.settings.ffmpeg, &encoding.arguments())
        .map_err(|why| Failure::new(Reason::EncoderFailed, why))?;
    let _ = feed.send(Feed {
        encoder: input,
        crop,
        begins: arrived + request.begins(),
        ends: request.ends().and_then(|after| arrived.checked_add(after)),
        period: request
            .framerate
            .map(|rate| Duration::from_secs(1) / rate.max(1)),
    });
    Ok(Capture {
        content_type: encoding.content_type(),
        screen,
        encoder,
        frames,
        feed,
    })
}

impl Capture {
    /// Sends the output of ffmpeg until it ends or the client leaves, and then ends everything
    /// that the capture started.
    async fn serve(
        mut self,
        server: &Arc<Server>,
        request: &Request,
        arrived: Instant,
        body: &mpsc::Sender<Piece>,
    ) -> Result<(), ()> {
        let mut sent = 0;
        let mut piece = vec![0; PIECE];
        loop {
            let read = tokio::select! {
                read = self.encoder.output.read(&mut piece) => read,
                () = body.closed() => break,
            };
            let Ok(count @ 1..) = read else { break };
            if body
                .send(Ok(Bytes::copy_from_slice(&piece[..count])))
                .await
                .is_err()
            {
                break;
            }
            sent += count as u64;
        }
        let left = body.is_closed();
        if left {
            self.encoder.kill();
        }
        drop(self.feed);
        let fed = self
            .frames
            .await
            .unwrap_or_else(|error| Err(error.to_string()));
        let encoded = self.encoder.end(sent > 0).await;
        server
            .metrics
            .ended(request.format, sent, arrived.elapsed());

        let connector = &request.connector;
        let (cause, why) = match (fed, encoded) {
            (Err(why), _) => (Cause::Compositor, why),
            (Ok(()), Err(why)) if !left => (Cause::Encoder, why),
            _ => return Ok(()),
        };
        server.metrics.failed(cause);
        if left {
            log::line(&format!(
                "the capture of {connector} ended after the response began: {why}"
            ));
            return Ok(());
        }
        let (width, height) = (self.screen.size.width, self.screen.size.height);
        let now = now(server.clone(), connector.clone()).await;
        log::line(&format!(
            "the capture of {connector} ended at {width}x{height}: {why}; {now}"
        ));
        Err(())
    }
}

/// The size of the output after a capture broke off. So the log tells a change of its mode from a
/// compositor that is away.
async fn now(server: Arc<Server>, connector: String) -> String {
    let looked = spawn_blocking(move || {
        match Session::open(&server.settings.socket, &connector, Change::Follow) {
            Ok(session) => {
                let size = session.screen().size;
                format!("{connector} serves {}x{} now", size.width, size.height)
            }
            Err(Fault::Refused(why) | Fault::Lost(why)) => {
                format!("{connector} has no screen now: {why}")
            }
        }
    });
    looked.await.unwrap_or_default()
}

/// The failure of a request that got no frame.
pub fn compositor(connector: &str, fault: Fault) -> Failure {
    match fault {
        Fault::Refused(why) => Failure::new(Reason::CaptureDenied, why),
        Fault::Lost(why) => {
            let message = format!("the compositor on {connector}: {why}");
            Failure::new(Reason::CompositorUnavailable, message)
        }
    }
}
