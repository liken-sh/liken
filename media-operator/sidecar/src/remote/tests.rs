use std::cell::{Cell, RefCell};
use std::io::ErrorKind;
use std::path::PathBuf;
use std::sync::{Arc, Mutex};
use std::thread;

use mqtt_client::fake_broker::{FakeBroker, Publish, Session};
use serde::Deserialize;
use tokio::io::{AsyncWriteExt, DuplexStream, duplex};

use super::*;

/// What `testdata/remote/streams.json` has: events and key tables with their times in
/// microseconds, and every key and every line of the log that came of them.
#[derive(Deserialize)]
struct Stream {
    name: String,
    #[serde(default)]
    discovery: bool,
    steps: Vec<Step>,
    published: Vec<At>,
    logged: Vec<At>,
}

#[derive(Deserialize)]
struct Step {
    at: u64,
    event: Option<(u16, u16, i32)>,
    table: Option<String>,
    #[serde(default)]
    closed: bool,
}

#[derive(Debug, PartialEq, Deserialize)]
struct At {
    at: u64,
    text: String,
}

#[test]
fn each_stream_of_events_has_the_recorded_keys_at_their_times() {
    let streams: Vec<Stream> =
        serde_json::from_str(include_str!("../../testdata/remote/streams.json")).unwrap();
    for stream in streams {
        let (published, logged) = play(&stream);
        assert_eq!(published, stream.published, "{}", stream.name);
        assert_eq!(logged, stream.logged, "{}", stream.name);
    }
}

fn play(stream: &Stream) -> (Vec<At>, Vec<At>) {
    let (published, logged) = (RefCell::new(Vec::new()), RefCell::new(Vec::new()));
    let now = Cell::new(0);
    let note = |to: &RefCell<Vec<At>>, text: String| {
        to.borrow_mut().push(At {
            at: now.get(),
            text,
        });
    };
    let send = |key: &Key| {
        note(&published, serde_json::to_string(key).unwrap());
        Ok(())
    };
    let log = |line: &str| note(&logged, line.to_string());
    let mut translator = Translator::new(sofa(), stream.discovery, send, log);
    let began = Instant::now();
    let time = |at| began + Duration::from_micros(at);
    // Every control has an end 40 seconds after the last event.
    let last = stream.steps.last().map_or(0, |step| step.at) + 40_000_000;
    let end = Step {
        at: last,
        event: None,
        table: None,
        closed: true,
    };
    for step in stream.steps.iter().chain([&end]) {
        while let Some(due) = translator.next_repeat().filter(|due| *due <= time(step.at)) {
            now.set(u64::try_from((due - began).as_micros()).unwrap());
            translator.repeat(due);
        }
        now.set(step.at);
        if let Some((kind, code, value)) = step.event {
            let event = Record { kind, code, value };
            translator.take("event7 \"Pad\"", &event, time(step.at));
        }
        if let Some(table) = &step.table {
            translator.replace_table(table.as_bytes());
        }
        if step.closed {
            translator.let_go();
        }
    }
    drop(translator);
    (published.into_inner(), logged.into_inner())
}

fn sofa() -> topics::Remote {
    topics::remote(topics::DEFAULT_BASE, "house", "sofa")
}

#[test]
fn a_table_that_is_no_json_leaves_the_last_one_in_place() {
    let (sent, logged) = (RefCell::new(Vec::new()), RefCell::new(Vec::new()));
    let send = |key: &Key| {
        sent.borrow_mut().push(key.key.clone());
        Ok(())
    };
    let log = |line: &str| logged.borrow_mut().push(line.to_string());
    let mut translator = Translator::new(sofa(), false, send, log);
    translator.replace_table(br#"[{"type":1,"code":304,"value":1,"key":"KEY_OK"}]"#);
    for broken in ["", "{", "{}", r#"[{"code":"one"}]"#] {
        translator.replace_table(broken.as_bytes());
    }
    let event = Record {
        kind: 1,
        code: 304,
        value: 1,
    };
    translator.take("event7", &event, Instant::now());
    let ignored = "remote: key table on liken/media/remotes/house/sofa/keys ignored, the last good table stays: ";
    let ignored = logged
        .borrow()
        .iter()
        .filter(|line| line.starts_with(ignored))
        .count();
    assert_eq!(
        (sent.borrow().as_slice(), ignored),
        (&["KEY_OK".to_string()][..], 4)
    );
}

/// A program that was asleep for a while sends one repeat, and not all that it missed.
#[test]
fn a_late_repeat_comes_once() {
    let mut keys = keys::Keys::new(table::Table::base());
    let began = Instant::now();
    let up = Record {
        kind: 3,
        code: 17,
        value: -1,
    };
    keys.take(&up, began);
    let late = began + Duration::from_millis(1_500);
    assert_eq!(keys.due(late).len(), 1);
    assert_eq!(
        keys.next_repeat(),
        Some(began + Duration::from_millis(1_650))
    );
}

/// What `testdata/remote/scans.json` has: the nodes of a controller, and what the program
/// says about them.
#[derive(Deserialize)]
struct Recorded {
    nodes: Vec<Given>,
    #[serde(default)]
    discovery: bool,
    lines: Vec<String>,
    kept: Vec<usize>,
    codes: String,
    logged: Option<Vec<String>>,
}

#[derive(Deserialize)]
struct Given {
    path: PathBuf,
    name: String,
    #[serde(default)]
    keys: Vec<u16>,
    #[serde(default)]
    axes: Vec<u16>,
}

fn about(given: &Given) -> About {
    let keys = given.keys.iter().copied().collect();
    let axes = given.axes.iter().copied().collect();
    About::new(&given.path, &given.name, keys, axes)
}

#[test]
fn the_nodes_to_read_are_the_recorded_ones() {
    let recorded: Vec<Recorded> =
        serde_json::from_str(include_str!("../../testdata/remote/scans.json")).unwrap();
    for case in recorded {
        let nodes: Vec<About> = case.nodes.iter().map(about).collect();
        let lines: Vec<String> = nodes.iter().map(|n| n.verdict(case.discovery)).collect();
        assert_eq!(lines, case.lines);
        let all = nodes.iter().enumerate();
        let (at, kept): (Vec<usize>, Vec<&About>) =
            all.filter(|(_, node)| node.is_kept(case.discovery)).unzip();
        assert_eq!(at, case.kept);
        let declared = Declared::of(kept.iter().copied());
        let Some(logged) = case.logged else { continue };
        assert_eq!(serde_json::to_string(&declared).unwrap(), case.codes);
        let labels: Vec<&str> = kept.iter().map(|node| node.label.as_str()).collect();
        let connected = format!(
            "remote: controller connected on {}: {}",
            labels.join(", "),
            declared.count()
        );
        assert_eq!(connected, logged[0]);
    }
}

/// A controller whose events the test sends, a broker, and the log.
struct Room {
    broker: FakeBroker,
    client: Client,
    controller: Option<DuplexStream>,
    log: Arc<Mutex<Vec<String>>>,
}

impl Room {
    /// Starts the reader on a thread, because the calls of the broker block. The controller
    /// is there once, and nothing after it.
    fn new() -> Self {
        let broker = FakeBroker::new();
        let (controller, node) = duplex(1 << 10);
        let options = Options::new(&broker.address(), "remote/house/sofa")
            .unwrap()
            .will(sofa().availability, "offline")
            .subscribe([sofa().keys])
            .log(|_| {})
            .backoff(Duration::from_millis(1), Duration::from_millis(1));
        let (client, events, connection) = mqtt_client::open(options);
        let log = Arc::new(Mutex::new(Vec::new()));
        let (to, sender) = (log.clone(), client.clone());
        thread::spawn(move || {
            let runtime = tokio::runtime::Builder::new_current_thread()
                .enable_all()
                .build()
                .unwrap();
            let node = Node {
                about: About::new(
                    Path::new("/dev/input/event7"),
                    "Pad",
                    [304].into_iter().collect(),
                    [].into_iter().collect(),
                ),
                events: Box::new(node),
            };
            let node = Cell::new(Some(node));
            let log = move |line: &str| to.lock().unwrap().push(line.to_string());
            let reader = Reader {
                translator: translator(&sender, sofa(), false, log),
                client: sender,
                events,
                connected: String::new(),
                verdicts: Vec::new(),
                open: move || Scan {
                    nodes: node.take().into_iter().collect(),
                    verdicts: vec!["event7".to_string()],
                    problems: Vec::new(),
                },
            };
            runtime.block_on(async {
                tokio::select! {
                    () = connection.run() => {}
                    () = reader.run() => {}
                }
            });
        });
        Self {
            broker,
            client,
            controller: Some(controller),
            log,
        }
    }

    fn send(&mut self, code: u16, value: i32) {
        let mut record = vec![0; 16];
        record.extend(1_u16.to_le_bytes());
        record.extend(code.to_le_bytes());
        record.extend(value.to_le_bytes());
        let runtime = tokio::runtime::Builder::new_current_thread()
            .build()
            .unwrap();
        let controller = self.controller.as_mut().unwrap();
        runtime.block_on(controller.write_all(&record)).unwrap();
    }

    /// Waits until the log has a line with this text.
    fn logged(&self, text: &str) {
        self.until(text, || {
            let log = self.log.lock().unwrap();
            log.iter().any(|line| line.contains(text))
        });
    }

    fn until(&self, what: &str, is_so: impl Fn() -> bool) {
        let limit = Instant::now() + Duration::from_secs(5);
        while !is_so() {
            assert!(Instant::now() < limit, "no {what} in {:?}", self.log);
            thread::yield_now();
        }
    }
}

fn message(session: &mut Session) -> (String, String, bool) {
    let Publish {
        topic,
        payload,
        retained,
        ..
    } = session.next_message().unwrap();
    (topic, String::from_utf8(payload).unwrap(), retained)
}

fn state(topic: &str, payload: &str) -> (String, String, bool) {
    (topic.to_string(), payload.to_string(), true)
}

fn press(key: &str) -> (String, String, bool) {
    let payload = format!(r#"{{"key":"{key}","value":1}}"#);
    (sofa().events, payload, false)
}

#[test]
fn a_press_during_an_outage_is_lost_and_logged() {
    let mut room = Room::new();
    let mut session = room.broker.accept();
    let states = [
        state(&sofa().availability, "online"),
        state(&sofa().codes, r#"{"keys":[304]}"#),
    ];
    let mut seen = [message(&mut session), message(&mut session)];
    seen.sort();
    assert_eq!(seen, states);
    room.send(304, 1);
    assert_eq!(message(&mut session), press("KEY_ENTER"));

    drop(session);
    room.until("outage", || !room.client.connected());
    room.send(304, 1);
    room.logged("KEY_ENTER: the client has no session with the broker");

    let mut session = room.broker.accept();
    let mut seen = [message(&mut session), message(&mut session)];
    seen.sort();
    assert_eq!(seen, states);
    room.send(30, 1);
    assert_eq!(message(&mut session), press("KEY_A"));

    room.controller = None;
    assert_eq!(message(&mut session), state(&sofa().codes, ""));
    room.logged("controller disconnected from event7 \"Pad\": its input nodes closed");
}

#[test]
fn a_new_table_of_the_bus_counts_for_the_next_press() {
    let mut room = Room::new();
    let mut session = room.broker.accept();
    let table = r#"[{"type":1,"code":304,"value":1,"key":"KEY_OK"}]"#;
    session.publish(&sofa().keys, table, true);
    room.logged("applied: 1 row");
    room.send(304, 1);
    let keys = std::iter::from_fn(|| session.next_message());
    let mut keys = keys.filter(|message| message.topic == sofa().events);
    assert_eq!(
        keys.next().unwrap().payload,
        br#"{"key":"KEY_OK","value":1}"#
    );
}

/// The events that came before the end of a node count, also those of another node.
#[tokio::test]
async fn the_last_events_of_a_controller_are_not_lost() {
    let mut record = vec![0; 16];
    record.extend([1, 0, 30, 0, 1, 0, 0, 0]);
    let gone: &[u8] = &[];
    let mut nodes = [Records::of(gone), Records::of(record.as_slice())];
    let event = Record {
        kind: 1,
        code: 30,
        value: 1,
    };
    assert_eq!(next(&mut nodes).await, Some((1, event)));
    assert_eq!(next(&mut nodes).await, None);
}

#[test]
fn a_node_counts_when_it_has_keys_and_can_be_read() {
    let node = |file: &str, keys: &[u16]| {
        let keys = keys.iter().copied().collect();
        About::new(Path::new(file), "Pad", keys, [].into_iter().collect())
    };
    let gone = || std::io::Error::from(ErrorKind::NotFound);
    let empty: &[u8] = &[];
    let mut scan = Scan::default();
    scan.add(node("event0", &[30]), false, || (Ok(()), Ok(empty)));
    scan.add(node("event1", &[30]), false, || (Err(gone()), Ok(empty)));
    scan.add(node("event2", &[30]), false, || {
        (Ok(()), Err::<&[u8], _>(gone()))
    });
    scan.add(
        node("event3", &[]),
        false,
        || -> (_, std::io::Result<&[u8]>) { panic!("a node without keys was opened") },
    );
    let labels: Vec<&str> = scan.nodes.iter().map(|n| n.about.label.as_str()).collect();
    assert_eq!(labels, ["event0 \"Pad\"", "event1 \"Pad\""]);
    assert_eq!(scan.verdicts.len(), 4);
    assert!(scan.problems[0].starts_with("the kernel refused the event mask of event1 \"Pad\", "));
    assert_eq!(scan.problems.len(), 1);
}

#[test]
fn files_that_are_no_input_devices_are_left_out() {
    let directory = tempfile::tempdir().unwrap();
    std::fs::write(directory.path().join("event0"), "no device").unwrap();
    std::os::unix::fs::symlink("/dev/null", directory.path().join("event1")).unwrap();
    let scan = nodes::scan(directory.path(), true);
    assert!(scan.nodes.is_empty() && scan.verdicts.is_empty());
    let null = evdev::Device::open(Path::new("/dev/null")).unwrap();
    let refused = nodes::restrict(&null, false).unwrap_err();
    assert_ne!(refused.kind(), ErrorKind::NotFound);
    assert!(nodes::restrict(&null, true).is_ok());
}
