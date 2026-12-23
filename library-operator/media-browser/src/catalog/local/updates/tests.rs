use std::collections::BTreeMap;
use std::io::{ErrorKind, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::{Arc, mpsc};
use std::time::Duration;

use rustix::event::{PollFd, PollFlags, poll};
use tempfile::TempDir;

use super::Row;
use crate::catalog::local::clock::{Manual, Monotonic};
use crate::catalog::local::{Dialogue, LocalCatalog};
use crate::catalog::{Change, Source};

// One event as the pinned Corrosion agent sent it, captured from
// `/v1/updates/movies` on the local harness.
const EVENT: &str = r#"{"notify":["update",["default/scratch-drill","movie:tmdb:7001"]]}"#;

const DEADLINE: Duration = Duration::from_secs(10);

// The source opens one connection per table on separate threads. Answer
// each subscription here and keep its socket to send the table's events.
struct FakeAgent(TcpListener);

impl FakeAgent {
    fn start() -> Self {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        listener.set_nonblocking(true).unwrap();
        Self(listener)
    }

    fn base(&self) -> String {
        format!("http://{}", self.0.local_addr().unwrap())
    }

    fn subscriptions(&self, count: usize) -> BTreeMap<String, TcpStream> {
        (0..count).map(|_| self.subscribe()).collect()
    }

    // Hang up on one subscription before it has an answer.
    fn refuse(&self) {
        drop(self.accept());
    }

    fn accept(&self) -> TcpStream {
        let mut listener = [PollFd::new(&self.0, PollFlags::IN)];
        assert_eq!(
            poll(&mut listener, Some(&DEADLINE.try_into().unwrap())).unwrap(),
            1,
            "no subscription arrived"
        );
        let (stream, _) = self.0.accept().unwrap();
        stream.set_nonblocking(false).unwrap();
        stream
    }

    fn subscribe(&self) -> (String, TcpStream) {
        let mut stream = self.accept();
        stream.set_read_timeout(Some(DEADLINE)).unwrap();
        stream.set_write_timeout(Some(DEADLINE)).unwrap();
        let request = request_line(&mut stream).expect("a subscription request");
        let table = request
            .strip_prefix("POST /v1/updates/")
            .and_then(|path| path.split_once(' '))
            .unwrap()
            .0;
        stream
            .write_all(
                b"HTTP/1.1 200 OK\r\n\
                  corro-query-id: 783bba7d-3bfe-4806-b6a6-c60c0e5c7c64\r\n\
                  transfer-encoding: chunked\r\n\r\n",
            )
            .unwrap();
        (table.to_owned(), stream)
    }
}

// One event as one chunk of the stream's body.
fn send(stream: &mut TcpStream, event: &str) {
    let payload = format!("{event}\n");
    let chunk = format!("{:x}\r\n{payload}\r\n", payload.len());
    stream.write_all(chunk.as_bytes()).unwrap();
}

fn request_line(stream: &mut TcpStream) -> Option<String> {
    let mut head = Vec::new();
    let mut buffer = [0u8; 512];
    while !head.windows(4).any(|window| window == b"\r\n\r\n") {
        match stream.read(&mut buffer) {
            Ok(0) | Err(_) => return None,
            Ok(count) => head.extend_from_slice(&buffer[..count]),
        }
        if head.len() > 8192 {
            return None;
        }
    }
    let text = String::from_utf8_lossy(&head);
    Some(text.lines().next().unwrap_or_default().to_string())
}

fn source_against(agent: &FakeAgent, dir: &TempDir) -> LocalCatalog {
    LocalCatalog::new(dir.path().join("catalog.db"), &agent.base())
}

#[test]
fn the_source_posts_one_subscription_per_catalog_table() {
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let _source = source_against(&agent, &dir);

    let streams = agent.subscriptions(4);

    assert_eq!(
        streams.into_keys().collect::<Vec<_>>(),
        ["episodes", "movies", "series", "themes"]
    );
}

#[test]
fn an_event_marks_changed_and_fires_the_waker() {
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let mut source = source_against(&agent, &dir);
    let mut streams = agent.subscriptions(4);
    let (sender, receiver) = mpsc::channel();
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    assert_eq!(source.changed(), Change::None);

    send(streams.get_mut("movies").unwrap(), EVENT);
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(source.changed(), Change::Catalog);
    assert_eq!(source.changed(), Change::None);

    // A scan that adds a theme to films it already holds writes no film.
    let theme = r#"{"notify":["insert",["default/films","movie:tmdb:7001","heists"]]}"#;
    send(streams.get_mut("themes").unwrap(), theme);
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(source.changed(), Change::Catalog);
}

// A scan can write a theme for every film of a library. Each one is on the
// home page, and no search finds a film by it, so the title index stands.
#[test]
fn a_theme_marks_the_page_and_leaves_the_title_index_alone() {
    const ROW: &str = r#"{"notify":["insert",["screening/films","movie:1","heists"]]}"#;
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let mut source = source_against(&agent, &dir);
    let mut streams = agent.subscriptions(4);

    let mut themes = streams.remove("themes").unwrap();
    send(&mut themes, ROW);
    // The stream reads the row, and marks its own end, before it opens again.
    drop(themes);
    let (table, _again) = agent.subscribe();
    assert_eq!(table, "themes");

    assert_eq!(source.changed(), Change::Catalog);
    assert_eq!(*source.shared.revision.lock().unwrap(), 0);
}

// An operator that reads the text out of a library's videos writes a row
// every few seconds for hours. The rows change nothing a page draws and
// nothing the title index holds, so none of them marks the home page stale,
// wakes the loop, or moves the revision that the title index is built at.
#[test]
fn a_thousand_dialogue_rows_leave_the_home_page_and_the_title_index_alone() {
    const ROW: &str = r#"{"notify":["update",["screening/films","a film.mkv","en"]]}"#;
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let mut source = source_against(&agent, &dir).with_dialogue(
        Dialogue {
            index: dir.path().join("dialogue.db"),
            roots: Vec::new(),
            languages: Vec::new(),
            reserve: 0,
        },
        &agent.base(),
    );
    let mut streams = agent.subscriptions(5);
    let (sender, receiver) = mpsc::channel();
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));

    let mut dialogue = streams.remove("dialogue").unwrap();
    for _ in 0..1_000 {
        send(&mut dialogue, ROW);
    }
    // The stream reads every row before it opens again, so once it does, all
    // of them have been taken in.
    drop(dialogue);
    let (table, _again) = agent.subscribe();
    assert_eq!(table, "dialogue");
    assert!(source.dialogue_revision() >= 1_000);

    assert_eq!(source.changed(), Change::None);
    assert_eq!(*source.shared.revision.lock().unwrap(), 0);
    assert!(receiver.try_recv().is_err());

    // A film's own row still does all three.
    send(streams.get_mut("movies").unwrap(), EVENT);
    receiver.recv_timeout(DEADLINE).unwrap();
    assert_eq!(source.changed(), Change::Catalog);
    assert_eq!(*source.shared.revision.lock().unwrap(), 1);
}

#[test]
fn a_dropped_stream_reconnects_and_marks_everything_changed() {
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let mut source = LocalCatalog::with_clocks(
        dir.path().join("catalog.db"),
        &agent.base(),
        Manual::new(),
        Monotonic,
    );
    let mut streams = agent.subscriptions(4);

    drop(streams.remove("movies").unwrap());
    let (table, _stream) = agent.subscribe();

    assert_eq!(table, "movies");
    assert_eq!(source.changed(), Change::Catalog);
    drop(source);
}

// A source whose reads the test times by the wakes: the browser reads again
// at each wake, and a write that no wake follows is a write it misses.
fn woken(agent: &FakeAgent, dir: &TempDir) -> (LocalCatalog, mpsc::Receiver<()>) {
    let database = dir.path().join("catalog.db");
    let mut source = LocalCatalog::with_clocks(database, &agent.base(), Manual::new(), Monotonic);
    let (sender, receiver) = mpsc::channel();
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    (source, receiver)
}

// The end of a stream has the browser read at once, and the next stream
// carries only what comes after it connects. A write between the two is in
// neither, so the new stream has the browser read again.
#[test]
fn a_stream_that_reconnects_marks_what_was_written_while_it_was_away() {
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let (mut source, wakes) = woken(&agent, &dir);
    let mut streams = agent.subscriptions(4);

    drop(streams.remove("movies").unwrap());
    wakes.recv_timeout(DEADLINE).unwrap();
    assert_eq!(source.changed(), Change::Catalog);

    let (table, _stream) = agent.subscribe();
    assert_eq!(table, "movies");
    wakes
        .recv_timeout(DEADLINE)
        .expect("a mark on the new stream");
    assert_eq!(source.changed(), Change::Catalog);
}

// The browser reads the file whether or not the agent answers, so a source
// that starts before its agent does has a page older than its first stream.
#[test]
fn a_stream_that_connects_after_a_refusal_marks_what_came_before_it() {
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let (mut source, wakes) = woken(&agent, &dir);

    agent.refuse();
    let _streams = agent.subscriptions(4);

    wakes
        .recv_timeout(DEADLINE)
        .expect("a mark on the first stream");
    assert_eq!(source.changed(), Change::Catalog);
}

#[test]
fn a_pause_lasts_its_backoff() {
    let shared = super::Shared::default();
    let mut clock = Manual::new();
    super::pause(&shared, super::BACKOFF_FLOOR, &mut clock);
    assert_eq!(clock.elapsed(), super::BACKOFF_FLOOR);
}

#[test]
fn a_change_on_another_stream_does_not_cut_a_pause_short() {
    let shared = super::Shared::default();
    let mut clock = Manual::changing_after(super::BACKOFF_FLOOR / 2);
    super::pause(&shared, super::BACKOFF_FLOOR, &mut clock);
    assert_eq!(clock.elapsed(), super::BACKOFF_FLOOR);
}

#[test]
fn a_halt_ends_a_pause_at_once() {
    let shared = super::Shared::default();
    let mut clock = Manual::stopping_after(super::BACKOFF_FLOOR / 2);
    super::pause(&shared, super::BACKOFF_FLOOR, &mut clock);
    assert_eq!(clock.elapsed(), super::BACKOFF_FLOOR / 2);
}

// Each event as the pinned Corrosion agent writes it for a progress table:
// the change and the row's primary key, which every progress table leads
// with the play.
// The play an event names, and the person a delete took off it.
type Named<'a> = Option<(&'a str, Option<&'a str>)>;

#[test]
fn a_progress_event_names_its_play_and_the_person_a_delete_took_off() {
    let cases: &[(&str, &str, Named)] = &[
        (
            "plays",
            r#"{"notify":["update",["den-1"]]}"#,
            Some(("den-1", None)),
        ),
        (
            "plays",
            r#"{"notify":["insert",["den-1"]]}"#,
            Some(("den-1", None)),
        ),
        (
            "play_people",
            r#"{"notify":["insert",["den-1","first"]]}"#,
            Some(("den-1", None)),
        ),
        (
            "play_people",
            r#"{"notify":["delete",["den-1","first"]]}"#,
            Some(("den-1", Some("first"))),
        ),
        (
            "play_aliases",
            r#"{"notify":["delete",["den-1","tmdb"]]}"#,
            Some(("den-1", None)),
        ),
        ("plays", r#"{"error":"the agent failed"}"#, None),
        ("plays", "not json", None),
        ("plays", r#"{"notify":["update",[]]}"#, None),
    ];
    for (table, event, expected) in cases {
        let expected = expected.map(|(play, removed)| Row::Play {
            play: play.to_string(),
            removed: removed.map(str::to_string),
        });
        assert_eq!(super::named(table, event), expected, "{table} {event}");
    }
}

// A row of recommendation_people names both people in its key, so a row
// that a forget deletes still says whose screens change.
#[test]
fn an_event_of_a_recommendation_names_its_press_and_the_people_of_its_row() {
    let cases: [(&str, &str, &[&str]); 3] = [
        (
            "recommendations",
            r#"{"notify":["update",["recommend-den-1"]]}"#,
            &[],
        ),
        (
            "recommendation_people",
            r#"{"notify":["update",["recommend-den-1","ada","bo"]]}"#,
            &["ada", "bo"],
        ),
        (
            "recommendation_people",
            r#"{"notify":["delete",["recommend-den-1","ada","bo"]]}"#,
            &["ada", "bo"],
        ),
    ];
    for (table, event, people) in cases {
        let expected = Row::Press {
            press: "recommend-den-1".to_string(),
            people: people.iter().map(|name| (*name).to_string()).collect(),
        };
        assert_eq!(super::named(table, event), Some(expected), "{event}");
    }
}

// A progress stream keeps the play or the press each event names, and a
// stream that cannot name one marks the whole store changed.
#[test]
fn a_progress_event_keeps_what_it_names_and_wakes_the_loop() {
    let agent = FakeAgent::start();
    let dir = TempDir::new().unwrap();
    let store = dir.path().join("progress.db");
    std::fs::write(&store, b"").unwrap();
    let mut source = source_against(&agent, &dir).with_progress(store, &agent.base());
    let (sender, receiver) = mpsc::channel();
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    // Four streams of the catalog and five of the progress store.
    let mut streams = agent.subscriptions(9);

    send(
        streams.get_mut("plays").unwrap(),
        r#"{"notify":["update",["den-1"]]}"#,
    );
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(
        source.shared.take_touched().into_keys().collect::<Vec<_>>(),
        ["den-1"]
    );
    assert_eq!(source.changed(), Change::None);

    send(
        streams.get_mut("recommendation_people").unwrap(),
        r#"{"notify":["update",["recommend-den-1","ada","bo"]]}"#,
    );
    receiver.recv_timeout(DEADLINE).unwrap();

    let presses = source.shared.take_recommended();
    assert_eq!(presses.into_keys().collect::<Vec<_>>(), ["recommend-den-1"]);
    assert_eq!(source.changed(), Change::None);

    send(
        streams.get_mut("plays").unwrap(),
        r#"{"error":"the agent failed"}"#,
    );
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(source.changed(), Change::Progress);
}

// ureq wraps its per-read timeout in an `io::Error` of kind `Other`, so
// the stream must find the timeout inside the error and not by its kind.
#[test]
fn a_per_read_timeout_is_idleness_and_a_reset_is_not() {
    let timeout = std::io::Error::other(ureq::Error::Timeout(ureq::Timeout::PerRead));
    let reset = std::io::Error::from(ErrorKind::ConnectionReset);
    let other = std::io::Error::other(ureq::Error::Timeout(ureq::Timeout::Global));
    assert_eq!(
        [
            super::idle(&timeout),
            super::idle(&reset),
            super::idle(&other)
        ],
        [true, false, false]
    );
}
