// The rest on a wall: what the browser asks the art store for once
// focus stands still, and when it asks for nothing.

use super::*;

#[test]
fn a_press_on_a_wall_schedules_the_rest() {
    let mut browser = resting(3);
    browser.minute = Some(MINUTE);
    assert_eq!(browser.next_frame(0.0), Some(REST));
}

#[test]
fn a_rest_on_a_wall_asks_for_the_backdrop_at_page_size() {
    let mut browser = resting(3);

    browser.tick(REST);
    browser.minute = Some(TURN);

    assert_eq!(browser.next_frame(REST), Some(TURN));
    assert!(browser.store.get_mut().asked.contains(&(
        "screening/films".into(),
        "movies:1.backdrop.jpg".into(),
        1920,
        1080
    )));
}

#[test]
fn a_press_before_the_rest_moves_the_ask_to_the_item_it_lands_on() {
    let mut browser = resting(3);
    browser.tick(0.1);
    browser.key("right");

    browser.tick(REST);
    let early: Vec<&(String, String, u32, u32)> = browser
        .store
        .get_mut()
        .asked
        .iter()
        .filter(|(_, _, width, _)| *width == 1920)
        .collect();
    assert!(early.is_empty());

    browser.tick(0.1 + REST);
    let asked = &browser.store.get_mut().asked;
    assert!(asked.contains(&(
        "screening/films".into(),
        "movies:2.backdrop.jpg".into(),
        1920,
        1080
    )));
}

#[test]
fn a_page_schedules_no_rest() {
    let mut browser = resting(3);
    browser.key("enter");
    browser.minute = Some(TURN);
    assert_eq!(browser.next_frame(STILL), Some(TURN));
}

#[test]
fn the_band_schedules_no_rest() {
    let mut browser = resting(3);
    browser.key("up");
    browser.minute = Some(TURN);
    assert_eq!(browser.next_frame(STILL), Some(TURN));
}

#[test]
fn a_series_wall_rests_on_the_backdrop_of_the_page_it_opens() {
    let mut browser = browser(3);
    browser.tick(0.0);
    browser.key("right");
    browser.key("enter");
    browser.minute = Some(MINUTE);
    assert_eq!(browser.next_frame(0.0), Some(REST));

    browser.tick(REST);

    assert!(browser.store.get_mut().asked.contains(&(
        "screening/serials".into(),
        "series:1.backdrop.jpg".into(),
        1920,
        1080
    )));
}

#[test]
fn a_window_of_another_size_asks_for_a_backdrop_of_that_size() {
    let mut browser = resting(3).with_page((1280, 720));
    browser.tick(REST);
    assert!(browser.store.get_mut().asked.contains(&(
        "screening/films".into(),
        "movies:1.backdrop.jpg".into(),
        1280,
        720
    )));
}

#[test]
fn a_movie_with_no_backdrop_asks_for_nothing() {
    let mut browser = browser(3);
    browser.tick(0.0);
    browser.key("enter");
    browser.source.movies = 0;

    browser.tick(REST);

    assert!(browser.store.get_mut().asked.is_empty());
}

// The page a row opens composes its ground at its own shape, so a rest that
// asks for another shape composes one that nothing draws.
#[test]
fn the_rest_asks_for_the_shape_of_the_page_the_focus_opens() {
    let on_a_wall = |keys: &[&str]| {
        let mut browser = browser(3);
        browser.tick(0.0);
        keys.iter().for_each(|key| {
            browser.key(key);
        });
        browser
    };
    let cases = [
        ("films", on_a_wall(&["enter"]), Shape::Film),
        ("serials", on_a_wall(&["right", "enter"]), Shape::Series),
        ("franchise", on_a_franchise(), Shape::Film),
        ("banner", on_a_banner(), Shape::Series),
    ];
    for (name, mut browser, shape) in cases {
        browser.tick(0.0);
        browser.store.get_mut().grounds.clear();
        browser.tick(REST);
        // The banner asks for its own card too, on every frame.
        let mut asked = browser.store.get_mut().grounds.iter();
        let page = asked.find(|request| request.shape != Shape::Card);
        assert_eq!(page.expect("the rest asks").shape, shape, "{name}");
    }
}

// The home page with its banner under focus, and a press around both its
// titles, so focus rests on the first of them, a series.
fn on_a_banner() -> Browser<Fake, NoArt> {
    let mut browser = with_recent();
    browser.tick(0.0);
    browser.key("right");
    browser.key("right");
    browser
}

fn with_recent() -> Browser<Fake, NoArt> {
    Browser::new(
        Fake {
            movies: 3,
            recent: true,
            ..Fake::default()
        },
        NoArt::default(),
    )
}

fn on_a_franchise() -> Browser<Fake, NoArt> {
    let mut browser = with_recent();
    for _ in 0..5 {
        browser.key("down");
    }
    browser.key("enter");
    let _ = showing_franchise(&browser);
    browser
}
