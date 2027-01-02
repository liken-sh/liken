//! What a session has: its CONNECT, its subscriptions, and its messages.

use mqtt_client::fake_broker::{FakeBroker, Sent};
use mqtt_client::{Event, Options, Refused};

use crate::program::{LIMIT, start, wait};

#[test]
fn the_connect_has_the_identifier_and_the_will() {
    let broker = FakeBroker::new();
    let _program = start(&broker, |options| {
        options.will("den/availability", "offline")
    });

    let session = broker.accept();

    assert_eq!(session.client_id(), "test/den/tv");
    assert_eq!(
        session.will(),
        Some(("den/availability".into(), b"offline".to_vec()))
    );
}

#[test]
fn a_filter_added_later_is_in_each_later_session() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options.subscribe(["den/keys"]));
    let mut first = broker.accept();
    assert_eq!(program.next(), Event::Connected);

    program.client.subscribe("den/+/mark").unwrap();
    program.client.subscribe("den/+/mark").unwrap();
    assert_eq!(first.sent(), Some(Sent::Subscribe(vec!["den/keys".into()])));
    assert_eq!(
        first.sent(),
        Some(Sent::Subscribe(vec!["den/+/mark".into()]))
    );
    drop(first);

    assert_eq!(
        broker.accept().sent(),
        Some(Sent::Subscribe(vec![
            "den/keys".into(),
            "den/+/mark".into()
        ]))
    );
}

/// The broker can send a message and then end the connection at once.
#[test]
fn messages_arrive_with_whether_the_broker_had_them_before() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options.subscribe(["den/#"]));
    let mut session = broker.accept();
    // A socket that closes with something unread sends a reset, which would
    // take the messages with it.
    assert_eq!(session.sent(), Some(Sent::Subscribe(vec!["den/#".into()])));

    session.publish("den/focus", "tv", true);
    session.publish("den/keys", "enter", false);
    drop(session);

    assert_eq!(program.next(), Event::Connected);
    let messages = [program.message(), program.message()];
    assert_eq!(messages[0].topic, "den/focus");
    assert_eq!(messages.map(|message| message.retained), [true, false]);
    assert_eq!(program.next(), Event::Disconnected);
}

#[test]
fn a_subscription_that_cannot_work_is_logged() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| {
        options.subscribe(["den/keys", "den/#/x"])
    });
    let mut session = broker.accept();
    session.refuse("den/keys");

    assert_eq!(
        session.sent(),
        Some(Sent::Subscribe(vec!["den/keys".into()]))
    );
    assert_eq!(
        program.lines.recv_timeout(LIMIT).unwrap(),
        r#"the client does not subscribe to "den/#/x", because MQTT does not allow it as a filter"#
    );
    assert_eq!(
        program.lines.recv_timeout(LIMIT).unwrap(),
        r#"the broker refused the subscription to "den/keys", so no message of it arrives"#
    );
}

#[test]
fn a_message_that_mqtt_does_not_allow_is_refused_and_ends_no_session() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let mut session = broker.accept();
    assert_eq!(program.next(), Event::Connected);
    assert!(program.client.connected());

    let long = vec![0; mqtt_client::MAX_MESSAGE];
    let bytes = long.len() + "den/play".len();
    assert_eq!(
        program.client.try_record("den/play", long).err(),
        Some(Refused::TooLarge { bytes })
    );
    assert_eq!(
        program.client.event("den/+", "x"),
        Err(Refused::Topic("den/+".into()))
    );
    let longest = vec![0; mqtt_client::MAX_MESSAGE - "den/play".len()];
    program.client.state("den/play", longest.clone()).unwrap();

    assert_eq!(session.next_message().unwrap().payload, longest);
}

#[test]
fn the_log_says_when_the_client_comes_back() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);

    drop(broker.accept());
    let _session = broker.accept();

    let ended = program.lines.recv_timeout(LIMIT).unwrap();
    assert!(
        ended.starts_with("the connection to the broker ended, and the client connects again: "),
        "the line is {ended:?}"
    );
    assert_eq!(
        program.lines.recv_timeout(LIMIT).unwrap(),
        "the client connected to the broker again"
    );
}

#[test]
fn a_connection_runs_as_a_task_of_the_program() {
    let broker = FakeBroker::new();
    let options = Options::new(&broker.address(), "test/den/tv").unwrap();
    let (client, mut events, connection) = mqtt_client::open(options);
    let serving = std::thread::spawn(move || {
        let mut session = broker.accept();
        (session.next_message(), session.sent())
    });

    let first = wait(async {
        tokio::spawn(connection.run());
        let first = events.recv().await;
        client.record("den/play", "ended").await.unwrap();
        client.close(LIMIT).await.unwrap();
        first
    });
    let (ending, goodbye) = serving.join().unwrap();

    assert_eq!(first, Some(Event::Connected));
    assert_eq!(ending.unwrap().payload, b"ended");
    assert_eq!(goodbye, Some(Sent::Disconnect));
}
