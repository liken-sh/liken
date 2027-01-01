//! Somebody who types faster than control reads its keyboard, in the running program.

use std::io;
use std::pin::Pin;
use std::sync::{Arc, Mutex};
use std::task::{Context, Poll};
use std::time::Duration;

use recording::{MidiClock, Mixer, Recorder, Recording, Sequencer, Song, Studio, Synthesizer};
use serde_json::json;
use studio_control::control::{Connections, Served, run};
use studio_control::fake_api::FakeApi;
use studio_control::feeds::http::Client;
use studio_control::keyboard::Node;
use studio_control::now::Clock;
use studio_control::time::Time;
use tokio::io::{AsyncRead, AsyncWriteExt, DuplexStream, ReadBuf, duplex};
use tokio::time::sleep;

const ENTER: u16 = 28;
const A: u16 = 30;
const M: u16 = 50;
const RIGHT: u16 = 106;

struct Keys(DuplexStream);

impl AsyncRead for Keys {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        space: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_read(context, space)
    }
}

impl Node for Keys {
    fn allow(&self, _: &[u16]) -> io::Result<()> {
        Ok(())
    }
}

/// Returns the kernel's `struct input_event` of a press.
fn press(code: u16) -> Vec<u8> {
    let mut event = vec![0; 16];
    event.extend(1_u16.to_le_bytes());
    event.extend(code.to_le_bytes());
    event.extend(1_i32.to_le_bytes());
    event
}

/// A Recorder with a clock that stands, and the keyboard of its control.
async fn control(api: &FakeApi) -> DuplexStream {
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
        "spec": {
            "studio": "practice-room",
            "screen": {},
            "clock": {"name": "desk", "playback": "computer"},
        },
    }));
    let refused = || io::Error::from(io::ErrorKind::ConnectionRefused);
    let programs = Client::new(Arc::new(move |_| Box::pin(async move { Err(refused()) })));
    let served = Arc::new(Served::new(programs.clone()));
    let (node, keys) = duplex(4096);
    let node = Mutex::new(Some(Keys(node)));
    let with = Connections {
        cluster: api.cluster(),
        programs,
        mixers: Arc::new(move |_| Box::pin(async move { Err(refused()) })),
        keyboard: Arc::new(move || {
            let node = node.lock().unwrap().take();
            let node = node.map(|node| Box::new(node) as Box<dyn Node>);
            Box::pin(std::future::ready(node.into_iter().collect()))
        }),
        clock: Clock::at(Time::from_nanoseconds(1_797_898_502_000_000_000)),
        log: Arc::new(|_| {}),
    };
    tokio::spawn(async move {
        run(
            with,
            ("music", "practice"),
            served,
            std::future::pending::<()>(),
        )
        .await;
    });
    sleep(Duration::from_secs(10)).await;
    keys
}

/// All the keys are there at once, before control can open the bar of the chord.
#[tokio::test(start_paused = true)]
async fn the_letters_right_after_an_arrow_are_in_the_chord() {
    let api = FakeApi::new();
    let mut keys = control(&api).await;
    let typed = [RIGHT, A, M, ENTER].map(press).concat();
    keys.write_all(&typed).await.unwrap();
    sleep(Duration::from_secs(5)).await;
    let recorder = api.get::<Recorder>("music", "practice").unwrap();
    assert_eq!(recorder["spec"]["clock"]["loop"]["bars"], json!(["Am"]));
}
