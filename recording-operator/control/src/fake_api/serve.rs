//! The requests to the fake API server.

use super::store::{News, Refusal};
use super::{Asked, End, FakeApi, Reply};
use bytes::Bytes;
use futures::{StreamExt, stream};
use http::{Request, Response};
use http_body_util::combinators::UnsyncBoxBody;
use http_body_util::{BodyExt, Full, StreamBody};
use hyper::body::Frame;
use kube::client::Body;
use serde_json::{Value, json};
use std::convert::Infallible;
use std::future::pending;
use std::io::{Error, ErrorKind};
use std::time::Duration;
use tokio::time::{Instant, sleep, sleep_until, timeout_at};

pub type Answer = Response<UnsyncBoxBody<Bytes, Error>>;

/// The parts of a path such as `/apis/<group>/<version>/namespaces/<namespace>/<plural>/<name>/status`.
#[derive(Default)]
struct Target {
    plural: String,
    namespace: String,
    name: String,
    is_status: bool,
}

impl Target {
    fn of(path: &str) -> Self {
        let mut parts = path.trim_start_matches("/apis/").split('/').skip(2);
        let mut target = Self::default();
        let mut next = || parts.next().unwrap_or_default().to_string();
        target.plural = next();
        if target.plural == "namespaces" {
            target.namespace = next();
            target.plural = next();
        }
        target.name = next();
        target.is_status = next() == "status";
        target
    }
}

impl FakeApi {
    /// Answers one request.
    pub async fn serve(&self, request: Request<Body>) -> Result<Answer, Error> {
        let (parts, body) = request.into_parts();
        let body = body.collect().await.map_err(Error::other)?.to_bytes();
        let asked = Asked {
            at: Instant::now(),
            method: parts.method.to_string(),
            path: parts.uri.path().to_string(),
            query: parts.uri.query().unwrap_or_default().to_string(),
            body: serde_json::from_slice(&body).unwrap_or_default(),
        };
        let reply = {
            let mut state = self.state();
            state.asked.push(asked.clone());
            (state.judge)(&asked)
        };
        match reply {
            Reply::Usual => {}
            Reply::Late(time) => sleep(time).await,
            Reply::Never => pending().await,
            Reply::Lost => {
                self.carry_out(&asked);
                pending().await
            }
            Reply::Half => {
                let mut answer = self.carry_out(&asked);
                let begins = stream::iter([Ok(Frame::data(Bytes::from_static(b"{")))]);
                let rest = stream::pending();
                *answer.body_mut() = StreamBody::new(begins.chain(rest)).boxed_unsync();
                return Ok(answer);
            }
            Reply::Broken => {
                return Err(Error::new(
                    ErrorKind::ConnectionRefused,
                    "connection refused",
                ));
            }
            Reply::RefusedLate(time, status) => {
                sleep(time).await;
                return Ok(refuse(status, "Refused", "the request was refused"));
            }
            Reply::Refused {
                status,
                reason,
                message,
            } => return Ok(refuse(status, reason, &message)),
        }
        Ok(self.carry_out(&asked))
    }

    fn carry_out(&self, asked: &Asked) -> Answer {
        let target = Target::of(&asked.path);
        if !self.state().store.defines(&target.plural) {
            return refuse(
                404,
                "NotFound",
                "the server could not find the requested resource",
            );
        }
        let result = match (asked.method.as_str(), target.name.as_str()) {
            ("GET", "") if asked.is_watch() => return self.watch(&target, asked),
            ("GET", "") => return self.list(&target, asked),
            ("GET", name) => {
                let state = self.state();
                let held = state.store.get(&target.plural, &target.namespace, name);
                held.ok_or(Refusal::NotFound)
            }
            ("POST", "") => self.change(|state| {
                let now = state.now();
                let object = asked.body.clone();
                state
                    .store
                    .create(&target.plural, &target.namespace, object, &now)
            }),
            ("PATCH", name) => self.change(|state| {
                let key = (target.namespace.as_str(), name);
                state
                    .store
                    .patch(&target.plural, key, &asked.body, target.is_status)
            }),
            (method, _) => {
                return refuse(
                    405,
                    "MethodNotAllowed",
                    &format!("{method} isn't in the fake"),
                );
            }
        };
        let (plural, name) = (&target.plural, &target.name);
        let about = format!("{plural} {name:?}");
        match result {
            Ok(object) => json_answer(if asked.method == "POST" { 201 } else { 200 }, &object),
            Err(Refusal::NotFound) => refuse(404, "NotFound", &format!("{about} not found")),
            Err(Refusal::Exists) => {
                let name = &asked.body["metadata"]["name"];
                refuse(
                    409,
                    "AlreadyExists",
                    &format!("{plural} {name} already exists"),
                )
            }
            Err(Refusal::Conflict(why)) => {
                let message = format!("Operation cannot be fulfilled on {about}: {why}");
                refuse(409, "Conflict", &message)
            }
            Err(Refusal::Terminating) => {
                let message =
                    "unable to create new content because the namespace is being terminated";
                json_answer(
                    403,
                    &json!({"kind": "Status", "status": "Failure", "message": message, "reason": "Forbidden",
                        "details": {"causes": [{"reason": "NamespaceTerminating"}]}, "code": 403}),
                )
            }
            Err(Refusal::HasVersion) => refuse(
                500,
                "",
                "resourceVersion should not be set on objects to be created",
            ),
            Err(Refusal::Invalid(why)) => refuse(422, "Invalid", &why),
        }
    }

    fn list(&self, target: &Target, asked: &Asked) -> Answer {
        let state = self.state();
        let selected = selected_name(asked);
        let items: Vec<_> = state
            .store
            .list(&target.plural, &target.namespace)
            .into_iter()
            .filter(|object| matches(object, selected.as_deref()))
            .collect();
        let version = state.store.version().to_string();
        json_answer(
            200,
            &json!({"kind": "List", "apiVersion": "v1", "metadata": {"resourceVersion": version}, "items": items}),
        )
    }

    fn watch(&self, target: &Target, asked: &Asked) -> Answer {
        let from = asked
            .parameter("resourceVersion")
            .and_then(|version| version.parse::<u64>().ok())
            .unwrap_or_default();
        let mut state = self.state();
        if state.store.is_forgotten(from) {
            return refuse(410, "Expired", &format!("too old resource version: {from}"));
        }
        state.open += 1;
        let limit = asked
            .parameter("timeoutSeconds")
            .and_then(|seconds| seconds.parse().ok())
            .unwrap_or(1800);
        let watch = OpenWatch {
            next: 0,
            opened: state.store.news.len(),
            from,
            ends: state.ends.0,
            until: Instant::now() + Duration::from_secs(limit),
            plural: target.plural.clone(),
            namespace: target.namespace.clone(),
            name: selected_name(asked),
            news: self.news.subscribe(),
            api: self.clone(),
        };
        let lines = stream::unfold(Some(watch), |watch| async {
            let mut watch = watch?;
            match watch.line().await? {
                Ok(line) => Some((Ok(Frame::data(Bytes::from(line + "\n"))), Some(watch))),
                Err(error) => Some((Err(error), None)),
            }
        });
        Response::new(StreamBody::new(lines).boxed_unsync())
    }
}

/// A watch that somebody reads.
struct OpenWatch {
    api: FakeApi,
    news: tokio::sync::watch::Receiver<()>,
    /// The next one of the news, and how many there were at the start.
    next: usize,
    opened: usize,
    from: u64,
    ends: u64,
    until: Instant,
    plural: String,
    namespace: String,
    name: Option<String>,
}

impl Drop for OpenWatch {
    fn drop(&mut self) {
        self.api.state().open -= 1;
    }
}

impl OpenWatch {
    /// The next line, an error when the connection breaks, or nothing at the end.
    async fn line(&mut self) -> Option<Result<String, Error>> {
        loop {
            self.news.mark_unchanged();
            let (delay, news) = {
                let state = self.api.state();
                let has_ended = state.ends.0 != self.ends;
                if has_ended && state.ends.1 == End::Broken {
                    let error = Error::new(ErrorKind::ConnectionReset, "connection reset");
                    return Some(Err(error));
                }
                let news = if state.frozen {
                    None
                } else {
                    state.store.news.get(self.next).cloned()
                };
                if has_ended && news.is_none() {
                    return None;
                }
                (state.delay, news)
            };
            let Some(news) = news else {
                match timeout_at(self.until, self.news.changed()).await {
                    Ok(Ok(())) => continue,
                    Ok(Err(_)) | Err(_) => return None,
                }
            };
            let index = self.next;
            self.next += 1;
            if let Some(line) = self.tell(index, news) {
                sleep_until(Instant::now() + delay).await;
                return Some(Ok(line));
            }
        }
    }

    fn tell(&self, index: usize, news: News) -> Option<String> {
        match news {
            News::Change {
                version,
                plural,
                what,
                object,
            } if version > self.from
                && plural == self.plural
                && (self.namespace.is_empty()
                    || object["metadata"]["namespace"] == *self.namespace)
                && matches(&object, self.name.as_deref()) =>
            {
                Some(json!({"type": what, "object": object}).to_string())
            }
            News::Change { .. } => None,
            _ if index < self.opened => None,
            News::Bookmark { version } => Some(
                json!({"type": "BOOKMARK", "object": {"kind": "Bookmark", "apiVersion": "v1",
                    "metadata": {"resourceVersion": version.to_string()}}})
                .to_string(),
            ),
            News::Line(line) => Some(line),
        }
    }
}

/// The name in the field selector `metadata.name=…`, the only one that the fake knows.
fn selected_name(asked: &Asked) -> Option<String> {
    let selector = asked.parameter("fieldSelector")?.replace("%3D", "=");
    let name = selector
        .strip_prefix("metadata.name=")
        .unwrap_or_else(|| panic!("the fake doesn't know the field selector {selector}"));
    Some(name.to_string())
}

fn matches(object: &Value, name: Option<&str>) -> bool {
    name.is_none_or(|name| object["metadata"]["name"] == name)
}

fn json_answer(status: u16, body: &Value) -> Answer {
    Response::builder()
        .status(status)
        .header(http::header::CONTENT_TYPE, "application/json")
        .body(
            Full::from(body.to_string())
                .map_err(|never: Infallible| match never {})
                .boxed_unsync(),
        )
        .expect("the status is a valid one")
}

fn refuse(status: u16, reason: &str, message: &str) -> Answer {
    json_answer(
        status,
        &json!({"kind": "Status", "apiVersion": "v1", "metadata": {}, "status": "Failure",
            "message": message, "reason": reason, "code": status}),
    )
}
