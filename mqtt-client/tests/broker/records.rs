//! A record arrives, whatever the broker does with its acknowledgements.

use mqtt_client::fake_broker::{FakeBroker, Sent, Session};
use mqtt_client::{Event, Refused};

use crate::program::{start, wait};

/// The next record, with its packet identifier, and not acknowledged.
fn record(session: &mut Session) -> (String, u16) {
    match session.sent() {
        Some(Sent::Publish(publish)) => (
            String::from_utf8(publish.payload).unwrap(),
            publish.packet.expect("a record has a packet identifier"),
        ),
        other => panic!("the client sent {other:?}, want a record"),
    }
}

#[test]
fn a_record_that_was_not_acknowledged_is_sent_again() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let first = program.client.try_record("den/marks/1", "one").unwrap();
    let second = program.client.try_record("den/marks/2", "two").unwrap();

    let mut session = broker.accept();
    let (one, packet) = record(&mut session);
    let (two, _) = record(&mut session);
    session.acknowledge(packet);
    assert_eq!(wait(first), Ok(()));
    drop(session);
    let again = broker.accept().next_message().unwrap();

    assert_eq!([one, two], ["one", "two"]);
    assert_eq!(again.payload, b"two");
    assert_eq!(wait(second), Ok(()));
}

#[test]
fn a_thousand_records_arrive_in_their_order() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    let writer = program.client.clone();
    let writing = std::thread::spawn(move || {
        wait(async {
            let mut receipts = Vec::new();
            for number in 0..1000 {
                receipts.push(writer.record("den/plays", format!("{number}")).await?);
            }
            for receipt in receipts {
                receipt.await.expect("the record has no acknowledgement");
            }
            Ok::<_, Refused>(())
        })
    });

    let mut session = broker.accept();
    let arrived: Vec<Vec<u8>> = (0..1000)
        .map(|_| session.next_message().unwrap().payload)
        .collect();

    let sent: Vec<Vec<u8>> = (0..1000)
        .map(|number| format!("{number}").into_bytes())
        .collect();
    assert_eq!(arrived, sent);
    assert_eq!(writing.join().unwrap(), Ok(()));
}

#[test]
fn a_broker_that_never_acknowledges_gets_everything_else() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options.record_limit(200));
    let mut session = broker.accept();
    assert_eq!(program.next(), Event::Connected);

    for number in 0..200 {
        program
            .client
            .try_record("den/marks", format!("{number}"))
            .unwrap();
    }
    program.client.event("den/plays", "play").unwrap();
    session.publish("den/keys", "enter", false);

    let first_event = std::iter::from_fn(|| session.sent())
        .position(|sent| matches!(sent, Sent::Publish(publish) if publish.packet.is_none()));
    assert!(
        first_event.is_some_and(|records| records < 200),
        "the event came after {first_event:?} records, want it ahead of some"
    );
    assert_eq!(program.message().payload, b"enter");
    // The list is full, so the next one has to wait.
    assert_eq!(
        program.client.try_record("den/marks", "more").err(),
        Some(Refused::Full)
    );
}

#[test]
fn a_record_waits_for_room_and_loses_nothing() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options.record_limit(1));
    let writer = program.client.clone();
    let writing = std::thread::spawn(move || {
        wait(async {
            writer.record("den/marks", "one").await?;
            writer.record_unretained("den/marks", "two").await
        })
    });

    let mut session = broker.accept();
    let (one, packet) = record(&mut session);
    session.acknowledge(packet);
    let two = session.next_message().unwrap();

    assert_eq!(one, "one");
    assert_eq!(two.payload, b"two");
    assert!(!two.retained, "a record without a copy has the retain flag");
    assert!(writing.join().unwrap().is_ok());
}

/// An older report that followed the end of a film would say that it plays.
#[test]
fn a_record_takes_the_place_of_the_state_of_its_topic() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    program.client.state("den/play", "playing").unwrap();
    let ending = program.client.try_record("den/play", "ended").unwrap();

    let first = broker.accept().next_message().unwrap();
    assert_eq!(wait(ending), Ok(()));
    let mut session = broker.accept();
    assert_eq!(program.next(), Event::Connected);
    program.client.state("den/after", "last").unwrap();

    assert_eq!(first.payload, b"ended");
    assert_eq!(session.next_message().unwrap().topic, "den/after");
}

#[test]
fn a_state_made_after_a_record_of_its_topic_stays() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    program.client.try_record("den/play", "ended").unwrap();
    program.client.state("den/play", "playing").unwrap();

    let mut session = broker.accept();
    let payloads = [(); 2].map(|()| session.next_message().unwrap().payload);

    assert_eq!(payloads, [b"ended".to_vec(), b"playing".to_vec()]);
}
