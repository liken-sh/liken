//! One tap, from the request to the last byte.

use crate::encoder::{Encoder, command};
use crate::failure::{Failure, Reason};
use crate::graph::Found;
use crate::log;
use crate::metrics::Cause;
use crate::recorder::{Fault, Job, Recording};
use crate::request::Request;
use crate::samples::{self, Account, Reader, Span};
use crate::server::{Body, Server};
use crate::wav;
use bytes::Bytes;
use http::header::{CONTENT_TYPE, HeaderValue, X_CONTENT_TYPE_OPTIONS};
use hyper::Response;
use std::io;
use std::sync::Arc;
use std::time::Instant;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::process::{ChildStdin, ChildStdout};
use tokio::sync::{OwnedSemaphorePermit, mpsc, oneshot};
use tokio::task::{JoinHandle, spawn_blocking};

/// How much of the output of an encoder goes to the client at a time.
const PIECE: usize = 32 << 10;

/// The part of a body that the client gets next, or the error that breaks the response off.
pub type Piece = io::Result<Bytes>;

type Answer = oneshot::Sender<Result<Response<Body>, Failure>>;

/// Starts a tap, and returns its response as soon as the stream has its link, also when the
/// request has a later begin. The arrival of the request is the zero of its times.
///
/// The tap is a task of its own. When the client leaves, the task still ends the encoder and the
/// connection to PipeWire in order.
pub async fn start(server: &Arc<Server>, request: Request) -> Result<Response<Body>, Failure> {
    let (answer, answered) = oneshot::channel();
    tokio::spawn(run(server.clone(), request, answer));
    answered.await.unwrap_or_else(|_| {
        let why = "the tap ended before it began";
        Err(Failure::new(Reason::PipeWireUnavailable, why))
    })
}

async fn run(server: Arc<Server>, request: Request, mut answer: Answer) {
    let arrived = Instant::now();
    let id = id();
    let begun = tokio::select! {
        begun = begin(&server, &request, &id, arrived) => begun,
        () = answer.closed() => return,
    };
    let tap = match begun {
        Ok(tap) => tap,
        Err((found, failure)) => {
            if let Some(found) = found {
                let why = &failure.message;
                line(
                    &id,
                    &request,
                    &found,
                    arrived,
                    &format!("bytes=0 ended={why}"),
                );
            }
            let _ = answer.send(Err(failure));
            return;
        }
    };
    let (body, pieces) = mpsc::channel(1);
    let mut response = Response::new(Body::Pieces(pieces));
    let headers = response.headers_mut();
    let kind = HeaderValue::from_static(request.format.media_type());
    headers.insert(CONTENT_TYPE, kind);
    headers.insert(X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff"));
    // A client that left before this has dropped the other end, and then the first piece finds
    // nobody.
    let _ = answer.send(Ok(response));
    server.metrics.began();
    let found = tap.found;
    let ended = tap.serve(&server, &request, &body).await;
    line(&id, &request, &found, arrived, &ended.words);
    if ended.is_cut {
        // The client has the last piece when it takes this one's place. The error then closes the
        // connection with no last chunk, so the client can't take a broken tap for a whole one.
        if let Ok(place) = body.reserve().await {
            place.send(Err(io::Error::other("the tap broke off")));
        }
    }
}

/// A tap whose stream has its link.
struct Tap {
    found: Found,
    sound: Sound,
    /// The thread with PipeWire, which ends when the samples have no reader.
    recorder: JoinHandle<Result<(), Fault>>,
    /// The place of the tap on this node.
    _place: OwnedSemaphorePermit,
}

enum Sound {
    Raw(Reader),
    Encoded(Box<Encoder>, ChildStdout, Feeding),
}

/// Writes the samples to an encoder, and returns what became of them. It ends at the latest when
/// this goes away.
struct Feeding(JoinHandle<Account>);

impl Drop for Feeding {
    fn drop(&mut self) {
        self.0.abort();
    }
}

/// Why a tap didn't begin, with the node when it was found and had a place.
type Refused = (Option<Found>, Failure);

async fn begin(
    server: &Arc<Server>,
    request: &Request,
    id: &str,
    arrived: Instant,
) -> Result<Tap, Refused> {
    let span = Span {
        starts: arrived + request.begins(),
        length: request.length(),
    };
    let (samples, reader) = samples::channel(span).map_err(|error| {
        let why = format!("the PipeWire graph cannot be read: {error}");
        (None, Failure::new(Reason::PipeWireUnavailable, why))
    })?;
    let (finds, found) = oneshot::channel();
    let (links, linked) = oneshot::channel();
    let stream = format!("audio-capture-{id}");
    let places = server.places.clone();
    let job = Job {
        node: request.node.clone(),
        direction: request.direction,
        takes: Box::new(move |found| {
            let place = places.try_acquire_owned().ok()?;
            finds.send((found, place)).ok()?;
            Some(Recording {
                stream,
                linked: Box::new(move || {
                    let _ = links.send(());
                }),
                samples,
            })
        }),
    };
    let recorder = spawn_blocking({
        let server = server.clone();
        move || server.recorder.run(job)
    });
    let Ok((found, place)) = found.await else {
        let failure = fault(recorder).await.map(Failure::from);
        let limit = server.settings.taps;
        let busy = || format!("this node already runs its limit of {limit} taps");
        let failure = failure.unwrap_or_else(|| Failure::new(Reason::Busy, busy()));
        return Err((None, failure));
    };
    let refused = |failure| (Some(found), failure);
    let sound = match command(request, &found) {
        None => Sound::Raw(reader),
        Some(command) => {
            let (encoder, input, output) = Encoder::start(&command, &server.settings)
                .map_err(|why| refused(Failure::new(Reason::EncoderFailed, why)))?;
            Sound::Encoded(
                Box::new(encoder),
                output,
                Feeding(tokio::spawn(feed(reader, input))),
            )
        }
    };
    if linked.await.is_err() {
        let fault = fault(recorder).await;
        let gone = || Failure::new(Reason::PipeWireUnavailable, "the tap ended before it began");
        return Err(refused(fault.map_or_else(gone, Failure::from)));
    }
    Ok(Tap {
        found,
        sound,
        recorder,
        _place: place,
    })
}

/// Waits for the thread with PipeWire.
async fn fault(recorder: JoinHandle<Result<(), Fault>>) -> Option<Fault> {
    match recorder.await {
        Ok(ended) => ended.err(),
        Err(error) => Some(Fault::Unavailable(error.to_string())),
    }
}

/// Writes the samples to the encoder. An encoder that reads no more breaks the span off.
async fn feed(mut samples: Reader, mut input: ChildStdin) -> Account {
    while let Some(block) = samples.next().await {
        if input.write_all(&block).await.is_err() {
            let account = samples.account();
            return Account {
                is_whole: false,
                ..account
            };
        }
    }
    samples.account()
}

/// How a tap ended.
struct Ended {
    /// The client doesn't have the whole sound, and has to learn it.
    is_cut: bool,
    /// For the log.
    words: String,
}

impl Tap {
    /// Sends the sound until its end or until the client leaves, and then ends everything that the
    /// tap started.
    async fn serve(
        self,
        server: &Arc<Server>,
        request: &Request,
        body: &mpsc::Sender<Piece>,
    ) -> Ended {
        let began = Instant::now();
        let mut sent = 0;
        let (account, encoder) = match self.sound {
            Sound::Raw(mut samples) => {
                let header = wav::header(self.found.rate, self.found.channels);
                let mut piece = Some(Bytes::from(header));
                while let Some(bytes) = piece {
                    let count = bytes.len() as u64;
                    if body.send(Ok(bytes)).await.is_err() {
                        break;
                    }
                    sent += count;
                    piece = tokio::select! {
                        piece = samples.next() => piece,
                        () = body.closed() => None,
                    };
                }
                (samples.account(), None)
            }
            Sound::Encoded(mut encoder, mut output, mut feeding) => {
                let mut piece = vec![0; PIECE];
                loop {
                    let read = tokio::select! {
                        read = output.read(&mut piece) => read,
                        () = body.closed() => break,
                    };
                    let Ok(count @ 1..) = read else { break };
                    let bytes = Bytes::copy_from_slice(&piece[..count]);
                    if body.send(Ok(bytes)).await.is_err() {
                        break;
                    }
                    sent += count as u64;
                }
                if body.is_closed() {
                    encoder.kill();
                }
                // An encoder that ended its output before the end of its input leaves the feed
                // behind.
                feeding.0.abort();
                let account = (&mut feeding.0).await.unwrap_or_default();
                (account, Some(encoder.end().await))
            }
        };
        // The samples have no reader now, so the thread ends.
        let fault = fault(self.recorder).await;
        let has_left = body.is_closed();
        server.metrics.ended(request.format, sent, began.elapsed());

        let encoder_failed = encoder
            .as_ref()
            .is_some_and(|ended| ended.status.is_some_and(|status| status > 0));
        if encoder_failed || (fault.is_some() && !has_left) {
            server.metrics.failed(Cause::Encoder);
        }
        let is_cut = (!account.is_whole && !has_left) || encoder_failed;
        let mut words = format!("bytes={sent} discarded={}", account.discarded);
        if account.lost > 0 {
            words += &format!(" lost={}", account.lost);
        }
        if let Some(ended) = encoder {
            let status = ended
                .status
                .map_or("killed".to_string(), |it| it.to_string());
            words += &format!(" encoder={status}");
            if !ended.line.is_empty() {
                words += &format!(" ({})", ended.line);
            }
        }
        words += " ended=";
        words += match (&fault, has_left) {
            (_, true) => "the client left",
            (Some(fault), false) => fault.message(),
            (None, false) if is_cut => "the encoder ended too early",
            (None, false) => "ok",
        };
        Ended { is_cut, words }
    }
}

/// Writes what became of a tap. Its id is also in the name of its stream in PipeWire.
fn line(id: &str, request: &Request, found: &Found, arrived: Instant, ended: &str) {
    let begins = request.begins();
    let span = match request.length() {
        Some(length) => format!("{begins:?},{:?}", begins + length),
        None => format!("{begins:?}"),
    };
    log::line(&format!(
        "audio-capture: tap {id} target={} node={} format={} rate={} channels={} span={span} \
         seconds={:.3} {ended}",
        request.node,
        found.id,
        request.format.name(),
        found.rate,
        found.channels,
        arrived.elapsed().as_secs_f64(),
    ));
}

/// A new id for a tap.
fn id() -> String {
    let mut bytes = [0; 8];
    let _ = rustix::rand::getrandom(&mut bytes, rustix::rand::GetRandomFlags::empty());
    format!("{:016x}", u64::from_be_bytes(bytes))
}
