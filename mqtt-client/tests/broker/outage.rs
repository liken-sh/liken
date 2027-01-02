//! What happens to a message that a program gives while there is no session.

use mqtt_client::fake_broker::{FakeBroker, Publish, Sent};
use mqtt_client::{Event, Refused};

use crate::program::{Program, start, wait};

/// A program that subscribes, whose first session ended.
fn in_an_outage(broker: &FakeBroker) -> Program {
    let program = start(broker, |options| options.subscribe(["den/keys"]));
    drop(broker.accept());
    assert_eq!(program.next(), Event::Connected);
    assert_eq!(program.next(), Event::Disconnected);
    program
}

fn published(topic: &str, payload: &str, retained: bool) -> Option<Sent> {
    Some(Sent::Publish(Publish {
        topic: topic.into(),
        payload: payload.into(),
        retained,
        packet: None,
    }))
}

#[test]
fn a_request_made_during_an_outage_is_not_sent_after_it() {
    let broker = FakeBroker::new();
    let program = in_an_outage(&broker);

    let refused = program.client.event("den/plays", "stale");
    let mut session = broker.accept();
    assert_eq!(program.next(), Event::Connected);
    program.client.event("den/plays", "fresh").unwrap();

    assert_eq!(refused, Err(Refused::Offline));
    assert_eq!(
        session.sent(),
        Some(Sent::Subscribe(vec!["den/keys".into()]))
    );
    assert_eq!(session.sent(), published("den/plays", "fresh", false));
}

#[test]
fn a_request_made_before_the_first_session_is_not_sent_later() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);

    let refused = program.client.event("den/plays", "stale");
    let mut session = broker.accept();
    assert_eq!(program.next(), Event::Connected);
    program.client.event("den/plays", "fresh").unwrap();

    assert_eq!(refused, Err(Refused::Offline));
    assert_eq!(session.sent(), published("den/plays", "fresh", false));
}

#[test]
fn a_client_that_published_much_in_an_outage_subscribes_and_hears() {
    let broker = FakeBroker::new();
    let program = in_an_outage(&broker);

    for press in 0..200 {
        let _ = program.client.event("den/plays", format!("{press}"));
        program
            .client
            .state("den/panel", format!("{press}"))
            .unwrap();
    }
    let mut session = broker.accept();
    session.publish("den/keys", "enter", false);

    assert_eq!(
        session.sent(),
        Some(Sent::Subscribe(vec!["den/keys".into()]))
    );
    assert_eq!(session.sent(), published("den/panel", "199", true));
    assert_eq!(program.next(), Event::Connected);
    assert_eq!(program.message().payload, b"enter");
}

#[test]
fn a_mark_made_in_an_outage_arrives_once_the_broker_is_back() {
    let broker = FakeBroker::new();
    let program = in_an_outage(&broker);

    let receipt = program.client.try_record("den/marks/1", "watched").unwrap();
    let mark = broker.accept().next_message().unwrap();

    assert_eq!(mark.topic, "den/marks/1");
    assert_eq!(mark.payload, b"watched");
    assert!(mark.retained);
    assert_eq!(wait(receipt), Ok(()));
}

#[test]
fn a_state_is_sent_again_in_each_session() {
    let broker = FakeBroker::new();
    let program = start(&broker, |options| options);
    program.client.state("den/availability", "online").unwrap();
    program.client.state("den/report", "playing").unwrap();

    let first = broker.accept().next_message().unwrap();
    program.client.forget("den/report");
    let mut session = broker.accept();
    let second = session.next_message().unwrap();
    program.client.state("den/after", "last").unwrap();

    assert_eq!(first.topic, "den/availability");
    assert_eq!(second, first);
    // The state that the program forgot is not sent again.
    assert_eq!(session.next_message().unwrap().topic, "den/after");
}
