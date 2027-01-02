// Most tests here use no socket. `mqtt_client::open` connects to nothing
// until its connection runs. A test opens one, passes `receive` the events
// that a broker would cause, and checks what reached the channel.

use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::Duration;

use metrics::with_local_recorder;
use metrics_util::debugging::{DebugValue, DebuggingRecorder, Snapshotter};
use mqtt_client::Message;
use mqtt_client::fake_broker::{FakeBroker, Sent, Session};

use super::*;
use crate::Bus;
use crate::wiring::Remote;

/// The tests that call this install a recorder for the current thread only,
/// so the gauge that one test sets does not appear in another.
fn gauge(snapshotter: &Snapshotter, name: &str) -> Option<f64> {
    snapshotter
        .snapshot()
        .into_vec()
        .into_iter()
        .find_map(
            |(key, _, _, value)| match (key.key().name() == name, value) {
                (true, DebugValue::Gauge(value)) => Some(value.into_inner()),
                _ => None,
            },
        )
}

const STATUS: &str = "liken/media/players/default/player-1/status";
const PANEL: &str = "liken/media/players/default/player-1/panel";
const EVENTS: &str = "liken/media/remotes/default/remote-1/events";
const FOCUS: &str = "liken/media/remotes/default/remote-1/focus";

fn wiring() -> Wiring {
    Wiring {
        bus_address: "mqtt://127.0.0.1:1883".into(),
        namespace: "default".into(),
        player_name: "player-1".into(),
        status_topic: STATUS.into(),
        panel_topic: PANEL.into(),
        remotes: vec![Remote {
            events: EVENTS.into(),
            focus: FOCUS.into(),
        }],
        ..Wiring::default()
    }
}

/// A [`Reader`] and its [`Threads`], set up as [`Reader::open`] sets them up
/// but with a connection that nobody runs, so it has no session.
fn reader() -> (Reader, Threads) {
    reader_over(wiring())
}

/// For tests that need a short timer.
fn reader_over(wiring: Wiring) -> (Reader, Threads) {
    reader_reading(wiring, &[])
}

fn reader_reading(wiring: Wiring, client_topics: &[String]) -> (Reader, Threads) {
    let options = Options::new("mqtt://localhost:1883", "test").expect("reading the address");
    let (client, _, _) = mqtt_client::open(options);
    let (sender, moments) = mpsc::channel();
    let screen = Arc::new(Mutex::new(Screen::new(&wiring).reading(client_topics)));
    let threads = Threads {
        screen: Arc::downgrade(&screen),
        client,
        sender,
        waker: Arc::default(),
        alarm: Arc::default(),
    };
    (
        Reader {
            moments,
            screen,
            threads: threads.clone(),
            _open: oneshot::channel().0,
        },
        threads,
    )
}

fn deliver_idle_status(reader: &Reader) {
    reader
        .screen
        .lock()
        .expect("the screen lock is poisoned")
        .deliver(STATUS, br#"{"activity":"Idle"}"#, true, Instant::now());
}

fn counting_waker(threads: &Threads) -> Arc<AtomicUsize> {
    let woken = Arc::new(AtomicUsize::new(0));
    let counter = Arc::clone(&woken);
    let wake: Waker = Arc::new(move || {
        counter.fetch_add(1, Ordering::SeqCst);
    });
    *threads.waker.lock().expect("the waker lock is poisoned") = Some(wake);
    woken
}

fn incoming(topic: &str, payload: &str, retained: bool) -> Event {
    Event::Message(Message {
        topic: topic.into(),
        payload: payload.into(),
        retained,
    })
}

#[test]
fn a_client_with_no_broker_and_a_client_with_no_topics_open_no_reader() {
    assert!(
        Reader::open(
            &Wiring {
                bus_address: String::new(),
                ..wiring()
            },
            "idle-screen",
            &[]
        )
        .is_none()
    );
    assert!(
        Reader::open(
            &Wiring {
                bus_address: "mqtt://127.0.0.1:1883".into(),
                ..Wiring::default()
            },
            "idle-screen",
            &[]
        )
        .is_none()
    );
}

#[test]
fn a_client_with_only_topics_of_its_own_opens_a_reader() {
    // The wiring has no topics, so the client's own topic is the whole
    // subscription. Nothing listens on port 1, so the session fails.
    let reader = Reader::open(
        &Wiring {
            bus_address: "mqtt://127.0.0.1:1".into(),
            namespace: "default".into(),
            ..Wiring::default()
        },
        "media-screen-test",
        &["liken/library/screens/default/player-1/watching".into()],
    );

    assert!(reader.is_some());
}

#[test]
fn a_new_session_sends_the_client_a_connected_moment() {
    let (reader, threads) = reader();

    receive(&threads, Event::Connected);

    // The panel request is a publish, so it goes to the broker and not to
    // the client.
    assert_eq!(reader.drain(), [Moment::Connected]);
}

#[test]
fn opening_a_reader_marks_the_bus_not_yet_connected() {
    let recorder = DebuggingRecorder::new();
    let snapshotter = recorder.snapshotter();

    // `Reader::open` sets the gauge before it starts either thread, so the
    // result does not depend on the failed sessions to port 1.
    let reader = with_local_recorder(&recorder, || {
        Reader::open(
            &Wiring {
                bus_address: "mqtt://127.0.0.1:1".into(),
                ..wiring()
            },
            "media-screen-test",
            &[],
        )
    });

    assert!(reader.is_some());
    assert_eq!(gauge(&snapshotter, "media_bus_connected"), Some(0.0));
}

#[test]
fn a_session_marks_the_bus_connected() {
    let (_reader, threads) = reader();
    let recorder = DebuggingRecorder::new();
    let snapshotter = recorder.snapshotter();

    with_local_recorder(&recorder, || {
        receive(&threads, Event::Connected);
    });

    assert_eq!(gauge(&snapshotter, "media_bus_connected"), Some(1.0));
}

#[test]
fn the_end_of_a_session_marks_the_bus_not_connected() {
    let (_reader, threads) = reader();
    let recorder = DebuggingRecorder::new();
    let snapshotter = recorder.snapshotter();

    with_local_recorder(&recorder, || {
        receive(&threads, Event::Connected);
        receive(&threads, Event::Disconnected);
    });

    assert_eq!(gauge(&snapshotter, "media_bus_connected"), Some(0.0));
}

#[test]
fn a_message_on_a_client_topic_reaches_the_client() {
    let owned = "liken/library/screens/default/player-1/watching";
    let (reader, threads) = reader_reading(wiring(), &[owned.into()]);

    receive(&threads, incoming(owned, "person-a", true));

    assert_eq!(
        reader.drain(),
        [Moment::Message {
            topic: owned.into(),
            payload: b"person-a".to_vec(),
            retained: true,
        }]
    );
}

#[test]
fn a_delivery_reaches_the_client_and_wakes_the_loop_once() {
    let (reader, threads) = reader();
    let woken = counting_waker(&threads);

    receive(
        &threads,
        incoming(
            STATUS,
            r#"{"displayName":"Player One","activity":"Idle"}"#,
            true,
        ),
    );

    assert_eq!(reader.drain().len(), 1);
    assert_eq!(woken.load(Ordering::SeqCst), 1);
}

#[test]
fn a_message_that_produces_no_moment_does_not_wake_the_loop() {
    let (reader, threads) = reader();
    let woken = counting_waker(&threads);

    // A retained message on the focus topic changes state and produces no
    // moment.
    receive(&threads, incoming(FOCUS, "player-1", true));

    assert!(reader.drain().is_empty());
    assert_eq!(woken.load(Ordering::SeqCst), 0);
}

#[test]
fn a_payload_that_is_not_json_sends_no_moment() {
    let (reader, threads) = reader();

    receive(&threads, incoming(EVENTS, "not json", false));

    assert!(reader.drain().is_empty());
}

#[test]
fn a_message_after_the_client_dropped_its_reader_ends_the_thread() {
    let (reader, threads) = reader();
    drop(reader);

    assert!(!receive(
        &threads,
        incoming(STATUS, r#"{"activity":"Idle"}"#, true)
    ));
}

#[test]
fn a_client_that_dropped_its_channel_ends_the_thread() {
    let (mut reader, threads) = reader();
    let (sender, closed) = mpsc::channel();
    reader.moments = closed;
    drop(sender);

    assert!(!receive(
        &threads,
        incoming(STATUS, r#"{"activity":"Idle"}"#, true)
    ));
}

#[test]
fn sleep_sends_a_sleep_moment_back_to_the_client() {
    let (reader, _threads) = reader();
    deliver_idle_status(&reader);

    reader.sleep();

    assert_eq!(reader.drain(), [Moment::Sleep]);
}

const CLOCK_LIMIT: Duration = Duration::from_secs(5);

fn spawn_clock(threads: &Threads) -> mpsc::Receiver<()> {
    let running = threads.clone();
    let (ended, ends) = mpsc::channel();
    std::thread::spawn(move || {
        clock(&running);
        ended.send(()).expect("the clock test ended early");
    });
    ends
}

#[test]
fn a_timer_armed_by_another_thread_ends_the_clocks_wait() {
    // Equal intervals put the off deadline at the instant of the sleep
    // request. Only the signal can wake the clock from the hour-long wait.
    let (reader, threads) = reader_over(Wiring {
        fade_after: Duration::from_secs(3600),
        off_after: Duration::from_secs(3600),
        ..wiring()
    });
    deliver_idle_status(&reader);
    let fade = threads.alarm.next_wait();
    let ends = spawn_clock(&threads);
    assert!(fade.recv_timeout(CLOCK_LIMIT).unwrap().is_some());

    let disarmed = threads.alarm.next_wait();
    reader.sleep();

    assert_eq!(disarmed.recv_timeout(CLOCK_LIMIT), Ok(None));
    drop(reader);
    assert_eq!(ends.recv_timeout(CLOCK_LIMIT), Ok(()));
}

#[test]
fn a_clock_with_nothing_armed_ends_when_the_client_drops_its_reader() {
    let (reader, threads) = reader();
    let waiting = threads.alarm.next_wait();
    let ends = spawn_clock(&threads);
    assert_eq!(waiting.recv_timeout(CLOCK_LIMIT), Ok(None));

    drop(reader);

    assert_eq!(ends.recv_timeout(CLOCK_LIMIT), Ok(()));
}

/// The fade deadline has passed by the time the clock starts.
fn faded_reader() -> (Reader, Threads) {
    let fade = Duration::from_secs(1);
    let (reader, threads) = reader_over(Wiring {
        fade_after: fade,
        ..wiring()
    });
    reader.screen.lock().unwrap().deliver(
        STATUS,
        br#"{"activity":"Idle"}"#,
        true,
        Instant::now() - fade,
    );
    (reader, threads)
}

#[test]
fn the_clock_fires_a_timer_and_ends_when_the_client_drops_its_reader() {
    let (reader, threads) = faded_reader();
    let ends = spawn_clock(&threads);

    assert_eq!(reader.moments.recv_timeout(CLOCK_LIMIT), Ok(Moment::Sleep));

    drop(reader);
    assert_eq!(ends.recv_timeout(CLOCK_LIMIT), Ok(()));
}

#[test]
fn a_clock_with_no_client_ends_at_once() {
    let (reader, threads) = reader();
    drop(reader);

    clock(&threads);

    assert!(threads.screen().is_none());
}

#[test]
fn a_clock_whose_client_dropped_its_channel_ends_the_thread() {
    let (mut reader, threads) = faded_reader();
    let (sender, closed) = mpsc::channel();
    reader.moments = closed;
    drop(sender);

    assert_eq!(spawn_clock(&threads).recv_timeout(CLOCK_LIMIT), Ok(()));

    // The fade timer fired, and the clock ended when it could not send the
    // sleep moment.
    assert!(reader.drain().is_empty());
}

#[test]
fn a_debug_line_names_the_reader_and_nothing_inside_it() {
    let (reader, _threads) = reader();

    assert_eq!(format!("{reader:?}"), "Reader { .. }");
}

#[test]
fn the_bus_client_uses_the_pod_namespace_and_trims_the_hostname() {
    let namespace = std::env::var(wiring::NAMESPACE).unwrap_or_default();

    assert_eq!(
        client_id("idle-screen", "screen-1\n"),
        format!("idle-screen/{}/screen-1", namespace.trim())
    );
}

/// Without the namespace, two screens of one name in two namespaces would
/// connect with one identifier, so the reader refuses to start rather than
/// connect without it.
#[test]
#[should_panic(expected = "POD_NAMESPACE is not set")]
fn a_reader_with_a_broker_and_no_namespace_refuses_to_start() {
    let _ = Reader::open(
        &Wiring {
            namespace: String::new(),
            ..wiring()
        },
        "idle-screen",
        &[],
    );
}

#[test]
fn hostname_does_not_fail_when_the_file_is_missing() {
    let _ = hostname();
}

#[test]
fn an_address_that_does_not_parse_opens_no_reader() {
    let reader = Reader::open(
        &Wiring {
            bus_address: "ws://127.0.0.1:1".into(),
            ..wiring()
        },
        "media-screen-test",
        &[],
    );

    assert!(
        reader.is_none(),
        "Reader::open returned a reader for ws://127.0.0.1:1, want None"
    );
}

#[test]
fn a_reader_accepts_a_waker_and_ends_with_the_client() {
    let (reader, threads) = reader();

    reader.wake_on_delivery(Arc::new(|| {}));
    drop(reader);

    assert!(threads.screen().is_none());
}

/// Opens a reader on `broker` that reconnects at once.
fn reading(broker: &FakeBroker, client_topics: &[String]) -> Reader {
    Reader::connect(
        &Wiring {
            bus_address: broker.address(),
            ..wiring()
        },
        "idle-screen/default/player-1",
        client_topics,
        |options| options.backoff(Duration::from_millis(1), Duration::from_millis(1)),
    )
    .expect("the wiring has a broker address and topics")
}

/// Waits until the client knows of its session.
fn connected(reader: &Reader) {
    assert_eq!(
        reader.moments.recv_timeout(CLOCK_LIMIT),
        Ok(Moment::Connected)
    );
}

/// The next message that the client publishes, and its topic.
fn published(session: &mut Session) -> (String, Vec<u8>) {
    let message = session.next_message().expect("the client disconnected");
    (message.topic, message.payload)
}

const AUDIENCE: &str = "liken/library/screens/default/player-1/watching";
const PLAYS: &str = "liken/library/plays/default/requests";
const MARK: &str = "liken/library/plays/default/mark-1/mark";

#[test]
fn a_session_subscribes_to_the_screens_topics_and_the_clients_own() {
    let broker = FakeBroker::new();
    let _reader = reading(&broker, &[AUDIENCE.into()]);

    let mut session = broker.accept();

    assert_eq!(session.client_id(), "idle-screen/default/player-1");
    assert_eq!(
        session.sent(),
        Some(Sent::Subscribe(
            [STATUS, PANEL, EVENTS, FOCUS, AUDIENCE]
                .map(String::from)
                .into()
        ))
    );
}

#[test]
fn a_clients_request_goes_out_on_the_readers_connection() {
    let broker = FakeBroker::new();
    let reader = reading(&broker, &[]);
    let mut session = broker.accept();
    connected(&reader);

    reader.event(PLAYS, b"friday".to_vec()).unwrap();

    let request = session.next_message().unwrap();
    assert_eq!(request.topic, PLAYS);
    assert_eq!(request.payload, b"friday");
    assert!(!request.retained);
    // The client passed the reader no topics, so its request does not come
    // back to it.
    assert!(reader.drain().is_empty());
}

/// A person can choose something on a screen that has no session. The
/// request to play is too old by the time the broker is back, and the mark
/// that the person set is not.
#[test]
fn an_outage_drops_a_request_and_keeps_a_mark_and_the_last_state() {
    let broker = FakeBroker::new();
    let reader = reading(&broker, &[]);
    drop(broker.accept());
    connected(&reader);
    // The client dials again only after it knows that the session ended.
    let dialing = broker.connection();

    for _ in 0..200 {
        let refused = reader.event(PLAYS, b"friday".to_vec());
        assert_eq!(refused, Err(Refused::Offline));
    }
    reader.record(MARK, b"watched".to_vec());
    reader.state(AUDIENCE, b"ada".to_vec());
    reader.state(AUDIENCE, b"ada and grace".to_vec());
    let mut session = Session::over(dialing);
    connected(&reader);
    reader.event(PLAYS, b"saturday".to_vec()).unwrap();

    assert!(matches!(session.sent(), Some(Sent::Subscribe(_))));
    let mut sent = [(); 3].map(|()| published(&mut session));
    sent.sort();
    assert_eq!(
        sent,
        [
            (MARK.into(), b"watched".to_vec()),
            (PLAYS.into(), b"saturday".to_vec()),
            (AUDIENCE.into(), b"ada and grace".to_vec()),
        ]
    );
}

/// A broker without storage loses what it retained when it restarts.
#[test]
fn a_panel_request_read_from_the_broker_goes_out_in_the_next_session() {
    let broker = FakeBroker::new();
    let reader = reading(&broker, &[]);
    let mut session = broker.accept();
    assert!(matches!(session.sent(), Some(Sent::Subscribe(_))));
    session.publish(PANEL, r#"{"desire":"off"}"#, true);
    connected(&reader);
    assert_eq!(reader.moments.recv_timeout(CLOCK_LIMIT), Ok(Moment::Sleep));

    drop(session);
    let mut session = broker.accept();

    assert_eq!(
        published(&mut session),
        (PANEL.into(), br#"{"desire":"off"}"#.to_vec())
    );
}

/// A message that no session can have, such as one for a topic with a
/// wildcard, is logged, and the connection stays.
#[test]
fn a_publish_that_the_client_refuses_ends_nothing() {
    let broker = FakeBroker::new();
    let reader = reading(&broker, &[]);
    let mut session = broker.accept();
    connected(&reader);

    reader.state("den/#", b"lost".to_vec());
    reader.state(AUDIENCE, b"ada".to_vec());

    assert_eq!(published(&mut session), (AUDIENCE.into(), b"ada".to_vec()));
}

#[test]
fn the_connection_ends_when_the_client_drops_its_reader() {
    let broker = FakeBroker::new();
    let reader = reading(&broker, &[]);
    let mut session = broker.accept();
    connected(&reader);

    drop(reader);

    assert_eq!(session.next_message(), None);
}
