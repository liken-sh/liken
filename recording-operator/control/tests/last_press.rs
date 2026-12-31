//! The end of control while somebody presses the space bar. Kubernetes replaces the pod of the
//! screen for an update, also in the middle of a session.

use std::io;
use std::pin::Pin;
use std::sync::{Arc, Mutex};
use std::task::{Context, Poll};
use std::time::Duration;

use recording::{Recorder, Recording, Studio};
use serde_json::json;
use studio_control::control::{Connections, Served, run};
use studio_control::fake_api::{FakeApi, Reply};
use studio_control::feeds::http::Client;
use studio_control::keyboard::Node;
use studio_control::keys::SPACE_BAR;
use studio_control::now::Clock;
use studio_control::time::Time;
use tokio::io::{AsyncRead, AsyncWriteExt, DuplexStream, ReadBuf, duplex};
use tokio::sync::oneshot;
use tokio::task::JoinHandle;
use tokio::time::{Instant, sleep};

/// The kubelet kills the program after 5 seconds (`screenGrace` in `screenpod.go`), and it has to
/// be over before that.
const LONGEST_END: Duration = Duration::from_secs(4);

struct Keys(DuplexStream);

impl Node for Keys {
    fn allow(&self, _: &[u16]) -> io::Result<()> {
        Ok(())
    }
}

impl AsyncRead for Keys {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        space: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_read(context, space)
    }
}

/// A studio with its screen, whose watches are current.
struct Room {
    api: FakeApi,
    keys: DuplexStream,
    signal: oneshot::Sender<()>,
    control: JoinHandle<()>,
}

impl Room {
    async fn ready() -> Self {
        let api = FakeApi::new();
        api.define::<Recorder>();
        api.define::<Recording>();
        api.define::<Studio>();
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
        let nobody = || io::Error::from(io::ErrorKind::ConnectionRefused);
        let programs = Client::new(Arc::new(move |_| Box::pin(async move { Err(nobody()) })));
        let served = Arc::new(Served::new(programs.clone()));
        let (node, keys) = duplex(4096);
        let node = Arc::new(Mutex::new(Some(node)));
        let with = Connections {
            cluster: api.cluster(),
            programs,
            mixers: Arc::new(move |_| Box::pin(async move { Err(nobody()) })),
            keyboard: Arc::new(move || {
                let node = node.lock().unwrap().take();
                let nodes = node.map(|node| Box::new(Keys(node)) as Box<dyn Node>);
                Box::pin(async move { nodes.into_iter().collect() })
            }),
            clock: Clock::at(Time::from_nanoseconds(1_797_898_502_000_000_000)),
            log: Arc::new(|_| {}),
        };
        let (signal, end) = oneshot::channel();
        let control =
            tokio::spawn(async move { run(with, ("music", "practice"), served, end).await });
        sleep(Duration::from_secs(10)).await;
        Self {
            api,
            keys,
            signal,
            control,
        }
    }

    /// A room with a session that somebody records.
    async fn recording() -> Self {
        let room = Self::ready().await;
        room.api.put::<Recording>(json!({
            "metadata": {"name": "tuesday", "namespace": "music"},
            "spec": {"studio": "practice-room", "armed": true, "outbox": {}, "archive": {}},
        }));
        sleep(Duration::from_secs(1)).await;
        room
    }

    /// Presses the space bar, and ends control a moment later. It returns how long the end took.
    async fn press_and_end(mut self) -> Duration {
        self.keys.write_all(&press()).await.unwrap();
        sleep(Duration::from_millis(50)).await;
        let began = Instant::now();
        self.signal.send(()).unwrap();
        self.control.await.unwrap();
        began.elapsed()
    }

    /// Does both before control sees any of it.
    async fn press_with_the_signal(mut self, is_signal_first: bool) {
        if is_signal_first {
            self.signal.send(()).unwrap();
            self.keys.write_all(&press()).await.unwrap();
        } else {
            self.keys.write_all(&press()).await.unwrap();
            self.signal.send(()).unwrap();
        }
        self.control.await.unwrap();
    }
}

/// Returns what the kernel says about a press of the space bar.
fn press() -> [u8; 24] {
    let mut record = [0; 24];
    record[16..18].copy_from_slice(&1_u16.to_le_bytes());
    record[18..20].copy_from_slice(&SPACE_BAR.to_le_bytes());
    record[20..24].copy_from_slice(&1_i32.to_le_bytes());
    record
}

fn is_armed(api: &FakeApi) -> bool {
    api.get::<Recording>("music", "tuesday").unwrap()["spec"]["armed"] == true
}

#[tokio::test(start_paused = true)]
async fn a_stop_that_is_under_way_arrives() {
    let room = Room::recording().await;
    let api = room.api.clone();
    api.answer(|_| Reply::Late(Duration::from_secs(1)));
    let took = room.press_and_end().await;
    assert!(!is_armed(&api), "the session goes on without anybody");
    assert!(took <= LONGEST_END, "{took:?}");
}

/// Without its watches, control has to read the API server before it knows that the press is a
/// stop.
#[tokio::test(start_paused = true)]
async fn a_stop_after_an_outage_arrives() {
    let room = Room::recording().await;
    let api = room.api.clone();
    api.go_down();
    sleep(Duration::from_secs(1)).await;
    api.answer(|_| Reply::Late(Duration::from_millis(500)));
    let took = room.press_and_end().await;
    assert!(!is_armed(&api), "the session goes on without anybody");
    assert!(took <= LONGEST_END, "{took:?}");
}

/// The kubelet would kill the program with everything else that it still has to do.
#[tokio::test(start_paused = true)]
async fn a_stop_without_an_answer_ends_before_the_pod_does() {
    let room = Room::recording().await;
    room.api.answer(|_| Reply::Never);
    let took = room.press_and_end().await;
    assert!(took <= LONGEST_END, "{took:?}");
}

/// Nobody sees any more that the new session records them.
#[tokio::test(start_paused = true)]
async fn no_start_goes_out_after_the_signal() {
    let room = Room::ready().await;
    let api = room.api.clone();
    api.answer(|_| Reply::Late(Duration::from_secs(1)));
    room.press_and_end().await;
    sleep(Duration::from_secs(60)).await;
    assert_eq!(api.writes(), []);
}

/// The API server can still create the Recording then, and the next control shows it.
#[tokio::test(start_paused = true)]
async fn control_does_not_wait_for_a_start_that_went_out() {
    let room = Room::ready().await;
    let api = room.api.clone();
    api.answer(|asked| match asked.is_write() {
        true => Reply::Late(Duration::from_secs(1)),
        false => Reply::Usual,
    });
    let took = room.press_and_end().await;
    assert_eq!((api.writes().len(), took), (1, Duration::ZERO));
}

/// Control can see the signal before the key that came with it.
#[tokio::test(start_paused = true)]
async fn a_press_at_the_moment_of_the_signal() {
    for is_signal_first in [true, false] {
        let mut room = Room::recording().await;
        let api = room.api.clone();
        room.press_with_the_signal(is_signal_first).await;
        assert!(!is_armed(&api), "the signal is first: {is_signal_first}");

        room = Room::ready().await;
        let api = room.api.clone();
        room.press_with_the_signal(is_signal_first).await;
        sleep(Duration::from_secs(60)).await;
        assert_eq!(api.writes(), [], "the signal is first: {is_signal_first}");
    }
}
