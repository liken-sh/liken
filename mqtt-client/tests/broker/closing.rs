//! The end of a connection, and who hears of it.

use std::time::Duration;

use mqtt_client::fake_broker::{FakeBroker, Sent};
use mqtt_client::{Event, Options, Refused, Undelivered};

use crate::program::{LIMIT, start, wait};

#[test]
fn a_close_waits_for_the_ending_and_says_goodbye() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let mut session = broker.accept();
    assert_eq!(program.next(), Event::Connected);
    program.client.try_record("den/play", "ended").unwrap();
    let client = program.client.clone();
    let closing = std::thread::spawn(move || wait(client.close(LIMIT)));

    let ending = session.next_message().unwrap();
    assert_eq!(session.sent(), Some(Sent::Disconnect));
    drop(session);

    assert_eq!(ending.payload, b"ended");
    assert_eq!(closing.join().unwrap(), Ok(()));
    assert_eq!(
        program.client.event("den/plays", "play"),
        Err(Refused::Closed)
    );
}

/// The wait for the next attempt is an hour, and the close ends it.
#[test]
fn a_close_in_an_outage_dials_at_once_for_the_ending() {
    let broker = FakeBroker::new();
    let hour = Duration::from_secs(3600);
    let program = start(&broker, |options| options.backoff(hour, hour));
    drop(broker.accept());
    assert_eq!(program.next(), Event::Connected);
    assert_eq!(program.next(), Event::Disconnected);

    program.client.try_record("den/play", "ended").unwrap();
    let client = program.client.clone();
    let closing = std::thread::spawn(move || wait(client.close(LIMIT)));
    let mut session = broker.accept();

    assert_eq!(session.next_message().unwrap().payload, b"ended");
    assert_eq!(session.sent(), Some(Sent::Disconnect));
    drop(session);
    assert_eq!(closing.join().unwrap(), Ok(()));
}

/// The broker ends the first attempts after the close, as one that restarts does. The
/// backoff of an hour doesn't count there.
#[test]
fn a_close_dials_again_until_the_broker_is_back() {
    let broker = FakeBroker::new();
    let hour = Duration::from_secs(3600);
    let program = start(&broker, |options| options.backoff(hour, hour));
    drop(broker.connection());

    program.client.try_record("den/play", "ended").unwrap();
    let client = program.client.clone();
    let closing = std::thread::spawn(move || wait(client.close(LIMIT)));
    for _ in 0..3 {
        drop(broker.connection());
    }
    let mut session = broker.accept();

    assert_eq!(session.next_message().unwrap().payload, b"ended");
    assert_eq!(session.sent(), Some(Sent::Disconnect));
    drop(session);
    assert_eq!(closing.join().unwrap(), Ok(()));
}

#[test]
fn a_close_in_an_outage_with_nothing_to_send_ends_at_once() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    program.client.state("den/availability", "online").unwrap();

    assert_eq!(wait(program.client.close(LIMIT * 100)), Ok(()));
}

#[test]
fn a_close_ends_at_its_limit_and_counts_what_is_left() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let receipt = program.client.try_record("den/play", "ended").unwrap();
    let mut session = broker.accept();
    assert!(matches!(session.sent(), Some(Sent::Publish(_))));

    let client = program.client.clone();
    let closing = std::thread::spawn(move || wait(client.close(Duration::ZERO)));
    assert_eq!(session.sent(), Some(Sent::Disconnect));
    drop(session);

    assert_eq!(closing.join().unwrap(), Err(Undelivered { records: 1 }));
    assert_eq!(wait(receipt), Err(Undelivered { records: 1 }));
}

#[test]
fn a_close_with_no_broker_ends_at_its_limit() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    program.client.try_record("den/play", "ended").unwrap();

    assert_eq!(
        wait(program.client.close(Duration::ZERO)),
        Err(Undelivered { records: 1 })
    );
}

#[test]
fn a_program_without_its_connection_is_told_so() {
    let broker = FakeBroker::new();
    let options = Options::new(&broker.address(), "test/den/tv")
        .unwrap()
        .record_limit(1);
    let (client, mut events, connection) = mqtt_client::open(options);
    let receipt = client.try_record("den/play", "ended").unwrap();

    drop(connection);

    assert_eq!(wait(receipt), Err(Undelivered { records: 1 }));
    assert_eq!(events.try_recv(), None);
    assert_eq!(events.blocking_recv(), None);
    assert_eq!(
        wait(client.record("den/play", "ended")).err(),
        Some(Refused::Closed)
    );
    assert_eq!(client.state("den/play", "playing"), Err(Refused::Closed));
}
