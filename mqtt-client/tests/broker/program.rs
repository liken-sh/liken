//! A program with one connection, which runs on a thread of its own.

use std::future::Future;
use std::sync::mpsc;
use std::time::Duration;

use mqtt_client::fake_broker::FakeBroker;
use mqtt_client::{Client, Event, Message, Options};

pub const LIMIT: Duration = Duration::from_secs(5);

pub struct Program {
    pub client: Client,
    pub events: mpsc::Receiver<Event>,
    pub lines: mpsc::Receiver<String>,
}

/// Starts a program that dials the broker again at once after an outage.
pub fn start(broker: &FakeBroker, more: impl FnOnce(Options) -> Options) -> Program {
    let (log, lines) = mpsc::channel();
    let options = Options::new(&broker.address(), "test/den/tv")
        .unwrap()
        .backoff(Duration::from_millis(1), Duration::from_millis(1))
        .log(move |line| {
            let _ = log.send(line.to_string());
        });
    let (client, mut inbound, connection) = mqtt_client::open(more(options));
    std::thread::spawn(move || connection.run_blocking());
    let (sender, events) = mpsc::channel();
    std::thread::spawn(move || {
        while let Some(event) = inbound.blocking_recv() {
            let _ = sender.send(event);
        }
    });
    Program {
        client,
        events,
        lines,
    }
}

impl Program {
    pub fn next(&self) -> Event {
        self.events.recv_timeout(LIMIT).expect("no event arrived")
    }

    pub fn message(&self) -> Message {
        match self.next() {
            Event::Message(message) => message,
            other => panic!("{other:?} arrived, want a message"),
        }
    }
}

/// Waits for a call that is async, within the limit.
pub fn wait<T>(call: impl Future<Output = T>) -> T {
    tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .unwrap()
        .block_on(async { tokio::time::timeout(LIMIT, call).await })
        .expect("the call did not end")
}
