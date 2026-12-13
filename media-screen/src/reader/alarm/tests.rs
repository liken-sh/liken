// These tests use real threads. Each `wait` runs on its own thread and sends
// its result on a channel, so a test can check whether the wait has returned.

use std::sync::Arc;
use std::sync::mpsc;
use std::time::{Duration, Instant};

use super::*;

const LIMIT: Duration = Duration::from_secs(5);

/// Wait for the alarm to enter the condition variable, before the test
/// signals it. Both operations take the same lock.
fn waiting(alarm: &Arc<Alarm>, deadline: Option<Instant>) -> mpsc::Receiver<bool> {
    let parked = alarm.next_wait();
    let signals = alarm.signal_count();
    let (result, results) = mpsc::channel();
    let alarm = Arc::clone(alarm);
    std::thread::spawn(move || result.send(alarm.wait(signals, deadline)));
    assert_eq!(parked.recv_timeout(LIMIT), Ok(deadline));
    results
}

#[test]
fn a_wait_with_no_deadline_blocks_until_a_signal() {
    let alarm = Arc::new(Alarm::default());
    let results = waiting(&alarm, None);

    assert_eq!(results.try_recv(), Err(mpsc::TryRecvError::Empty));
    alarm.signal();
    assert_eq!(results.recv_timeout(LIMIT), Ok(true));
}

#[test]
fn a_wait_ends_at_its_deadline() {
    let alarm = Alarm::default();
    assert!(alarm.wait(alarm.signal_count(), Some(Instant::now())));
}

#[test]
fn a_wait_for_a_late_deadline_ends_on_a_signal() {
    let alarm = Arc::new(Alarm::default());
    let results = waiting(&alarm, Some(Instant::now() + Duration::from_secs(3600)));

    alarm.signal();

    assert_eq!(results.recv_timeout(LIMIT), Ok(true));
}

#[test]
fn a_signal_before_the_wait_starts_is_not_lost() {
    let alarm = Alarm::default();
    let signals = alarm.signal_count();

    alarm.signal();

    assert!(
        alarm.wait(signals, None),
        "the wait after an earlier signal returned false, want true"
    );
}

#[test]
fn a_closed_alarm_ends_every_wait() {
    let alarm = Arc::new(Alarm::default());
    let results = waiting(&alarm, None);

    alarm.close();

    assert_eq!(results.recv_timeout(LIMIT), Ok(false));
    assert!(
        !alarm.wait(alarm.signal_count(), None),
        "a wait on a closed alarm returned true, want false"
    );
}
