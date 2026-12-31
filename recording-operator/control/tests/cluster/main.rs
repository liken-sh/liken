//! The client and the watches against the fake API server.

mod half_answers;
mod pod;
mod requests;
mod scenarios;
mod until;
mod watch_one;
mod watches;

use recording::Song;
use serde_json::{Value, json};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use studio_control::cluster::{Options, Selection, Watch};
use studio_control::fake_api::FakeApi;

pub fn song(name: &str) -> Value {
    json!({"metadata": {"namespace": "music", "name": name},
           "spec": {"recorder": "practice", "sampleRate": 48000}})
}

pub const fn seconds(count: u64) -> Duration {
    Duration::from_secs(count)
}

/// Lets time pass, with everything that happens in it.
pub async fn after(time: Duration) {
    tokio::time::sleep(time).await;
}

/// An API server with two songs, and a watch of them.
pub struct Room {
    pub api: FakeApi,
    pub watch: Watch<Song>,
    pub log: Arc<Mutex<Vec<String>>>,
    /// How often the watch woke its reader.
    pub wakes: Arc<Mutex<usize>>,
}

pub fn songs() -> FakeApi {
    let api = FakeApi::new();
    api.define::<Song>();
    api.put::<Song>(song("a"));
    api.put::<Song>(song("b"));
    api
}

impl Room {
    pub fn watching(api: FakeApi, options: Options) -> Self {
        let log = Arc::new(Mutex::new(Vec::new()));
        let wakes = Arc::new(Mutex::new(0));
        let (lines, woken) = (Arc::clone(&log), Arc::clone(&wakes));
        let watch = Watch::start(
            &api.cluster(),
            Selection::namespace("music"),
            options,
            move || *woken.lock().unwrap() += 1,
            move |line| lines.lock().unwrap().push(line),
        );
        Self {
            api,
            watch,
            log,
            wakes,
        }
    }

    /// The same, once the watch is current and has run for some time.
    pub async fn ready() -> Self {
        let room = Self::watching(songs(), Options::default());
        after(seconds(10)).await;
        assert_eq!(room.names(), ["a", "b"]);
        assert!(room.watch.synced());
        room
    }

    pub fn names(&self) -> Vec<String> {
        let songs = self.watch.objects();
        songs
            .iter()
            .map(|song| song.metadata.name.clone())
            .collect()
    }

    pub fn lists(&self) -> usize {
        self.api
            .asked()
            .iter()
            .filter(|asked| asked.is_list())
            .count()
    }

    /// When the API server got each watch request.
    pub fn watches(&self) -> Vec<tokio::time::Instant> {
        let asked = self.api.asked();
        asked
            .iter()
            .filter(|asked| asked.is_watch())
            .map(|asked| asked.at)
            .collect()
    }

    pub fn log(&self) -> Vec<String> {
        self.log.lock().unwrap().clone()
    }
}
