//! An API server for tests. It is in the test's process and has no sockets, so with
//! tokio's paused time (`#[tokio::test(start_paused = true)]`) an outage of an hour takes
//! no time.
//!
//! It answers as the real one does: each write gives an object a new `resourceVersion`, a
//! patch can name the version or the UID that it expects, the status is a subresource, and
//! a watch sends each change after the version that it asks for. The methods of
//! [`FakeApi`] change objects as other people and programs do, and
//! [`FakeApi::answer`] and the methods after it make it fail.
//! `tests/cluster/requests.rs` begins with an example.

mod serve;
mod store;

pub use serve::Answer;

use crate::cluster::Cluster;
use recording::Object;
use serde_json::Value;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;
use store::Store;
use tokio::sync::watch;
use tokio::time::Instant;
use tower::service_fn;

/// A request, as the API server got it.
#[derive(Debug, Clone, PartialEq)]
pub struct Asked {
    pub at: Instant,
    pub method: String,
    pub path: String,
    pub query: String,
    /// `null` without one.
    pub body: Value,
}

impl Asked {
    pub fn is_watch(&self) -> bool {
        self.query.split('&').any(|part| part == "watch=true")
    }

    /// Whether it reads all objects of a kind.
    pub fn is_list(&self) -> bool {
        self.method == "GET" && !self.is_watch() && self.query.contains("limit=")
    }

    pub fn is_write(&self) -> bool {
        self.method != "GET"
    }

    /// Whether it is about the kind, with or without a name.
    pub fn is_for<T: Object>(&self) -> bool {
        self.path.split('/').any(|part| part == T::PLURAL)
    }

    /// The value of a parameter, without its percent signs decoded.
    pub fn parameter(&self, name: &str) -> Option<&str> {
        self.query
            .split('&')
            .filter_map(|part| part.split_once('='))
            .find_map(|(key, value)| (key == name).then_some(value))
    }
}

/// What the API server does with a request.
#[derive(Debug, Clone, PartialEq)]
pub enum Reply {
    /// What it always does.
    Usual,
    /// The same, after a while. A write is carried out at the end of it.
    Late(Duration),
    /// It takes the request and never answers. Nothing is carried out.
    Never,
    /// It carries out the request, and the answer gets lost.
    Lost,
    /// It carries out the request, and only the beginning of the answer comes.
    Half,
    /// The connection breaks before an answer.
    Broken,
    /// It refuses the request.
    Refused {
        status: u16,
        reason: &'static str,
        message: String,
    },
    /// It refuses the request after a while.
    RefusedLate(Duration, u16),
}

impl Reply {
    pub fn refused(status: u16) -> Self {
        let reason = match status {
            403 => "Forbidden",
            404 => "NotFound",
            409 => "Conflict",
            410 => "Expired",
            422 => "Invalid",
            429 => "TooManyRequests",
            503 => "ServiceUnavailable",
            _ => "InternalError",
        };
        Self::Refused {
            status,
            reason,
            message: format!("the request was refused with {status}"),
        }
    }
}

/// How the API server ends the open watches.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum End {
    /// As it does after some minutes.
    Closed,
    /// The connection breaks.
    Broken,
}

type Judge = Box<dyn FnMut(&Asked) -> Reply + Send>;

struct State {
    store: Store,
    asked: Vec<Asked>,
    judge: Judge,
    /// Each end of all watches adds one, and says how.
    ends: (u64, End),
    open: usize,
    /// How long a change takes to a watch.
    delay: Duration,
    frozen: bool,
    began: Instant,
}

/// The API server. Clones are the same one.
#[derive(Clone)]
pub struct FakeApi {
    state: Arc<Mutex<State>>,
    /// Wakes the open watches.
    news: watch::Sender<()>,
}

impl Default for FakeApi {
    fn default() -> Self {
        Self::new()
    }
}

impl FakeApi {
    /// An API server without any kinds. It answers 404 for a kind that no
    /// [`FakeApi::define`] added.
    pub fn new() -> Self {
        Self {
            state: Arc::new(Mutex::new(State {
                store: Store::default(),
                asked: Vec::new(),
                judge: Box::new(|_| Reply::Usual),
                ends: (0, End::Closed),
                open: 0,
                delay: Duration::ZERO,
                frozen: false,
                began: Instant::now(),
            })),
            news: watch::Sender::new(()),
        }
    }

    /// A client for it.
    pub fn cluster(&self) -> Cluster {
        let api = self.clone();
        Cluster::over(service_fn(move |request| {
            let api = api.clone();
            async move { api.serve(request).await }
        }))
    }

    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Changes something, and wakes the watches.
    fn change<R>(&self, act: impl FnOnce(&mut State) -> R) -> R {
        let result = act(&mut self.state());
        self.news.send_replace(());
        result
    }

    /// The time of the API server. It starts at the same moment in each test, and goes on
    /// with tokio's time.
    pub fn now(&self) -> jiff::Timestamp {
        self.state().now()
    }

    /// Installs a kind.
    pub fn define<T: Object>(&self) {
        self.state().store.define::<T>();
    }

    /// Removes a kind with all its objects. The API server deletes the objects first and
    /// then closes their watches.
    pub fn undefine<T: Object>(&self) {
        self.change(|state| {
            state.store.undefine(T::PLURAL);
            state.ends = (state.ends.0 + 1, End::Closed);
        });
    }

    /// The kind has no such field, as `spec.clock.loop` in an older CRD. What somebody
    /// writes there is lost.
    pub fn prune<T: Object>(&self, field: &str) {
        self.state().store.prune(T::PLURAL, field);
    }

    /// Creates an object, or replaces all but its metadata. It returns the object as it is
    /// stored.
    pub fn put<T: Object>(&self, object: impl serde::Serialize) -> Value {
        let object = serde_json::to_value(object).expect("the object of a test is JSON");
        self.change(|state| {
            let now = state.now();
            state.store.put(T::PLURAL, object, &now)
        })
    }

    /// Stores an object with all its metadata, for the replay of what another API server had.
    /// `what` is the kind of the event, such as `ADDED`.
    pub fn follow(&self, plural: &str, what: &'static str, object: Value) {
        self.change(|state| state.store.follow(plural, what, object));
    }

    /// Changes an object as a person or another program does.
    pub fn edit<T: Object>(&self, namespace: &str, name: &str, act: impl FnOnce(&mut Value)) {
        self.change(|state| {
            let mut object = state
                .store
                .get(T::PLURAL, namespace, name)
                .unwrap_or_else(|| panic!("no {} {namespace}/{name}", T::KIND));
            act(&mut object);
            state.store.replace(T::PLURAL, object);
        });
    }

    /// Deletes an object. One with a finalizer stays, with a `deletionTimestamp`.
    pub fn delete<T: Object>(&self, namespace: &str, name: &str) {
        self.change(|state| {
            let now = state.now();
            state.store.delete(T::PLURAL, namespace, name, &now);
        });
    }

    /// Starts to delete a namespace. Nobody can create an object in it any more.
    pub fn terminate(&self, namespace: &str) {
        self.state().store.terminating.insert(namespace.to_string());
    }

    /// The object as it is stored.
    pub fn get<T: Object>(&self, namespace: &str, name: &str) -> Option<Value> {
        self.state().store.get(T::PLURAL, namespace, name)
    }

    /// Every request so far, in order.
    pub fn asked(&self) -> Vec<Asked> {
        self.state().asked.clone()
    }

    /// The requests so far that wanted to write, in order.
    pub fn writes(&self) -> Vec<Asked> {
        self.asked().into_iter().filter(Asked::is_write).collect()
    }

    /// Decides about each request from now on.
    pub fn answer(&self, judge: impl FnMut(&Asked) -> Reply + Send + 'static) {
        self.state().judge = Box::new(judge);
    }

    /// Answers each request as usual again.
    pub fn recover(&self) {
        self.answer(|_| Reply::Usual);
    }

    /// Breaks every connection, and refuses new ones, until [`FakeApi::recover`].
    pub fn go_down(&self) {
        self.answer(|_| Reply::Broken);
        self.end_watches(End::Broken);
    }

    /// Ends every open watch.
    pub fn end_watches(&self, end: End) {
        self.change(|state| state.ends = (state.ends.0 + 1, end));
    }

    /// How many watches are open.
    pub fn open_watches(&self) -> usize {
        self.state().open
    }

    /// Sends a line on every open watch, for example an `ERROR` event, and leaves them
    /// open.
    pub fn send_line(&self, line: &str) {
        self.change(|state| state.store.say(line));
    }

    /// Tells every open watch the present version, as the API server does each minute.
    pub fn bookmark(&self) {
        self.change(|state| state.store.bookmark());
    }

    /// Forgets the changes so far. A watch from an older version is answered with `410`.
    pub fn compact(&self) {
        self.state().store.compact();
    }

    /// How long each change takes to a watch from now on.
    pub fn delay_watches(&self, delay: Duration) {
        self.state().delay = delay;
    }

    /// Keeps the watches open and sends no change, as a connection does that lost its
    /// network.
    pub fn freeze(&self, frozen: bool) {
        self.change(|state| state.frozen = frozen);
    }
}

impl State {
    fn now(&self) -> jiff::Timestamp {
        let start = jiff::Timestamp::from_second(1_798_000_000).expect("a time in 2026");
        start + self.began.elapsed()
    }
}
