// A touch read on the reader thread: the screen on top keeps its bars while
// the plays are read off the frame thread, and reads its progress from the
// copy when it lands. A copy for a screen that was left is dropped, and a
// burst of touches costs one read more than the one in flight.

use std::sync::mpsc::{self, Receiver};
use std::time::{Duration, Instant};

use super::*;

// A browser whose catalog answers a second source, with one person in the
// room and the serials wall open, and the reads of the open settled.
fn on_the_serials_wall() -> (Browser<Fake, NoArt>, Receiver<()>) {
    let mut browser = Browser::new(
        Fake {
            movies: 3,
            threaded: true,
            ..Fake::default()
        },
        NoArt::default(),
    )
    .with_audience(
        vec![crate::audience::Person {
            name: "first".into(),
            display_name: "First".into(),
            thumbnail: None,
        }],
        vec!["first".into()],
    );
    let (sender, wakes) = mpsc::channel();
    browser.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    browser.pump(1.0);
    settle(&mut browser, &wakes, 1.0);
    browser.key("right");
    browser.key("enter");
    assert_eq!(showing_wall(&browser).slots.name, "serials");
    browser
        .source
        .series_reached
        .insert((SERIALS.to_string(), SERIAL.to_string()), 0.5);
    browser.source.calls.clear();
    (browser, wakes)
}

// Pump on every wake at this second until the reader holds nothing in
// flight.
fn settle(browser: &mut Browser<Fake, NoArt>, wakes: &Receiver<()>, at: f64) {
    let deadline = Instant::now() + Duration::from_secs(5);
    while browser.reader.reading() {
        let left = deadline.saturating_duration_since(Instant::now());
        wakes.recv_timeout(left).expect("the read wakes the loop");
        browser.pump(at);
    }
}

fn touch_the_serial(browser: &mut Browser<Fake, NoArt>) {
    browser.source.touched = vec![Touched {
        works: vec![(SERIALS.to_string(), SERIAL.to_string())],
        people: vec!["first".into()],
    }];
}

fn serial_share(browser: &Browser<Fake, NoArt>) -> Option<f32> {
    showing_wall(browser).slots.items[0].reached.share
}

#[test]
fn a_touch_reads_no_progress_on_the_frame_thread_and_the_bar_moves_when_the_copy_lands() {
    let (mut browser, wakes) = on_the_serials_wall();
    touch_the_serial(&mut browser);

    browser.pump(3.0);

    assert!(browser.reader.reading());
    assert!(!browser.source.calls.contains(&"series_reach"));
    assert_eq!(serial_share(&browser), None);

    settle(&mut browser, &wakes, 4.0);

    assert!(browser.source.calls.contains(&"adopt_plays"));
    assert_eq!(serial_share(&browser), Some(0.5));
}

// The films wall that took the serials wall's place draws none of the
// touched works, so the copy that lands reads none of its bars, and a play
// of a film the read would have found stays undrawn until a touch of its
// own.
#[test]
fn a_copy_that_lands_after_the_screen_was_left_is_dropped() {
    let (mut browser, wakes) = on_the_serials_wall();
    let gate = browser.source.plays_gate.clone();
    let held = gate.lock().unwrap();
    touch_the_serial(&mut browser);
    browser.pump(3.0);

    browser.key("escape");
    browser.key("left");
    browser.key("enter");
    assert_eq!(showing_wall(&browser).slots.name, "films");
    browser.source.reached.insert(
        ("screening/films".to_string(), "movies:2".to_string()),
        super::resume::reached(2_700, 5_400, (0, 0), 60),
    );
    drop(held);
    settle(&mut browser, &wakes, 4.0);

    assert_eq!(showing_wall(&browser).slots.items[1].reached.share, None);
}

// A room that changed while the read ran read its own progress when it
// changed, so the copy read for the room before is not adopted. The new
// room's own read draws the same bar here, so the outcome is the copy that
// was never taken.
#[test]
fn a_copy_that_lands_after_the_room_changed_is_dropped() {
    let (mut browser, wakes) = on_the_serials_wall();
    let gate = browser.source.plays_gate.clone();
    let held = gate.lock().unwrap();
    touch_the_serial(&mut browser);
    browser.pump(3.0);

    let lapsed = crate::audience::IDLE_SECONDS + 10.0;
    browser.tick(lapsed);
    drop(held);
    settle(&mut browser, &wakes, lapsed);

    assert!(!browser.source.calls.contains(&"adopt_plays"));
}

#[test]
fn touches_while_a_read_is_in_flight_cost_one_read_more() {
    let (mut browser, wakes) = on_the_serials_wall();
    let gate = browser.source.plays_gate.clone();
    let held = gate.lock().unwrap();
    for at in [3.0, 3.1, 3.2] {
        touch_the_serial(&mut browser);
        browser.pump(at);
    }

    drop(held);
    settle(&mut browser, &wakes, 4.0);

    assert_eq!(browser.source.plays_reads.load(Ordering::SeqCst), 2);
    assert_eq!(serial_share(&browser), Some(0.5));
}

// A copy the browser's source refuses, because a write of any play moved
// the file after the ask, is asked for again, and the bar moves when the
// second copy lands.
#[test]
fn a_refused_copy_is_read_again_and_the_bar_then_moves() {
    let (mut browser, wakes) = on_the_serials_wall();
    browser.source.refusals = 1;
    touch_the_serial(&mut browser);

    browser.pump(3.0);
    settle(&mut browser, &wakes, 4.0);

    assert_eq!(browser.source.plays_reads.load(Ordering::SeqCst), 2);
    assert_eq!(serial_share(&browser), Some(0.5));
}
