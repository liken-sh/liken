// A play request that the bus refuses, because there is no session with
// the broker. It waits as long as its loading state is on the screen.

use super::*;

const PRESS: f64 = 3.0;

// The browser on a movie page with focus on Play, while the broker is
// away.
fn offline() -> (Browser<Fake, NoArt>, FakeBus) {
    let (mut browser, bus) = playing(vec![one_item()]);
    browser.key("enter");
    browser.key("enter");
    browser.tick(PRESS);
    bus.offline.store(true, Ordering::SeqCst);
    (browser, bus)
}

// A session starts, and the browser folds the word of it.
fn connects(browser: &mut Browser<Fake, NoArt>, bus: &FakeBus) {
    bus.offline.store(false, Ordering::SeqCst);
    folds(browser, bus, Moment::Connected);
}

fn folds(browser: &mut Browser<Fake, NoArt>, bus: &FakeBus, moment: Moment) {
    *bus.inbound.lock().expect("no test panics with the lock") = vec![moment];
    browser.pump(PRESS + 1.0);
}

#[test]
fn a_request_goes_out_at_the_next_session_while_its_loading_state_stands() {
    let (mut browser, bus) = offline();
    browser.key("enter");
    assert!(published_nothing(&bus));

    connects(&mut browser, &bus);

    assert_eq!(published(&bus)["slug"], "some-film-1999");
    assert!(browser.curtain_stands());
}

#[test]
fn a_request_still_waits_when_the_new_session_ends_before_it_goes_out() {
    let (mut browser, bus) = offline();
    browser.key("enter");
    folds(&mut browser, &bus, Moment::Connected);
    assert!(published_nothing(&bus));

    connects(&mut browser, &bus);

    assert_eq!(published(&bus)["slug"], "some-film-1999");
}

#[test]
fn a_request_that_waited_goes_out_once() {
    let (mut browser, bus) = offline();
    browser.key("enter");
    connects(&mut browser, &bus);

    connects(&mut browser, &bus);

    assert_eq!(requests(&bus).len(), 1);
}

#[test]
fn a_request_the_bus_took_is_not_sent_again_at_the_next_session() {
    let (mut browser, bus) = offline();
    bus.offline.store(false, Ordering::SeqCst);
    browser.key("enter");

    connects(&mut browser, &bus);

    assert_eq!(requests(&bus).len(), 1);
    assert!(browser.curtain_stands());
}

#[test]
fn back_forgets_the_request_that_waits() {
    let (mut browser, bus) = offline();
    browser.key("enter");

    browser.key("escape");

    connects(&mut browser, &bus);
    assert!(published_nothing(&bus));
}

#[test]
fn another_choice_after_back_is_the_one_that_goes_out() {
    let (mut browser, bus) = offline();
    browser.key("enter");
    browser.key("escape");
    browser.source.items[0].slug = "another-film-2001".into();

    browser.key("enter");

    connects(&mut browser, &bus);
    assert_eq!(published(&bus)["slug"], "another-film-2001");
}

// The offer at the end of a film reaches the browser while the loading
// state still stands, so the state passes from one choice to the next.
#[test]
fn an_offer_taken_over_the_standing_state_replaces_the_request_that_waits() {
    let (mut browser, bus) = offline();
    browser.key("enter");
    browser.source.items[0].slug = "another-film-2001".into();

    let offer = serde_json::json!({
        "library": "screening/films",
        "selection": {"movie": {"id": "movies:2"}},
    });
    folds(
        &mut browser,
        &bus,
        Moment::PlayNext(offer.to_string().into_bytes()),
    );

    connects(&mut browser, &bus);
    assert_eq!(published(&bus)["slug"], "another-film-2001");
}

// The shade comes down after a time with no press, so nobody waits at the
// screen, and the wake shows the page and not the loading state.
#[test]
fn the_shade_forgets_the_request_that_waits() {
    let (mut browser, bus) = offline();
    browser.key("enter");

    folds(&mut browser, &bus, Moment::Sleep);

    connects(&mut browser, &bus);
    assert!(published_nothing(&bus));
}

#[test]
fn the_log_follows_a_request_that_waits_until_it_goes_out() {
    let (mut browser, bus) = offline();
    let lines = super::lines::kept(&mut browser);
    browser.key("enter");
    connects(&mut browser, &bus);

    let printed = lines.take();

    let ends = |end: &str| printed.iter().any(|line| line.ends_with(end));
    assert!(
        ends(
            "waits for the next session with the broker, because the client has no session with the broker"
        ),
        "{printed:?}"
    );
    assert!(
        ends(&format!(
            "sent the request that waited, for 1 file on {PLAY_TOPIC}"
        )),
        "{printed:?}"
    );
}

#[test]
fn the_log_says_why_a_request_that_waits_is_forgotten() {
    let (mut browser, _bus) = offline();
    let lines = super::lines::kept(&mut browser);
    browser.key("enter");
    browser.key("escape");

    let printed = lines.take();

    let forgot = |line: &String| {
        line.ends_with("forgot the request that waited, because its loading state left the screen")
    };
    assert!(printed.iter().any(forgot), "{printed:?}");
}
