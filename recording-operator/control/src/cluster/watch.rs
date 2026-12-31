//! The objects of a kind as the API server last showed them.

use super::failure::causes;
use super::failure_log::{FailureLog, STEADY};
use super::pace::Pace;
use super::watched::{Watched, resource_of};
use super::{Cluster, Failure};
use futures::StreamExt;
use http::{Request, Response};
use http_body_util::BodyExt;
use kube::client::Body;
use kube::runtime::reflector::{self, store::Writer};
use kube::runtime::watcher::{self, Event};
use recording::Object;
use std::collections::BTreeMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;
use tokio::task::AbortHandle;
use tokio::time::{Instant, sleep, timeout};
use tower::{BoxError, service_fn};

/// How long a watch request can go unanswered before the objects count as out of date. The
/// API server answers a watch at once, also when nothing changes.
const ANSWER_TIME: Duration = Duration::from_secs(3);

/// When an unanswered request is given up, because its answer can be lost although the API
/// server works again. It is much longer than `ANSWER_TIME`, so that an API server that is
/// only slow doesn't get the same request again and again.
const OPEN_LIMIT: Duration = Duration::from_secs(30);

/// How long the API server has to say that a kind is missing while the watch has objects of
/// it. An API server that starts can lack a kind for a moment.
const MISSING_AFTER: Duration = Duration::from_secs(5 * 60);

/// How long the time of `Options::recheck_at_first` applies.
const AT_FIRST: Duration = Duration::from_secs(60);

/// Which objects a watch has.
#[derive(Debug, Clone, Default)]
pub struct Selection {
    /// Empty for every namespace, and for a kind of the whole cluster.
    pub namespace: String,
    /// The name of the only object.
    pub name: Option<String>,
}

impl Selection {
    pub fn namespace(namespace: &str) -> Self {
        Self {
            namespace: namespace.to_string(),
            name: None,
        }
    }

    pub fn everywhere() -> Self {
        Self::default()
    }
}

/// When a kind counts as missing, instead of as a watch that fails.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Absent {
    /// Never. The cluster has to have the kind.
    #[default]
    Never,
    /// When no CRD defines it.
    Missing,
    /// Also when the pod may not read it, because its Role can come later.
    MissingOrForbidden,
}

impl Absent {
    fn is(self, status: u16) -> bool {
        match self {
            Self::Never => false,
            Self::Missing => status == 404,
            Self::MissingOrForbidden => status == 404 || status == 403,
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct Options {
    pub absent: Absent,
    /// How often a missing kind is looked for. No event says that somebody installed it.
    pub recheck: Duration,
    /// The same during the first minute, when a kind or a Role often comes a moment after
    /// the pod.
    pub recheck_at_first: Duration,
    /// Go on with the last objects while a watch fails, unless the API server refuses it.
    /// Only for what a screen shows, and never for what decides about a write.
    pub trusts_old_objects: bool,
}

impl Default for Options {
    fn default() -> Self {
        Self {
            absent: Absent::Never,
            recheck: Duration::from_secs(5 * 60),
            recheck_at_first: Duration::from_secs(5 * 60),
            trusts_old_objects: false,
        }
    }
}

/// What a watch knows about its kind.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Seen {
    /// The watch is behind, or it hasn't read the kind yet. Nobody may write from what it
    /// showed last.
    Unknown,
    /// The cluster doesn't have the kind, or the pod may not read it.
    Missing,
    There,
}

/// A watch of a kind, until it is dropped.
pub struct Watch<T: Object> {
    store: reflector::Store<Watched<T>>,
    shared: Arc<Shared>,
    task: AbortHandle,
}

impl<T: Object> Drop for Watch<T> {
    fn drop(&mut self) {
        self.task.abort();
    }
}

impl<T: Object> Watch<T> {
    /// Starts a watch. `changed` runs after each change of an object and of
    /// [`Watch::seen`], and gets no objects: it wakes the caller, who reads them.
    pub fn start(
        cluster: &Cluster,
        selection: Selection,
        options: Options,
        changed: impl Fn() + Send + Sync + 'static,
        log: impl Fn(String) + Send + Sync + 'static,
    ) -> Self {
        Self::follow(cluster, selection, options, Arc::new(changed), log, |_| ())
    }

    fn follow(
        cluster: &Cluster,
        selection: Selection,
        options: Options,
        changed: Arc<dyn Fn() + Send + Sync>,
        log: impl Fn(String) + Send + Sync + 'static,
        deliver: impl FnMut(&reflector::Store<Watched<T>>) + Send + 'static,
    ) -> Self {
        let resource = resource_of::<T>();
        let writer = Writer::new(resource);
        let store = writer.as_reader();
        let shared = Arc::new(Shared {
            what: describe::<T>(&selection),
            options,
            changed,
            log: Box::new(log),
            state: Mutex::new(State {
                pace: Pace::new(Instant::now()),
                log: FailureLog::default(),
                ready: false,
                absent: false,
                unwatchable: false,
                last: None,
                refusal: None,
            }),
        });
        let driver = Driver {
            client: guarded(cluster.watches().clone(), Arc::clone(&shared)),
            selection,
            shared: Arc::clone(&shared),
            writer,
            deliver,
            unreadable: BTreeMap::new(),
            began: Instant::now(),
            missing_since: None,
        };
        let task = tokio::spawn(driver.run()).abort_handle();
        Self {
            store,
            shared,
            task,
        }
    }

    pub fn seen(&self) -> Seen {
        let state = self.shared.state();
        match (state.ready, state.absent) {
            (false, _) => Seen::Unknown,
            (true, true) => Seen::Missing,
            (true, false) => Seen::There,
        }
    }

    /// Whether a watch keeps the objects current. A write must not trust them otherwise.
    ///
    /// It is true as soon as the API server accepts the watch, as in Go, and the changes of
    /// an outage come a moment later. So a write that depends on what an object has needs
    /// its `resourceVersion` too.
    pub fn synced(&self) -> bool {
        self.shared.state().ready
    }

    /// Why the pod may not read a kind that is [`Seen::Missing`] for that reason.
    pub fn refusal(&self) -> Option<Failure> {
        let state = self.shared.state();
        state
            .refusal
            .clone()
            .filter(|_| state.ready && state.absent)
    }

    /// The objects, in the order of their namespaces and names. An object that the program
    /// can't read isn't among them, and the log has a line about it.
    pub fn objects(&self) -> Vec<Arc<T>> {
        let mut objects: Vec<_> = self
            .store
            .state()
            .iter()
            .filter_map(|watched| watched.object.clone().ok())
            .collect();
        objects.sort_by(|a, b| key(&**a).cmp(&key(&**b)));
        objects
    }
}

fn key<T: Object>(object: &T) -> (&str, &str) {
    let metadata = object.metadata();
    (&metadata.namespace, &metadata.name)
}

/// Follows one object by its name, until the returned watch is dropped. `deliver` gets each
/// version of it, and `None` when it doesn't exist. A version that the program can't read
/// is logged, and the last one stays.
pub fn watch_one<T: Object>(
    cluster: &Cluster,
    namespace: &str,
    name: &str,
    mut deliver: impl FnMut(Option<Arc<T>>) + Send + 'static,
    log: impl Fn(String) + Send + Sync + 'static,
) -> Watch<T> {
    let selection = Selection {
        namespace: namespace.to_string(),
        name: Some(name.to_string()),
    };
    // Outside the options, None means that nothing was delivered yet.
    let mut last: Option<Option<Arc<T>>> = None;
    Watch::follow(
        cluster,
        selection,
        Options::default(),
        Arc::new(|| ()),
        log,
        move |store| {
            let now = match store.state().first().map(|watched| watched.object.clone()) {
                Some(Err(_)) => return,
                Some(Ok(object)) => Some(object),
                None => None,
            };
            let version = |object: &Option<Arc<T>>| {
                object
                    .as_ref()
                    .map(|o| o.metadata().resource_version.clone())
            };
            if last.as_ref().map(version) != Some(version(&now)) {
                last = Some(now.clone());
                deliver(now);
            }
        },
    )
}

fn describe<T: Object>(selection: &Selection) -> String {
    match (&selection.name, selection.namespace.as_str()) {
        (Some(name), namespace) => format!("the {} {namespace}/{name}", T::KIND),
        (None, "") => T::PLURAL.to_string(),
        (None, namespace) => format!("{} in the namespace {namespace}", T::PLURAL),
    }
}

/// What the watch and its reader share.
struct Shared {
    what: String,
    options: Options,
    changed: Arc<dyn Fn() + Send + Sync>,
    log: Box<dyn Fn(String) + Send + Sync>,
    state: Mutex<State>,
}

struct State {
    pace: Pace,
    log: FailureLog,
    /// The objects were read, and a watch keeps them current.
    ready: bool,
    absent: bool,
    /// A watch got the answer of a missing kind, and since then no watch was accepted and no
    /// list said the same.
    unwatchable: bool,
    /// Why the last request failed, until the next one.
    last: Option<Failure>,
    /// The last answer that the pod may not read the kind.
    refusal: Option<Failure>,
}

impl Shared {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Changes `ready`, and tells the reader when it was something else.
    fn ready(&self, ready: bool) {
        let before = std::mem::replace(&mut self.state().ready, ready);
        if before != ready {
            (self.changed)();
        }
    }

    /// The watch failed. `status` is 0 without an answer.
    fn failed(&self, status: u16, cause: &str) {
        let line = {
            let mut state = self.state();
            state.pace.failed(status);
            state.log.failed(&self.what, cause, Instant::now())
        };
        if let Some(line) = line {
            (self.log)(line);
        }
        self.outdated(status);
    }

    fn unanswered(&self, request: &str, cause: impl std::fmt::Display) -> Failure {
        let failure = Failure::unanswered(request, cause);
        self.failed(0, &failure.to_string());
        self.state().last = Some(failure.clone());
        failure
    }

    /// No watch keeps the objects current.
    fn outdated(&self, status: u16) {
        if !self.options.trusts_old_objects || matches!(status, 401 | 403) {
            self.ready(false);
        }
    }

    fn accepted(self: &Arc<Self>) {
        let now = Instant::now();
        {
            let mut state = self.state();
            state.pace.accepted(now);
            state.unwatchable = false;
            state.log.worked(now);
        }
        self.ready(true);
        let shared = Arc::downgrade(self);
        tokio::spawn(async move {
            sleep(STEADY).await;
            let Some(shared) = shared.upgrade() else {
                return;
            };
            let line = shared.state().log.is_over(&shared.what, now);
            if let Some(line) = line {
                (shared.log)(line);
            }
        });
    }

    /// Notes that a watch got the answer of a missing kind, and returns whether that is a
    /// failure. After the first one, the list says at once whether the kind is missing. When
    /// the list works, as with a Role that has no `watch`, the next one is a failure.
    fn cant_watch(&self) -> bool {
        std::mem::replace(&mut self.state().unwatchable, true)
    }

    /// Waits until the next request may go out.
    async fn wait(&self) {
        let now = Instant::now();
        if self.state().pace.was_short(now) {
            self.failed(0, "the API server ended the watch within a second");
        }
        let wait = {
            let mut state = self.state();
            state.last = None;
            state.pace.wait(now)
        };
        sleep(wait).await;
    }
}

/// A client whose requests wait for their turn, and that gives up a request without an
/// answer.
fn guarded(inner: kube::Client, shared: Arc<Shared>) -> kube::Client {
    let service = service_fn(move |request: Request<Body>| {
        let (inner, shared) = (inner.clone(), Arc::clone(&shared));
        async move { send(&inner, &shared, request).await }
    });
    kube::Client::new(service, "")
}

async fn send(
    inner: &kube::Client,
    shared: &Arc<Shared>,
    request: Request<Body>,
) -> Result<Response<Body>, BoxError> {
    shared.wait().await;
    let is_watch = request
        .uri()
        .query()
        .is_some_and(|query| query.split('&').any(|part| part == "watch=true"));
    let name = format!("{} {}", request.method(), request.uri().path());
    let answer = match answer(inner, shared, request, is_watch).await {
        Err(cause) => return Err(shared.unanswered(&name, cause).into()),
        Ok(answer) => answer,
    };
    if answer.status().is_success() {
        if is_watch {
            shared.accepted();
        }
        return Ok(answer);
    }
    let (parts, body) = answer.into_parts();
    let body = match timeout(OPEN_LIMIT, body.collect()).await {
        Ok(Ok(body)) => body.to_bytes(),
        Ok(Err(error)) => return Err(shared.unanswered(&name, causes(&error)).into()),
        Err(_) => return Err(shared.unanswered(&name, "the answer has no end").into()),
    };
    let failure = Failure::answered(&name, parts.status.as_u16(), None, &body);
    if is_watch && failure.status() == 410 && !shared.state().pace.was_gone() {
        // The API server forgets old versions all the time.
        shared.state().pace.failed(410);
    } else if !shared.options.absent.is(failure.status()) || (is_watch && shared.cant_watch()) {
        shared.failed(failure.status(), &failure.to_string());
    }
    shared.state().last = Some(failure);
    Ok(Response::from_parts(parts, Body::from(body)))
}

/// Sends the request, and returns what went wrong when no answer comes. The answer to a list
/// is there when its last byte is. A watch has no end.
async fn answer(
    inner: &kube::Client,
    shared: &Shared,
    request: Request<Body>,
    is_watch: bool,
) -> Result<Response<Body>, String> {
    let mut answer = std::pin::pin!(async {
        let answer = inner.send(request).await.map_err(|error| causes(&error))?;
        if is_watch {
            return Ok(answer);
        }
        let (parts, body) = answer.into_parts();
        let body = body.collect().await.map_err(|error| causes(&error))?;
        Ok(Response::from_parts(parts, Body::from(body.to_bytes())))
    });
    match timeout(ANSWER_TIME, &mut answer).await {
        Ok(result) => result,
        Err(_) => {
            shared.outdated(0);
            timeout(OPEN_LIMIT - ANSWER_TIME, &mut answer)
                .await
                .map_err(|_| "the API server didn't answer the request".to_string())?
        }
    }
}

/// Runs kube's watcher, and starts it again where it would go on with a watch that is no
/// good any more.
struct Driver<T: Object, D> {
    client: kube::Client,
    selection: Selection,
    shared: Arc<Shared>,
    writer: Writer<Watched<T>>,
    deliver: D,
    /// The versions of the objects that the program can't read, each logged once.
    unreadable: BTreeMap<String, String>,
    began: Instant,
    missing_since: Option<Instant>,
}

/// What follows an error of the watcher.
enum Next {
    /// The watcher goes on by itself.
    Continue,
    /// The watch is closed, and the objects are read again.
    List,
    /// The kind is missing.
    Look,
}

impl<T: Object, D: FnMut(&reflector::Store<Watched<T>>)> Driver<T, D> {
    async fn run(mut self) {
        loop {
            match self.watch().await {
                Next::Look => {
                    let state = &self.shared.options;
                    let pause = if self.began.elapsed() < AT_FIRST {
                        state.recheck_at_first
                    } else {
                        state.recheck
                    };
                    sleep(pause).await;
                    self.shared.state().pace.reset();
                }
                Next::Continue | Next::List => {}
            }
        }
    }

    /// Runs the watcher until it has to start again.
    async fn watch(&mut self) -> Next {
        let resource = resource_of::<T>();
        let api: kube::Api<Watched<T>> = if self.selection.namespace.is_empty() || !T::NAMESPACED {
            kube::Api::all_with(self.client.clone(), &resource)
        } else {
            kube::Api::namespaced_with(self.client.clone(), &self.selection.namespace, &resource)
        };
        let mut config = watcher::Config::default();
        if let Some(name) = &self.selection.name {
            config = config.fields(&format!("metadata.name={name}"));
        }
        let mut events = std::pin::pin!(watcher::watcher(api, config));
        while let Some(event) = events.next().await {
            match event {
                Ok(event) => self.take(&event),
                Err(error) => match self.judge(&error) {
                    Next::Continue => {}
                    next => return next,
                },
            }
        }
        Next::List
    }

    fn take(&mut self, event: &Event<Watched<T>>) {
        if let Event::Apply(watched) | Event::InitApply(watched) = event {
            self.report_unreadable(watched);
        }
        self.writer.apply_watcher_event(event);
        match event {
            Event::Init | Event::InitApply(_) => return,
            Event::InitDone => {
                self.missing_since = None;
                let mut state = self.shared.state();
                (state.absent, state.refusal) = (false, None);
            }
            Event::Apply(_) | Event::Delete(_) => {}
        }
        self.changed();
    }

    fn changed(&mut self) {
        (self.deliver)(&self.writer.as_reader());
        (self.shared.changed)();
    }

    fn report_unreadable(&mut self, watched: &Watched<T>) {
        let meta = kube::Resource::meta(watched);
        let name = format!(
            "{}/{}",
            meta.namespace.as_deref().unwrap_or_default(),
            meta.name.as_deref().unwrap_or_default()
        );
        let Err(why) = &watched.object else {
            self.unreadable.remove(&name);
            return;
        };
        let version = meta.resource_version.clone().unwrap_or_default();
        if self.unreadable.insert(name.clone(), version.clone()) != Some(version) {
            let kind = T::KIND;
            (self.shared.log)(format!("Reading the {kind} {name} failed: {why}"));
        }
    }

    fn judge(&mut self, error: &watcher::Error) -> Next {
        let last = self.shared.state().last.take();
        match (error, last) {
            // The API server refused the request, and the wait for the next one is set.
            (watcher::Error::InitialListFailed(_), Some(why))
                if self.shared.options.absent.is(why.status()) =>
            {
                self.missing(why)
            }
            (watcher::Error::WatchStartFailed(_), Some(why))
                if self.shared.options.absent.is(why.status()) =>
            {
                // The list says whether the kind is missing.
                self.shared.outdated(why.status());
                Next::List
            }
            (_, Some(why)) if why.status() == 410 => Next::List,
            (_, Some(_)) => Next::Continue,

            (watcher::Error::WatchError(status), None) if status.code == 410 => {
                self.shared.state().pace.failed(410);
                Next::Continue
            }
            // The connection broke. The watcher goes on from the last version, but not at once,
            // because an API server that restarts answers again a moment later.
            (watcher::Error::WatchFailed(kube::Error::ReadEvents(_)), None) => {
                self.shared.state().pace.broke();
                Next::Continue
            }
            // An error on the stream, or something that isn't an event. kube goes on to
            // read the same stream, and that can lose a change.
            (error, None) => {
                self.shared.failed(0, &causes(error));
                Next::List
            }
        }
    }

    /// The API server says that the kind doesn't exist.
    fn missing(&mut self, why: Failure) -> Next {
        let since = *self.missing_since.get_or_insert_with(Instant::now);
        let known = self.shared.state().absent;
        let holds = !self.writer.as_reader().is_empty();
        if !known && holds && since.elapsed() < MISSING_AFTER {
            self.shared.failed(why.status(), &why.to_string());
            return Next::List;
        }
        for event in [Event::Init, Event::InitDone] {
            self.writer.apply_watcher_event(&event);
        }
        {
            let mut state = self.shared.state();
            (state.absent, state.ready, state.unwatchable) = (true, true, false);
            state.refusal = Some(why).filter(Failure::forbidden);
        }
        if !known {
            self.changed();
        } else {
            (self.shared.changed)();
        }
        Next::Look
    }
}
