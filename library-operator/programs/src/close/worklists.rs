//! The list of videos that the worker Jobs of a fact read. Each video is a retained message with its
//! place in the topic, because each pod of an indexed Job takes one of them.

use std::time::Duration;

use mqtt_client::{Options, client_id};
use serde::Serialize;
use sqlite_client::rusqlite::params_from_iter;
use tokio::sync::mpsc;
use tokio::time::{Instant, timeout_at};

use super::{Close, counted};
use crate::catalog::fact::Fact;
use crate::catalog::gaps::{self, ReopenTimes};
use crate::json;
use crate::stop;

const ADDRESS_VARIABLE: &str = "LIBRARY_BUS_ADDRESS";
const BASE_VARIABLE: &str = "LIBRARY_TOPIC_BASE";
const DEFAULT_BASE: &str = "liken/library";
/// The lengths of the lists that the Library sets, as `trickplay=20,titles=5`.
const LENGTHS_VARIABLE: &str = "LIBRARY_WORK_LIST_LENGTHS";
/// The most videos of a list. Each one is a message that the broker keeps in memory.
const LONGEST: usize = 10_000;

#[derive(Serialize)]
struct Video {
    path: String,
    size: i64,
    #[serde(rename = "durationMs")]
    duration: i64,
    #[serde(skip)]
    arrived: i64,
}

impl Close<'_> {
    /// Publishes the videos that a fact lacks, the newest first. A Job for some folders lists the
    /// whole library too, because its list takes the place of the one before it.
    pub(super) fn publish(&self, fact: &str) -> Result<(), String> {
        let mut videos = self.gap(fact)?;
        if videos.is_empty() {
            self.log.line(&format!(
                "the {fact} gap is empty, so there is no list to publish"
            ));
            return Ok(());
        }
        let all = videos.len();
        videos.truncate(length(
            &self.program.environment.names(LENGTHS_VARIABLE),
            fact,
        ));
        if videos.len() < all {
            self.log.line(&format!(
                "the {fact} gap holds {}, so the list takes {} of them",
                counted(all, "video"),
                videos.len()
            ));
        }
        self.send(fact, &videos)?;
        self.log.line(&format!(
            "published the {fact} list: {}",
            counted(videos.len(), "video")
        ));
        Ok(())
    }

    fn gap(&self, name: &str) -> Result<Vec<Video>, String> {
        let fact = Fact::named(name).ok_or_else(|| format!("there is no fact {name}"))?;
        let reopened =
            ReopenTimes::parse(self.program.environment.text("LIBRARY_REFRESH")).of(fact);
        let params = gaps::params(fact, &self.library, self.now(), reopened);
        let params = params_from_iter(&params);
        let read = self.catalog.rows(gaps::query(fact), params, |row| {
            Ok(Video {
                path: row.get(0)?,
                size: row.get(1)?,
                duration: row.get(2)?,
                arrived: row.get(3)?,
            })
        });
        let mut videos =
            read.map_err(|error| format!("reading the {name} gap of {}: {error}", self.library))?;
        videos.retain(|video| !video.path.is_empty());
        videos.sort_by(|one, other| (other.arrived, &one.path).cmp(&(one.arrived, &other.path)));
        Ok(videos)
    }

    fn send(&self, fact: &str, videos: &[Video]) -> Result<(), String> {
        let environment = &self.program.environment;
        let base = match environment.text(BASE_VARIABLE) {
            "" => DEFAULT_BASE,
            base => base,
        };
        let list = format!(
            "{base}/libraries/{}/{}/missing/{fact}/{}",
            self.namespace, self.name, self.job
        );
        let client = client_id("close", &self.namespace, &format!("{}-{fact}", self.job));
        let options = Options::new(environment.text(ADDRESS_VARIABLE), client)
            .map_err(|error| error.to_string())?;
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .map_err(|error| format!("could not start the client of the broker: {error}"))?;
        let ended = || String::from(crate::ending::Ended);
        let sent = runtime.block_on(async {
            let end = stop::of(&self.program.ending)?;
            tokio::select! {
                sent = send(options, &list, videos, self.hand_off) => sent,
                () = end => Err(ended()),
            }
        });
        // A name lookup has a thread of its own, and a runtime that is dropped waits for it.
        runtime.shutdown_background();
        sent
    }
}

/// Sends a list, and waits until the broker has all of it. The count goes last, so a list with a
/// count is whole.
async fn send(
    options: Options,
    list: &str,
    videos: &[Video],
    within: Duration,
) -> Result<(), String> {
    // The client goes on for ever without a broker, and says each failure to its log. The next Job
    // publishes the list again, so here the first failure ends the try.
    let (failed, mut failures) = mpsc::unbounded_channel();
    let options = options.gives_up().log(move |line| {
        let _ = failed.send(line.to_owned());
    });
    let (client, _, connection) = mqtt_client::open(options);
    let deadline = Instant::now() + within;
    // A client with many records waits until the broker has some of them.
    let records = async {
        for (index, video) in videos.iter().enumerate() {
            let payload = json::text(video).map_err(|error| error.to_string())?;
            client
                .record(&format!("{list}/{index}"), payload)
                .await
                .map_err(|error| error.to_string())?;
        }
        client
            .record(&format!("{list}/count"), videos.len().to_string())
            .await
            .map_err(|error| error.to_string())
    };
    let publish = async {
        timeout_at(deadline, records)
            .await
            .map_err(|_| "the broker did not take the list in time".to_owned())??;
        client
            .close(deadline.saturating_duration_since(Instant::now()))
            .await
            .map_err(|error| error.to_string())
    };
    let connection = async {
        connection.run().await;
        // It returns when the client is closed, and then `publish` has the answer.
        std::future::pending::<String>().await
    };
    tokio::select! {
        sent = publish => sent,
        failure = connection => Err(failure),
        Some(failure) = failures.recv() => Err(failure),
    }
}

/// How many videos the list of a fact takes, from entries such as `trickplay=20`. An entry that is no
/// number above 0 counts as none.
fn length(entries: &[String], fact: &str) -> usize {
    let mut set = entries.iter().filter_map(|entry| {
        let (name, length) = entry.split_once('=')?;
        let length = length.parse::<usize>().ok().filter(|length| *length > 0)?;
        (name == fact).then_some(length)
    });
    set.next_back().unwrap_or(LONGEST).min(LONGEST)
}

#[cfg(test)]
mod tests;
