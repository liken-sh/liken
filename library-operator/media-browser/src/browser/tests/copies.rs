// The totals of the main copies as they arrive on the bus, and the mark of
// a catalog that is still arriving: where it shows, the frames it asks for,
// and what it leaves alone.

use super::*;
use crate::bus::totals::Topics;

const CATALOG: &str = "liken/library/catalogs/house/totals";
const PROGRESS: &str = "liken/library/progress/house/totals";

fn message(topic: &str, payload: &str) -> Moment {
    Moment::Message {
        topic: topic.into(),
        payload: payload.as_bytes().to_vec(),
        retained: true,
    }
}

// The browser on a bus that carries these messages, after one pass.
fn told(moments: Vec<Moment>) -> (Browser<Fake, NoArt>, FakeBus) {
    let (browser, bus) = on_bus(3, moments);
    let mut browser = browser.with_totals(Topics {
        catalog: CATALOG.into(),
        progress: PROGRESS.into(),
    });
    browser.minute = Some(MINUTE);
    browser.pump(0.0);
    (browser, bus)
}

// A second after every motion that starts at the first one, and before the
// focus outline's first breath.
const RESTED: f64 = 2.5;

// One count of a store where this screen has this many rows of a thousand.
fn count(store: Store, held: u64) -> (Store, Compared) {
    let rows = |rows| Rows::from([("films".to_string(), rows)]);
    (store, Compared::new(&rows(held), &rows(1_000)))
}

// The browser that took this count of the catalog at the first second, and
// drew a frame once every motion ended. The answer is whether the count
// was a frame to draw.
fn holding(held: u64) -> (Browser<Fake, NoArt>, FakeBus, bool) {
    let (mut browser, bus) = told(Vec::new());
    browser.source.counted = vec![count(Store::Catalog, held)];
    let drawn = browser.pump(1.0);
    browser.tick(RESTED);
    browser.minute = Some(MINUTE);
    (browser, bus, drawn)
}

#[test]
fn each_total_reaches_the_source_under_its_store() {
    let (browser, _bus) = told(vec![
        message(CATALOG, r#"{"tables":{"films":3}}"#),
        message(PROGRESS, r#"{"tables":{"plays":2}}"#),
        message("liken/library/other", r#"{"tables":{"films":9}}"#),
        message(CATALOG, "not the totals"),
        message(PROGRESS, ""),
    ]);

    assert_eq!(
        browser.source.expected,
        [
            (Store::Catalog, Some(Rows::from([("films".into(), 3)]))),
            (Store::Progress, Some(Rows::from([("plays".into(), 2)]))),
            (Store::Progress, None),
        ]
    );
}

#[test]
fn the_mark_shows_only_while_the_catalog_lacks_a_real_part() {
    for (held, shown) in [
        (0, true),
        (470, true),
        (969, true),
        (970, false),
        (1_000, false),
    ] {
        let (browser, _bus, drawn) = holding(held);
        assert_eq!(browser.strip().unwrap().filling.is_some(), shown, "{held}");
        assert_eq!(drawn, shown, "{held}");
    }
}

#[test]
fn a_progress_copy_that_lacks_rows_draws_no_mark() {
    let (mut browser, _bus) = told(Vec::new());
    browser.source.counted = vec![count(Store::Progress, 0)];

    assert!(!browser.pump(1.0));

    assert!(browser.strip().unwrap().filling.is_none());
}

#[test]
fn a_cleared_total_takes_the_mark_away() {
    let (mut browser, bus, _) = holding(470);
    bus.inbound.lock().unwrap().push(message(CATALOG, ""));

    browser.pump(4.0);
    browser.tick(6.0);

    assert!(browser.strip().unwrap().filling.is_none());
}

// The frames a resting browser asks for with the mark and without it. A
// whole catalog asks for nothing before the outline's next breath.
#[test]
fn only_a_mark_that_shows_asks_for_frames() {
    let next = |held| {
        let (browser, _bus, _) = holding(held);
        browser.next_frame(RESTED)
    };
    let (still, _bus) = told(Vec::new());

    let pulse = next(470).expect("the mark pulses");
    assert!(pulse > RESTED && pulse < RESTED + 0.2, "{pulse}");
    assert_eq!(next(1_000), still.next_frame(RESTED));
}

// Under the shade nobody sees the mark, so a count is no frame and the mark
// asks for none.
#[test]
fn a_hidden_screen_draws_no_mark() {
    let (mut browser, bus, _) = holding(470);
    bus.inbound.lock().unwrap().push(Moment::Sleep);
    browser.pump(4.0);

    browser.source.counted = vec![count(Store::Catalog, 600)];
    assert!(!browser.pump(5.0));

    assert_eq!(browser.next_frame(5.0), None);
}

#[test]
fn the_source_yields_to_a_film_from_its_start_to_its_end() {
    let (mut browser, bus) = told(Vec::new());
    let cases = [
        (Activity::Starting, true),
        (Activity::Playing, true),
        (Activity::Idle, false),
    ];
    for (at, (activity, playing)) in cases.into_iter().enumerate() {
        bus.inbound.lock().unwrap().push(status(activity));
        browser.pump(1.0 + at as f64);
        assert_eq!(browser.source.playing, playing, "{activity:?}");
    }
}

// The mark is no target: left from the glass goes to the circles or
// nowhere, as it does with no mark.
#[test]
fn focus_never_lands_on_the_mark() {
    let walk = |held| {
        let (mut browser, _bus, _) = holding(held);
        browser.enter_strip();
        let moved = browser.key("left");
        (moved, browser.strip().unwrap().focused(1920.0))
    };

    assert_eq!(walk(470), walk(1_000));
}
