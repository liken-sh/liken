//! An API server that goes away while control runs. The screen has to say so once, and control
//! must ask less often the longer it takes, because the pods of many machines ask one server.

use std::sync::{Arc, Mutex};
use std::time::Duration;

use bytes::Bytes;
use http::Request;
use http_body_util::{BodyExt, Empty};
use recording::{MidiClock, Mixer, Recorder, Recording, Sequencer, Song, Studio, Synthesizer};
use serde_json::{Value, json};
use studio_control::cluster::Cluster;
use studio_control::control::{Connections, Served, run};
use studio_control::fake_api::FakeApi;
use studio_control::feeds::http::Client;
use studio_control::now::Clock;
use studio_control::time::Time;
use tokio::time::{Instant, sleep};
use tower::service_fn;

/// What the screen says otherwise, because the room has none.
const NO_KEYBOARD: &str = "No keyboard found";
const NO_API_SERVER: &str = "Can't reach the cluster";

struct Room {
    api: FakeApi,
    /// When control asked the API server.
    asked: Arc<Mutex<Vec<Instant>>>,
    /// Each message of the screen, without its repetitions.
    messages: Arc<Mutex<Vec<String>>>,
}

impl Room {
    async fn ready() -> Self {
        let api = FakeApi::new();
        api.define::<Recorder>();
        api.define::<Recording>();
        api.define::<Studio>();
        api.define::<Mixer>();
        api.define::<Synthesizer>();
        api.define::<Song>();
        api.define::<Sequencer>();
        api.define::<MidiClock>();
        api.put::<Studio>(json!({
            "metadata": {"name": "practice-room", "namespace": "music", "generation": 1},
            "spec": {"sources": [{"mixer": "rack", "channels": [{"number": 1, "name": "vocal"}]}]},
            "status": {
                "sources": [{"name": "rack", "source": "node-1-usb-mixer"}],
                "conditions": [
                    {"type": "Ready", "status": "True", "reason": "SourcesReady", "observedGeneration": 1},
                ],
            },
        }));
        api.put::<Recorder>(json!({
            "metadata": {"name": "practice", "namespace": "music"},
            "spec": {"studio": "practice-room", "screen": {}},
        }));

        let asked = Arc::new(Mutex::new(vec![]));
        let (times, server) = (Arc::clone(&asked), api.clone());
        let cluster = Cluster::over(service_fn(move |request| {
            times.lock().unwrap().push(Instant::now());
            let server = server.clone();
            async move { server.serve(request).await }
        }));
        let programs = Client::new(Arc::new(|_| {
            Box::pin(async { Err(std::io::ErrorKind::ConnectionRefused.into()) })
        }));
        let served = Arc::new(Served::new(programs.clone()));
        let began = Instant::now();
        let with = Connections {
            cluster,
            programs,
            mixers: Arc::new(|_| {
                Box::pin(async { Err(std::io::ErrorKind::ConnectionRefused.into()) })
            }),
            keyboard: Arc::new(|| Box::pin(async { vec![] })),
            clock: Clock::new(move || {
                let since = i64::try_from(began.elapsed().as_nanos()).unwrap();
                Time::from_nanoseconds(1_797_898_502_000_000_000 + since)
            }),
            log: Arc::new(|_| {}),
        };
        let to = Arc::clone(&served);
        tokio::spawn(async move {
            run(
                with,
                ("music", "practice"),
                to,
                std::future::pending::<()>(),
            )
            .await;
        });

        let request = Request::get("/screen").body(Empty::<Bytes>::new()).unwrap();
        let mut screen = served.answer_one(&request).await.into_body();
        let messages = Arc::new(Mutex::new(vec![]));
        let into = Arc::clone(&messages);
        tokio::spawn(async move {
            while let Some(Ok(line)) = screen.frame().await {
                let line: Value = serde_json::from_slice(&line.into_data().unwrap()).unwrap();
                let message = line["message"].as_str().unwrap_or_default().to_owned();
                let mut messages = into.lock().unwrap();
                if messages.last() != Some(&message) {
                    messages.push(message);
                }
            }
        });
        sleep(Duration::from_secs(10)).await;
        assert_eq!(messages.lock().unwrap().last().unwrap(), NO_KEYBOARD);
        messages.lock().unwrap().clear();
        asked.lock().unwrap().clear();
        Self {
            api,
            asked,
            messages,
        }
    }

    async fn outage(&self, long: Duration) {
        self.api.go_down();
        sleep(long).await;
        self.api.recover();
        sleep(Duration::from_secs(60)).await;
    }
}

#[tokio::test(start_paused = true)]
async fn the_screen_says_once_that_the_cluster_is_away() {
    for seconds in [3, 20, 45, 600, 3600] {
        let room = Room::ready().await;
        room.outage(Duration::from_secs(seconds)).await;
        let messages = room.messages.lock().unwrap();
        assert_eq!(
            *messages,
            [NO_KEYBOARD, NO_API_SERVER, NO_KEYBOARD],
            "{seconds} seconds"
        );
    }
}

/// A room without any instruments has three watches: of its Recorder, its sessions, and its Studio.
#[tokio::test(start_paused = true)]
async fn the_requests_get_fewer_in_a_long_outage() {
    let room = Room::ready().await;
    room.api.go_down();
    let began = Instant::now();
    sleep(Duration::from_secs(3600)).await;
    let asked = room.asked.lock().unwrap();
    let between = |from, to| {
        let is_in = |at: &&Instant| (from..to).contains(&(**at - began).as_secs());
        asked.iter().filter(is_in).count()
    };
    let (first, later) = (between(0, 60), between(3000, 3060));
    assert!(first <= 3 * 8, "{first} requests in the first minute");
    assert!(
        (3..=3 * 3).contains(&later),
        "{later} requests in a later minute"
    );
}
