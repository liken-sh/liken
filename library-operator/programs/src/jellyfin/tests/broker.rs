//! The two modes as whole programs, with a broker and a Jellyfin on this machine.

use std::collections::BTreeMap;
use std::io::{Read, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::Arc;
use std::thread;
use std::time::Duration;

use mqtt_client::fake_broker::{FakeBroker, Publish, Sent, Session};
use serde_json::{Value, json};

use super::super::settings::Settings;
use super::super::{backfill, run_on};
use super::KEY;
use super::fake::{Jellyfin, served};
use crate::Program;
use crate::clock::Clock;
use crate::ending::{EndNow, Ending};
use crate::environment::Environment;
use crate::log::{Lines, Log};

fn program(broker: &FakeBroker, jellyfin: &Arc<Jellyfin>) -> (Program, EndNow, Lines) {
    let (ending, end) = Ending::by_hand().unwrap();
    let (log, lines) = Log::in_memory();
    let environment = Environment::from([
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_CATALOG_NAME", "films"),
        ("LIBRARY_BUS_ADDRESS", broker.address().as_str()),
        ("LIBRARY_JELLYFIN_URL", served(jellyfin).as_str()),
        ("LIBRARY_JELLYFIN_API_KEY", KEY),
    ]);
    (
        Program {
            environment,
            log,
            ending,
            clock: Clock::of_the_machine(),
        },
        end,
        lines,
    )
}

/// A server where one person has finished this many films.
fn films(count: usize) -> Arc<Jellyfin> {
    let played: Vec<Value> = (0..count)
        .map(|at| {
            json!({
                "Id": format!("film-{at}"), "Type": "Movie", "ProviderIds": { "Tmdb": at.to_string() },
                "RunTimeTicks": 81_600_000_000_i64,
                "UserData": { "Played": true, "LastPlayedDate": "2026-09-01T20:00:00.1234567Z" },
            })
        })
        .collect();
    Arc::new(Jellyfin::new(json!({
        "users": [{ "Name": "person-a", "Id": "user-a" }],
        "items": played,
        "lists": { "user-a": { "played": played } },
    })))
}

/// Reads messages until this one comes.
fn until(session: &mut Session, text: &str) -> Publish {
    loop {
        let message = session.next_message().expect("a message");
        if message.topic.contains(text) {
            return message;
        }
    }
}

fn rest(session: &mut Session) -> Vec<Publish> {
    std::iter::from_fn(|| session.next_message()).collect()
}

fn backfilled(jellyfin: &Arc<Jellyfin>) -> Vec<Publish> {
    let broker = FakeBroker::new();
    let (program, _end, lines) = program(&broker, jellyfin);
    let run = thread::spawn(move || (backfill::MODE.run)(&program));
    let messages = rest(&mut broker.accept());
    assert_eq!(run.join().unwrap(), Ok(()));
    let count = messages.len();
    assert_eq!(
        lines.take().last().unwrap(),
        &format!("library.liken.sh: backfilled 1 users: {count} plays published, 0 items skipped"),
    );
    messages
        .into_iter()
        .map(|message| Publish {
            packet: None,
            ..message
        })
        .collect()
}

#[test]
fn a_backfill_sends_each_play_once_and_the_same_ones_the_next_time() {
    let jellyfin = films(1203);
    let first = backfilled(&jellyfin);
    assert_eq!(first.len(), 1203);
    assert!(first.iter().all(|message| !message.retained));
    assert_eq!(first, backfilled(&jellyfin));
}

#[test]
fn a_backfill_loses_no_play_when_the_broker_restarts() {
    let broker = FakeBroker::new();
    let (program, _end, _) = program(&broker, &films(40));
    let run = thread::spawn(move || (backfill::MODE.run)(&program));
    let mut plays: BTreeMap<String, Vec<u8>> = BTreeMap::new();
    let mut session = broker.accept();
    for _ in 0..10 {
        let message = session.next_message().unwrap();
        plays.insert(message.topic, message.payload);
    }
    // This one arrived, and the client never learns it.
    let Some(Sent::Publish(unanswered)) = session.sent() else {
        panic!("no message")
    };
    plays.insert(unanswered.topic.clone(), unanswered.payload.clone());
    drop(session);
    for message in rest(&mut broker.accept()) {
        let before = plays.insert(message.topic.clone(), message.payload.clone());
        assert!(
            before.is_none_or(|before| before == message.payload),
            "{}",
            message.topic
        );
    }
    assert_eq!(run.join().unwrap(), Ok(()));
    assert_eq!(plays.len(), 40);
}

#[test]
fn a_backfill_fails_when_the_broker_confirms_no_play() {
    let broker = FakeBroker::new();
    let (program, _end, _) = program(&broker, &films(2));
    let last = Duration::from_millis(50);
    let run = thread::spawn(move || backfill::run_within(&program, last));
    let _silent = broker.accept();
    assert_eq!(
        run.join().unwrap().unwrap_err(),
        "the jellyfin backfill failed: the connection to the broker ended with 2 records that the broker did not acknowledge",
    );
}

#[test]
fn a_backfill_fails_when_jellyfin_refuses_it() {
    let (broker, jellyfin) = (FakeBroker::new(), films(1));
    jellyfin.set("status", 401.into());
    let (program, _end, lines) = program(&broker, &jellyfin);
    let run = thread::spawn(move || (backfill::MODE.run)(&program));
    assert!(rest(&mut broker.accept()).is_empty());
    let error = run.join().unwrap().unwrap_err();
    assert_eq!(
        error,
        "the jellyfin backfill failed: reading the users of jellyfin: jellyfin /Users: 401 Unauthorized: the server refused",
    );
    assert!(!lines.take().join("\n").contains(KEY));
}

#[test]
fn a_backfill_that_has_no_broker_ends_with_its_container() {
    let broker = FakeBroker::new();
    let (program, end, _) = program(&broker, &films(1));
    let run = thread::spawn(move || (backfill::MODE.run)(&program));
    let _without_an_answer = broker.connection();
    drop(end);
    assert_eq!(
        run.join().unwrap(),
        Err("the jellyfin backfill failed: the container was told to stop".to_string())
    );
}

fn asked(address: SocketAddr, head: &str, body: &str) -> String {
    let mut stream = TcpStream::connect(address).unwrap();
    write!(
        stream,
        "{head} HTTP/1.1\r\nHost: x\r\nConnection: close\r\nContent-Length: {}\r\n\r\n{body}",
        body.len()
    )
    .unwrap();
    let mut answer = String::new();
    stream.read_to_string(&mut answer).unwrap();
    answer
}

#[test]
fn the_role_carries_plays_both_ways_until_its_container_stops() {
    let (broker, jellyfin) = (FakeBroker::new(), films(2));
    let (program, end, lines) = program(&broker, &jellyfin);
    let settings = Settings::read(&program).unwrap();
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = listener.local_addr().unwrap();
    let run = thread::spawn(move || run_on(&program, &settings, listener));
    let mut session = broker.accept();
    assert_eq!(session.client_id(), "jellyfin/house/films");
    let Some(Sent::Subscribe(filters)) = session.sent() else {
        panic!("no subscription")
    };
    assert_eq!(
        filters,
        [
            "liken/media/plays/house/+/status",
            "liken/library/plays/house/+/audience",
            "liken/library/plays/house/+/final",
            "liken/library/plays/house/+/recorded",
            "liken/library/plays/house/+/sent",
            "liken/library/plays/house/+/mark",
            "liken/library/progress/house/availability",
        ],
    );

    // The recorder is there, so it gets what Jellyfin has.
    session.publish("liken/library/progress/house/availability", "online", true);
    let play = until(&mut session, "film-1/outside");
    assert!(!play.retained);

    // A Play that ends goes to Jellyfin.
    let audience = json!({ "player": "den", "people": ["Person-A"], "aliases": { "tmdb": "0" } });
    session.publish(
        "liken/library/plays/house/play-1/audience",
        audience.to_string(),
        true,
    );
    let last = json!({ "phase": "Finished", "position": "0:20:00", "duration": "2:16:00" });
    session.publish(
        "liken/library/plays/house/play-1/final",
        last.to_string(),
        true,
    );
    jellyfin.until_asked("/UserItems/film-0/UserData?userId=user-a");

    // A play in Jellyfin goes to the recorder.
    let event = json!({
        "event": "PlaybackStop", "user": "person-a", "userId": "user-a", "itemId": "film-7", "itemType": "Movie", "tmdb": "7",
    });
    assert!(asked(address, "POST /webhook", &event.to_string()).starts_with("HTTP/1.1 204"));
    assert_eq!(
        until(&mut session, "film-7").topic,
        "liken/library/plays/house/jellyfin-user-a-film-7/outside"
    );

    assert!(asked(address, "GET /healthz", "").starts_with("HTTP/1.1 200"));
    assert!(asked(address, "POST /webhook", "{").starts_with("HTTP/1.1 400"));
    let refused = asked(address, "GET /webhook", "");
    assert!(
        refused.starts_with("HTTP/1.1 405") && refused.contains("allow: POST"),
        "{refused}"
    );
    assert!(asked(address, "GET /else", "").starts_with("HTTP/1.1 404"));
    let large = format!("{{\"event\":\"{}\"}}", "x".repeat(1 << 20));
    assert!(asked(address, "POST /webhook", &large).starts_with("HTTP/1.1 400"));

    drop(end);
    assert!(rest(&mut session).is_empty());
    assert_eq!(run.join().unwrap(), Ok(()));
    assert!(!lines.take().join("\n").contains(KEY));
}

#[test]
fn a_mode_without_its_settings_says_which_one_is_missing() {
    let broker = FakeBroker::new();
    let (mut program, _end, _) = program(&broker, &films(0));
    program.environment = Environment::default();
    let error = (super::super::MODE.run)(&program).unwrap_err();
    assert!(error.contains("LIBRARY_JELLYFIN_URL"), "{error}");
}
