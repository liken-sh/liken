//! The room of an evening. One driver goes through the recording and hands every event to its
//! place, and between two of them everything runs until it waits.

use std::collections::{BTreeMap, BTreeSet};
use std::hash::{DefaultHasher, Hash, Hasher};
use std::io;
use std::pin::Pin;
use std::sync::{Arc, Mutex, PoisonError};
use std::task::{Context, Poll, ready};
use std::time::Duration;

use bytes::Bytes;
use futures::{StreamExt, stream};
use http::{Request, Response};
use http_body_util::{BodyExt, Empty, StreamBody};
use hyper::body::{Frame, Incoming};
use hyper_util::rt::TokioIo;
use recording::{
    MidiClock, Mixer as Desk, Recorder, Recording, Sequencer, Song, Studio, Synthesizer,
};
use serde_json::Value;
use studio_control::cluster::Cluster;
use studio_control::control::{Connections, Served, run};
use studio_control::fake_api::{Answer, End, FakeApi};
use studio_control::feeds::http::{Client, Stream};
use studio_control::feeds::meters::{self, Attempt, Mixer};
use studio_control::keyboard::Node;
use studio_control::now::Clock;
use studio_control::requests::PRESS_TIME;
use studio_control::time::Time;
use tokio::io::{AsyncRead, ReadBuf, duplex};
use tokio::sync::{Notify, mpsc, oneshot};
use tokio::time::{Instant, sleep, sleep_until};
use tower::service_fn;

use crate::judge::{
    Asked, CLOSE, Requests, certain, compare, difference, ids_in, is_close, settled,
};
use crate::tape::Event;

/// How long an evening goes on after its end, at most.
const LEAVES: Duration = Duration::from_secs(10);

/// The events of one connection, which can come before control opens it.
struct Line {
    into: mpsc::UnboundedSender<Event>,
    from: Option<mpsc::UnboundedReceiver<Event>>,
}

/// What control and the driver share.
struct Held {
    began: Instant,
    start: i64,
    writes: Requests,
    asks: Requests,
    answers: BTreeMap<u64, Event>,
    dials: Requests,
    nodes: Requests,
    lines: BTreeMap<u64, Line>,
    /// The state of the API server, and of the network to it.
    api: Event,
    network: Event,
    is_down: bool,
    /// Each kind that somebody was refused so far.
    refuses: BTreeSet<String>,
    /// When the watches ended last.
    ended: i64,
    /// The IDs of the recording, and those that control made instead.
    ids: Vec<(String, String)>,
    allowed: Vec<(i64, u64, Vec<u16>)>,
    faults: Vec<String>,
}

#[derive(Clone)]
struct Room(Arc<Mutex<Held>>, FakeApi);

impl Room {
    fn held<R>(&self, act: impl FnOnce(&mut Held) -> R) -> R {
        act(&mut self.0.lock().unwrap_or_else(PoisonError::into_inner))
    }

    fn now(&self) -> i64 {
        self.held(|held| held.now())
    }

    /// Answers a request to the API server.
    async fn api(self, request: Request<kube::client::Body>) -> io::Result<Answer> {
        let refuses = || io::Error::from(io::ErrorKind::ConnectionRefused);
        let path = request.uri().path().to_owned();
        let is_for = |names: &[String]| {
            let mut parts = path.split('/').filter(|part| !part.is_empty());
            parts.any(|part| names.iter().any(|name| name == part))
        };
        if request.method() == http::Method::GET {
            let (api, network, is_down) =
                self.held(|held| (held.api.clone(), held.network.clone(), held.is_down));
            let names = |value: &Value| vec![value.as_str().unwrap_or("-").to_owned()];
            if is_down || !network.error.is_empty() {
                return Err(refuses());
            } else if is_for(&api.unanswered) {
                std::future::pending::<()>().await;
            } else if is_for(&api.missing) {
                return Ok(status(404, "NotFound"));
            } else if is_for(&api.forbidden) || is_for(&names(&network.refused)) {
                return Ok(status(403, "Forbidden"));
            }
            return self.1.serve(request).await;
        }

        let (parts, body) = request.into_parts();
        let body = body.collect().await.map_err(io::Error::other)?.to_bytes();
        let body = String::from_utf8_lossy(&body);
        let asked = Asked {
            method: parts.method.as_str(),
            path: parts.uri.path(),
            query: parts.uri.query().unwrap_or_default(),
            body: &body,
        };
        let mut line = self
            .held(|held| {
                let now = held.now();
                let Some(write) = held.writes.take(now, |event| asked.fits(event)) else {
                    let what = format!(
                        "a write that isn't in the recording: {} {path} {body}",
                        asked.method
                    );
                    held.fault(what);
                    return None;
                };
                if std::env::var_os("WRITES").is_some() {
                    println!("write {} {} {}", now - held.start, write.id, body);
                }
                held.is_on_time("write", &write);
                let ids = ids_in(&write.body).into_iter().zip(ids_in(&body));
                let ids = ids.map(|(want, got)| (want.to_owned(), got.to_owned()));
                held.ids.extend(ids);
                held.line(write.id)
            })
            .ok_or_else(refuses)?;
        let Some(answer) = line.recv().await else {
            return std::future::pending().await;
        };
        if answer.status == 0 {
            return Err(refuses());
        }
        let body = self.held(|held| held.translated(&answer.body));
        Ok(json(answer.status, body))
    }

    /// Connects to a program.
    async fn connect(self, address: String) -> io::Result<Box<dyn Stream>> {
        let refused = self.held(|held| {
            let now = held.now();
            let next = held.asks.closest(now, |event| event.host == address)?;
            let answer = held.answers.get(&next.id)?;
            let is_refused = !answer.error.is_empty() && !answer.given_up;
            is_refused.then_some(next.id)
        });
        if let Some(id) = refused {
            let ask = self.held(|held| {
                let now = held.now();
                held.asks.take(now, |event| event.id == id)
            });
            self.held(|held| held.is_on_time("request", &ask.unwrap()));
            return Err(io::ErrorKind::ConnectionRefused.into());
        }
        let (near, far) = duplex(1 << 20);
        let service = hyper::service::service_fn(move |request| {
            self.clone().program(address.clone(), request)
        });
        tokio::spawn(async move {
            let _ = hyper::server::conn::http1::Builder::new()
                .serve_connection(TokioIo::new(far), service)
                .await;
        });
        Ok(Box::new(near))
    }

    async fn program(
        self,
        host: String,
        request: Request<Incoming>,
    ) -> io::Result<Response<http_body_util::combinators::UnsyncBoxBody<Bytes, io::Error>>> {
        let (parts, body) = request.into_parts();
        let body = body.collect().await.map_err(io::Error::other)?.to_bytes();
        let body = String::from_utf8_lossy(&body);
        let asked = Asked {
            method: parts.method.as_str(),
            path: parts.uri.path(),
            query: parts.uri.query().unwrap_or_default(),
            body: &body,
        };
        let mut line = self
            .held(|held| {
                let now = held.now();
                let Some(ask) = held
                    .asks
                    .take(now, |event| event.host == host && asked.fits(event))
                else {
                    held.fault(format!(
                        "a request that isn't in the recording: {} {host}{} {body}",
                        asked.method, parts.uri
                    ));
                    return None;
                };
                held.is_on_time("request", &ask);
                held.line(ask.id)
            })
            .ok_or(io::ErrorKind::ConnectionReset)?;
        let Some(answer) = line.recv().await else {
            return std::future::pending().await;
        };
        if answer.status == 0 {
            if answer.given_up {
                std::future::pending::<()>().await;
            }
            return Err(io::ErrorKind::ConnectionReset.into());
        }
        let parts = stream::unfold(Some(line), |line| async move {
            let mut line = line?;
            match line.recv().await {
                Some(event) if event.kind == "part" => {
                    Some((Ok(Frame::data(event.data.into())), Some(line)))
                }
                Some(event) if event.error == "EOF" => None,
                Some(_) => Some((Err(io::ErrorKind::ConnectionReset.into()), None)),
                None => std::future::pending().await,
            }
        });
        let answered = Response::builder().status(answer.status);
        Ok(answered
            .body(StreamBody::new(parts.boxed()).boxed_unsync())
            .unwrap())
    }

    /// Opens the socket to a mixer.
    fn mixer(self, address: &str) -> io::Result<Box<dyn Mixer>> {
        self.held(|held| {
            let now = held.now();
            let Some(dial) = held.dials.take(now, |event| event.address == address) else {
                held.fault(format!("a mixer that isn't in the recording: {address}"));
                return Err(io::ErrorKind::NotFound.into());
            };
            held.is_on_time("mixer", &dial);
            if !dial.error.is_empty() {
                return Err(io::ErrorKind::NotFound.into());
            }
            let line = held.line(dial.id).unwrap();
            Ok(Box::new(Socket(tokio::sync::Mutex::new(line))) as Box<dyn Mixer>)
        })
    }

    fn keyboard(&self) -> Vec<Box<dyn Node>> {
        self.held(|held| {
            let now = held.now();
            let node = held.nodes.take(now, |event| event.at <= now + CLOSE);
            let Some(node) = node.filter(|node| node.kind == "node") else {
                return vec![];
            };
            held.is_on_time("keyboard", &node);
            let line = held.line(node.id).unwrap();
            let node = Keys {
                id: node.id,
                line,
                room: self.clone(),
            };
            vec![Box::new(node) as Box<dyn Node>]
        })
    }
}

impl Held {
    fn now(&self) -> i64 {
        self.start + i64::try_from(self.began.elapsed().as_nanos()).unwrap()
    }

    fn fault(&mut self, what: String) {
        let after = Duration::from_nanos((self.now() - self.start).unsigned_abs());
        self.faults.push(format!("after {after:?}: {what}"));
    }

    fn is_on_time(&mut self, what: &str, event: &Event) {
        let late = self.now() - event.at;
        if late.abs() > CLOSE {
            let late = late / 1_000_000;
            self.fault(format!(
                "the {what} {} {}{} came {late} ms after the recorded one",
                event.method, event.host, event.path
            ));
        }
    }

    fn line(&mut self, id: u64) -> Option<mpsc::UnboundedReceiver<Event>> {
        self.lines.entry(id).or_insert_with(Line::new).from.take()
    }

    fn translated(&self, text: &str) -> String {
        let mut text = text.to_owned();
        for (want, got) in &self.ids {
            text = text.replace(want, got);
        }
        text
    }
}

impl Line {
    fn new() -> Self {
        let (into, from) = mpsc::unbounded_channel();
        Self {
            into,
            from: Some(from),
        }
    }
}

fn json(status: u16, body: String) -> Answer {
    let body = http_body_util::Full::new(Bytes::from(body)).map_err(|never| match never {});
    let answer = Response::builder()
        .status(status)
        .header("content-type", "application/json");
    answer.body(body.boxed_unsync()).unwrap()
}

fn status(code: u16, reason: &str) -> Answer {
    let body =
        serde_json::json!({"kind": "Status", "status": "Failure", "reason": reason, "code": code});
    json(code, body.to_string())
}

/// A mixer that sends what it sent in the recording.
struct Socket(tokio::sync::Mutex<mpsc::UnboundedReceiver<Event>>);

impl Mixer for Socket {
    fn send<'a>(&'a self, _packet: &'a [u8]) -> Attempt<'a, ()> {
        Box::pin(async { Ok(()) })
    }

    fn receive<'a>(&'a self, packet: &'a mut [u8]) -> Attempt<'a, usize> {
        Box::pin(async {
            match self.0.lock().await.recv().await {
                Some(event) if event.kind == "packet" => {
                    packet[..event.data.len()].copy_from_slice(&event.data);
                    Ok(event.data.len())
                }
                Some(_) => Err(io::ErrorKind::ConnectionRefused.into()),
                None => std::future::pending().await,
            }
        })
    }
}

struct Keys {
    id: u64,
    line: mpsc::UnboundedReceiver<Event>,
    room: Room,
}

impl AsyncRead for Keys {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        into: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        match ready!(self.line.poll_recv(context)) {
            Some(event) if event.kind == "keys" => {
                into.put_slice(&event.data);
                Poll::Ready(Ok(()))
            }
            // ENODEV
            Some(_) => Poll::Ready(Err(io::Error::from_raw_os_error(19))),
            None => Poll::Pending,
        }
    }
}

impl Node for Keys {
    fn allow(&self, codes: &[u16]) -> io::Result<()> {
        let mut codes = codes.to_vec();
        codes.sort_unstable();
        self.room.held(|held| {
            let now = held.now();
            held.allowed.push((now, self.id, codes));
        });
        Ok(())
    }
}

/// Lets everything run that doesn't wait for a time.
async fn settle() {
    for _ in 0..80 {
        tokio::task::yield_now().await;
    }
}

/// What comes first of what happens at the same moment. The recording doesn't tell, because
/// Go runs the parts of control in any order.
#[derive(Clone, Copy, PartialEq)]
enum Order {
    /// Control reads each event before the next one happens.
    OneByOne,
    /// Control reads what the programs say at a moment as a whole.
    Together,
    /// The programs say something before a timer of control ends.
    BeforeTimers,
    /// The programs and the API server come one after the other by chance, with a seed.
    ByChance(u64),
}

impl Order {
    /// Returns a number below another one, which is always the same for a place.
    fn chance(self, place: impl Hash, below: u64) -> u64 {
        let mut hash = DefaultHasher::new();
        if let Self::ByChance(seed) = self {
            (seed, place).hash(&mut hash);
        }
        hash.finish() % below
    }

    /// Puts the events of each moment in another order. What one program says stays in its
    /// own order, and so does what the watch of one kind says.
    fn arrange(self, events: &mut [Event]) {
        let is_free = |event: &Event| matches!(&*event.kind, "part" | "answer" | "object");
        for group in
            events.chunk_by_mut(|one, next| is_free(one) && is_free(next) && one.at == next.at)
        {
            group.sort_by_key(|event| self.chance((event.at, event.id, &event.resource), 1 << 40));
        }
    }
}

/// Plays an evening, and returns what differs. One of the orders has to agree.
pub fn play(events: &[Event]) -> Vec<String> {
    let tries = std::env::var("TRIES").map_or(0, |tries| tries.parse().unwrap());
    let orders = [Order::OneByOne, Order::Together, Order::BeforeTimers];
    let mut faults = vec![];
    for order in orders.into_iter().chain((0..tries).map(Order::ByChance)) {
        let found = play_in(order, events);
        if found.is_empty() {
            return found;
        }
        faults.extend(found);
    }
    faults
}

fn play_in(order: Order, events: &[Event]) -> Vec<String> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_time()
        .start_paused(true)
        .build()
        .unwrap();
    runtime.block_on(evening(order, events.to_vec()))
}

async fn evening(order: Order, mut events: Vec<Event>) -> Vec<String> {
    let begin = events[0].clone();
    let began = Instant::now();
    let api = FakeApi::new();
    api.define::<Recorder>();
    api.define::<Recording>();
    api.define::<Studio>();
    api.define::<Desk>();
    api.define::<Synthesizer>();
    api.define::<Song>();
    api.define::<Sequencer>();
    api.define::<MidiClock>();
    let room = Room(
        Arc::new(Mutex::new(Held {
            began,
            start: begin.at,
            writes: Requests::of(&events, "write"),
            asks: Requests::of(&events, "ask"),
            answers: events
                .iter()
                .filter(|event| event.kind == "answer")
                .map(|event| (event.id, event.clone()))
                .collect(),
            dials: Requests::of(&events, "dial"),
            nodes: Requests::of_either(&events, "node", "no-node"),
            lines: BTreeMap::new(),
            api: Event::default(),
            network: Event::default(),
            is_down: false,
            refuses: BTreeSet::new(),
            ended: 0,
            ids: vec![],
            allowed: vec![],
            faults: vec![],
        })),
        api,
    );
    let first = events.iter().position(|event| {
        event.kind != "begin"
            && event.by != "start"
            && event.kind != "api"
            && event.kind != "network"
    });
    let (before, after) = events.split_at_mut(first.unwrap());
    if let Order::ByChance(_) = order {
        order.arrange(after);
    }
    before.iter().for_each(|event| room.happen(event));

    let to = room.clone();
    let cluster =
        Cluster::over(service_fn(move |request| to.clone().api(request))).limited(PRESS_TIME);
    let to = room.clone();
    let programs = Client::new(Arc::new(move |address| {
        Box::pin(to.clone().connect(address))
    }));
    let to = room.clone();
    let mixers: meters::Dial = Arc::new(move |endpoint| {
        let to = to.clone();
        Box::pin(async move { to.mixer(&format!("{}:{}", endpoint.host, endpoint.port)) })
    });
    let to = room.clone();
    let start = begin.at;
    let logs = Arc::new(Mutex::new(vec![]));
    let log = Arc::clone(&logs);
    let served = Arc::new(Served::new(programs.clone()));
    let with = Connections {
        cluster,
        programs,
        mixers,
        keyboard: Arc::new(move || Box::pin(std::future::ready(to.keyboard()))),
        clock: Clock::new(move || {
            Time::from_nanoseconds(start + i64::try_from(began.elapsed().as_nanos()).unwrap())
        }),
        log: Arc::new(move |line| log.lock().unwrap().push(line)),
    };
    let end = Arc::new(Notify::new());
    let ended = Arc::clone(&end);
    let to = Arc::clone(&served);
    let (gone, is_gone) = oneshot::channel();
    let (namespace, name) = (begin.namespace.clone(), begin.name.clone());
    tokio::spawn(async move {
        run(with, (&namespace, &name), to, ended.notified()).await;
        let _ = gone.send(());
    });

    let lines = Arc::new(Mutex::new(vec![]));
    let screen = served
        .answer_one(&Request::get("/screen").body(Empty::<Bytes>::new()).unwrap())
        .await;
    let (into, clock) = (Arc::clone(&lines), room.clone());
    tokio::spawn(async move {
        let mut screen = screen.into_body();
        while let Some(Ok(line)) = screen.frame().await {
            let line = String::from_utf8(line.into_data().unwrap().to_vec()).unwrap();
            into.lock().unwrap().push((clock.now(), line));
        }
    });
    settle().await;

    let mut fetched = BTreeMap::new();
    for (index, event) in after.iter().enumerate() {
        let mut at = began + Duration::from_nanos((event.at - start).unsigned_abs());
        let is_early = match order {
            Order::BeforeTimers => event.kind == "part",
            // The whole moment is early, or nothing of it.
            Order::ByChance(_) => {
                matches!(&*event.kind, "part" | "object") && order.chance(event.at, 3) == 0
            }
            _ => false,
        };
        if is_early {
            at -= Duration::from_millis(1);
        }
        if at > Instant::now() {
            sleep_until(at).await;
            settle().await;
        }
        match event.kind.as_str() {
            "fetch" => {
                let (served, uri) = (
                    Arc::clone(&served),
                    format!("{}?{}", event.path, event.query),
                );
                let request = Request::builder().method(event.method.as_str()).uri(uri);
                let request = request.body(Empty::<Bytes>::new()).unwrap();
                let answer = tokio::spawn(async move {
                    let answer = served.answer_one(&request).await;
                    let status = answer.status().as_u16();
                    let body = answer.into_body().collect().await;
                    (status, body.map(|body| body.to_bytes()).unwrap_or_default())
                });
                fetched.insert(event.id, answer);
            }
            "fetched" => {
                let (status, body) = fetched.remove(&event.id).unwrap().await.unwrap();
                let read = |text: &[u8]| {
                    serde_json::from_slice(text)
                        .unwrap_or(Value::String(String::from_utf8_lossy(text).into()))
                };
                let (want, got) = (read(event.body.as_bytes()), read(&body));
                if event.error.is_empty() && (status != event.status || !is_close(&want, &got)) {
                    let found = difference("", &want, &got).join("; ");
                    room.held(|held| {
                        held.fault(format!(
                            "want the status {}, got {status}: {found}",
                            event.status
                        ))
                    });
                }
            }
            "end" => end.notify_one(),
            "log" | "line" | "allow" | "sent" | "write" | "ask" | "dial" | "node" | "no-node" => {
                continue;
            }
            _ => room.happen(event),
        }
        let is_joined = |next: &Event| next.kind == "part" && next.at == event.at;
        match order {
            Order::Together
                if event.kind == "part" && after.get(index + 1).is_some_and(is_joined) => {}
            Order::ByChance(_) if event.kind != "end" => {
                for _ in 0..[0, 1, 2, 4, 8, 16, 80][order.chance(index, 7) as usize] {
                    tokio::task::yield_now().await;
                }
            }
            _ => settle().await,
        }
    }
    tokio::select! {
        _ = is_gone => {}
        () = sleep(LEAVES) => room.held(|held| held.fault("control doesn't end".to_owned())),
    }

    let mut faults = room.held(|held| {
        let mut faults = std::mem::take(&mut held.faults);
        for (kind, left) in [
            ("write", &held.writes),
            ("request", &held.asks),
            ("mixer", &held.dials),
        ] {
            for event in left.left() {
                let after = Duration::from_nanos((event.at - start).unsigned_abs());
                faults.push(format!(
                    "want a {kind} after {after:?}: {} {}{}{} {}",
                    event.method, event.host, event.path, event.address, event.body
                ));
            }
        }
        let recorded = events.iter().filter(|event| event.kind == "allow");
        let want: Vec<_> = recorded
            .map(|event| {
                let mut keys = event.keys.clone().unwrap_or_default();
                keys.sort_unstable();
                (event.at, event.id, keys)
            })
            .collect();
        let (want, got) = (
            last_of_each(want),
            last_of_each(std::mem::take(&mut held.allowed)),
        );
        if want != got {
            let same = want
                .iter()
                .zip(&got)
                .take_while(|(want, got)| want == got)
                .count();
            faults.push(format!(
                "the {same}. keys of the kernel: want {:?}, got {:?}",
                want.get(same),
                got.get(same)
            ));
        }
        faults
    });
    let recorded = events.iter().filter(|event| event.kind == "line");
    let want = settled(recorded.map(|event| (event.at, event.text.clone())));
    let got = settled(std::mem::take(&mut *lines.lock().unwrap()));
    let broken = |event: &&Event| event.kind == "watch-end" || event.kind == "down" && event.down;
    let breaks: Vec<_> = events.iter().filter(broken).map(|event| event.at).collect();
    let (want, got) = (certain(start, &breaks, want), certain(start, &breaks, got));
    let last = events.last().unwrap().at;
    let got: Vec<_> = got
        .into_iter()
        .filter(|(at, _)| *at <= last + CLOSE)
        .collect();
    faults.splice(0..0, compare(start, &want, &got));
    if std::env::var_os("LOGS").is_some() && !faults.is_empty() {
        faults.extend(
            logs.lock()
                .unwrap()
                .iter()
                .map(|line| format!("log: {line}")),
        );
    }
    faults
}

/// The keys that the kernel sends after each moment in which they changed.
fn last_of_each(allowed: Vec<(i64, u64, Vec<u16>)>) -> Vec<(u64, Vec<u16>)> {
    let mut last: Vec<(i64, u64, Vec<u16>)> = vec![];
    for next in allowed {
        last.pop_if(|last| last.1 == next.1 && next.0 - last.0 < CLOSE);
        last.push(next);
    }
    let mut last: Vec<_> = last.into_iter().map(|(_, id, keys)| (id, keys)).collect();
    last.dedup();
    last
}

/// Takes away what no API server keeps. A test in Go could put it into its fake one.
fn without_nulls(value: &mut Value) {
    match value {
        Value::Object(fields) => {
            fields.retain(|_, field| !field.is_null());
            fields.values_mut().for_each(without_nulls);
        }
        Value::Array(values) => values.iter_mut().for_each(without_nulls),
        _ => {}
    }
}

impl Room {
    /// Does what happened next.
    fn happen(&self, event: &Event) {
        match event.kind.as_str() {
            "begin" => {}
            "object" => {
                let what = match event.verb.as_str() {
                    "ADDED" => "ADDED",
                    "DELETED" => "DELETED",
                    _ => "MODIFIED",
                };
                let object = self.held(|held| held.translated(&event.object.to_string()));
                let mut object = serde_json::from_str(&object).unwrap();
                without_nulls(&mut object);
                self.1.follow(&event.resource, what, object);
            }
            "api" => {
                self.1.freeze(event.frozen);
                self.1.delay_watches(Duration::from_nanos(event.delay));
                self.held(|held| {
                    held.refuses
                        .extend(event.missing.iter().chain(&event.forbidden).cloned());
                    held.api = event.clone();
                });
            }
            "network" => self.held(|held| {
                held.refuses
                    .extend(event.refused.as_str().map(str::to_owned));
                held.network = event.clone();
            }),
            "down" => {
                self.held(|held| held.is_down = event.down);
                if event.down {
                    self.1.end_watches(End::Broken);
                }
            }
            "watch-end" => {
                // The refusal of a list is the end of its watch too.
                let is_refused = self
                    .held(|held| held.refuses.contains(&event.resource) || held.ended == event.at);
                if !is_refused {
                    self.held(|held| held.ended = event.at);
                    self.1.end_watches(End::Broken);
                }
            }
            "reach" => {}
            // The rest belongs to a connection.
            _ => self.held(|held| {
                let line = held.lines.entry(event.id).or_insert_with(Line::new);
                // Control can have left the connection.
                let _ = line.into.send(event.clone());
            }),
        }
    }
}
