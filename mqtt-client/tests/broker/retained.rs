//! The read of one retained message.

use std::thread::JoinHandle;

use mqtt_client::fake_broker::{FakeBroker, Sent};
use mqtt_client::{Event, Refused};

use crate::program::{Program, start, wait};

const WORK: &str = "den/films/work";

type Answer = Result<Option<Vec<u8>>, Refused>;

fn read(program: &Program) -> JoinHandle<Answer> {
    let client = program.client.clone();
    std::thread::spawn(move || wait(client.retained(WORK)))
}

fn subscribed() -> Option<Sent> {
    Some(Sent::Subscribe(vec![WORK.into()]))
}

fn unsubscribed() -> Option<Sent> {
    Some(Sent::Unsubscribe(vec![WORK.into()]))
}

#[test]
fn a_read_returns_the_retained_message_and_no_event() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let reading = read(&program);

    let mut session = broker.accept();
    assert_eq!(session.sent(), subscribed());
    session.publish(WORK, "list", true);
    assert_eq!(session.sent(), unsubscribed());

    assert_eq!(reading.join().unwrap(), Ok(Some(b"list".to_vec())));
    drop(session);
    assert_eq!(program.next(), Event::Connected);
    assert_eq!(program.next(), Event::Disconnected);
}

#[test]
fn a_topic_with_no_retained_message_reads_as_none() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let reading = read(&program);

    let mut session = broker.accept();
    assert_eq!(session.sent(), subscribed());
    assert_eq!(session.sent(), unsubscribed());

    assert_eq!(reading.join().unwrap(), Ok(None));
}

#[test]
fn a_read_starts_again_when_the_session_ends_midway() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let reading = read(&program);

    assert_eq!(broker.accept().sent(), subscribed());
    let mut session = broker.accept();
    assert_eq!(session.sent(), subscribed());
    session.publish(WORK, "list", true);
    assert_eq!(session.sent(), unsubscribed());

    assert_eq!(reading.join().unwrap(), Ok(Some(b"list".to_vec())));
}

/// Without this, a message that exists would read as absent.
#[test]
fn a_read_that_the_broker_refuses_is_an_error() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let reading = read(&program);

    let mut session = broker.accept();
    session.refuse(WORK);
    assert_eq!(session.sent(), subscribed());
    assert_eq!(session.sent(), unsubscribed());

    assert_eq!(reading.join().unwrap(), Err(Refused::Denied(WORK.into())));
}

#[test]
fn a_message_that_a_filter_matches_arrives_as_an_event_too() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options.subscribe(["den/#"]));
    let reading = read(&program);

    let mut session = broker.accept();
    session.sent();
    assert_eq!(session.sent(), subscribed());
    session.publish(WORK, "list", true);
    assert_eq!(session.sent(), unsubscribed());

    assert_eq!(reading.join().unwrap(), Ok(Some(b"list".to_vec())));
    assert_eq!(program.next(), Event::Connected);
    let message = program.message();
    assert_eq!(message.topic, WORK);
    assert!(message.retained);
}

/// The end of the read would end the program's own subscription.
#[test]
fn a_topic_that_the_program_subscribes_to_is_not_read() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options.subscribe([WORK]));

    assert_eq!(
        wait(program.client.retained(WORK)),
        Err(Refused::Subscribed(WORK.into()))
    );
}
