//! What the tests of the requests have beside the API server: a clock, a log, and the end of
//! `control`.

use std::sync::{Arc, Mutex};

use tokio::task::yield_now;
use tokio::time::sleep;

use super::Underway;
use crate::cluster::Cluster;
use crate::fake_api::FakeApi;
use crate::feeds::{Log, Tell};
use crate::now::Clock;
use crate::time::{Span, Time};

pub(crate) struct Desk {
    pub api: FakeApi,
    pub clock: Clock,
    pub underway: Arc<Underway>,
    logs: Arc<Mutex<Vec<String>>>,
}

impl Desk {
    pub fn new() -> Self {
        Self {
            api: FakeApi::new(),
            clock: Clock::at(Time::from_nanoseconds(1_798_000_000_000_000_000)),
            underway: Arc::default(),
            logs: Arc::default(),
        }
    }

    pub fn cluster(&self) -> Cluster {
        self.api.cluster()
    }

    pub fn log(&self) -> Log {
        let logs = Arc::clone(&self.logs);
        Arc::new(move |line| logs.lock().unwrap().push(line))
    }

    pub fn logs(&self) -> Vec<String> {
        self.logs.lock().unwrap().clone()
    }

    /// Returns the writes that the API server got, such as `PATCH songs/a`.
    pub fn writes(&self) -> Vec<String> {
        let writes = self.api.writes().into_iter();
        writes
            .map(|asked| {
                let mut parts = asked.path.split('/').skip(4);
                let first = parts.next().unwrap_or_default();
                let rest: Vec<_> = parts.collect();
                let path = match (first, &*rest) {
                    ("namespaces", [_, path @ ..]) => path.join("/"),
                    (kind, rest) => [&[kind], rest].concat().join("/"),
                };
                format!("{} {path}", asked.method)
            })
            .collect()
    }
}

pub(crate) fn nobody() -> Tell {
    Arc::new(|| {})
}

/// Lets everything run that can, without any time.
pub(crate) async fn settle() {
    for _ in 0..200 {
        yield_now().await;
    }
}

/// Goes on for a time, and lets everything run that can then.
pub(crate) async fn wait(time: Span) {
    settle().await;
    sleep(std::time::Duration::from_nanos(
        time.as_nanoseconds().unsigned_abs(),
    ))
    .await;
    settle().await;
}
