// The rules that depend on how the broker answers, which a test over a
// socket cannot time exactly. The other rules have their tests in
// tests/broker/.

use std::sync::Arc;

use tokio::sync::Semaphore;

use super::*;

fn room() -> OwnedSemaphorePermit {
    Arc::new(Semaphore::new(1)).try_acquire_owned().unwrap()
}

fn online() -> Outbox {
    let mut outbox = Outbox::new(Vec::new());
    outbox.session_started();
    outbox
}

fn payloads(outbox: &mut Outbox) -> Vec<String> {
    std::iter::from_fn(|| outbox.next())
        .map(|request| match request {
            Request::Publish { payload, .. } => String::from_utf8(payload).unwrap(),
            other => panic!("{other:?} went out, want a message"),
        })
        .collect()
}

#[test]
fn messages_go_out_in_the_order_of_the_calls() {
    let mut outbox = online();
    outbox.event("a", b"1".to_vec()).unwrap();
    let _first = outbox.record("b", b"2".to_vec(), true, room()).unwrap();
    outbox.state("c", b"3".to_vec()).unwrap();
    let _second = outbox.record("d", b"4".to_vec(), true, room()).unwrap();

    assert_eq!(payloads(&mut outbox), ["1", "2", "3", "4"]);
}

#[test]
fn a_state_that_waits_goes_out_once_with_its_last_value() {
    let mut outbox = online();
    outbox.state("a", b"1".to_vec()).unwrap();
    outbox.state("a", b"2".to_vec()).unwrap();

    assert_eq!(payloads(&mut outbox), ["2"]);
}

#[test]
fn an_acknowledgement_makes_room_for_the_next_record() {
    let mut outbox = online();
    let receipts: Vec<_> = (0..=WINDOW)
        .map(|number| {
            outbox
                .record("a", format!("{number}").into_bytes(), true, room())
                .unwrap()
        })
        .collect();
    let first = payloads(&mut outbox);
    for packet in 1..=WINDOW as u16 {
        outbox.record_sent(packet);
    }

    // An acknowledgement that belongs to no record changes nothing.
    outbox.acknowledged(1000);
    let before = payloads(&mut outbox);
    outbox.acknowledged(2);
    let after = payloads(&mut outbox);

    assert_eq!(first.len(), WINDOW);
    assert_eq!(before, [""; 0]);
    assert_eq!(after, [format!("{WINDOW}")]);
    assert_eq!(receipts.len() - 1, outbox.undelivered());
}

#[test]
fn events_are_refused_when_the_broker_reads_nothing() {
    let mut outbox = online();
    for _ in 0..MOST_WAITING {
        outbox.event("a", Vec::new()).unwrap();
    }

    assert_eq!(outbox.event("a", Vec::new()), Err(Refused::Full));
}

#[test]
fn a_read_that_nobody_waits_for_does_not_start_again() {
    let mut outbox = online();
    drop(outbox.read("a").unwrap());
    outbox.session_ended();
    outbox.session_started();

    assert_eq!(outbox.next(), None);
}

#[test]
fn an_answer_to_no_question_is_passed_over() {
    assert_eq!(online().answered(7, &[true]), [""; 0]);
}
