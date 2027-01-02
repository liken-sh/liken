// A recommendation from the page of a title, at the browser: the mark, the
// picker it raises, the press on the bus, and the page and the home page as
// the store's rows arrive.

use super::resume::{reached, row};
use super::*;
use crate::catalog::recommend::{Given, Pair};
use crate::screens::movie::watch::Mark;

const RECOMMENDATIONS: &str = "liken/library/recommendations/house";
const NOW: i64 = 1_759_140_000;
const FILMS: &str = "screening/films";
const FILM: &str = "movies:1";

// The browser on a bus as the `den` screen of a household of three, with
// these people at the screen and the home page read for them.
fn household(here: &[&str], ready: impl FnOnce(&mut Fake)) -> (Browser<Fake, NoArt>, FakeBus) {
    let (mut browser, bus) = playing(vec![one_item()]);
    browser.source.identity = Identity {
        aliases: [("tmdb".to_string(), "7001".to_string())].into(),
        ..Identity::default()
    };
    ready(&mut browser.source);
    let people = ["ada", "bo", "cy"].map(|name| crate::audience::Person {
        name: name.into(),
        display_name: name.to_uppercase(),
        thumbnail: None,
    });
    let mut browser = browser
        .with_recommendations(RECOMMENDATIONS.into(), "den".into())
        .with_audience(people.into(), names(here));
    browser.now = || NOW;
    browser.pump(0.0);
    (browser, bus)
}

fn names(people: &[&str]) -> Vec<String> {
    people.iter().map(|name| (*name).to_string()).collect()
}

// What the store says of a title that these people recommended to these
// others.
fn told(by: &[&str], to: &[(&str, &str)]) -> Recommendations {
    Recommendations {
        by: names(by),
        to: to
            .iter()
            .map(|(recommender, recipient)| Given {
                person: (*recipient).to_string(),
                pairs: vec![Pair {
                    recommendation: "recommend-den-1".into(),
                    recommender: (*recommender).to_string(),
                    recipient: (*recipient).to_string(),
                }],
            })
            .collect(),
    }
}

// Open the first film's page by the wall of its library.
fn on_the_film(here: &[&str], ready: impl FnOnce(&mut Fake)) -> (Browser<Fake, NoArt>, FakeBus) {
    let (mut browser, bus) = household(here, ready);
    browser.key("enter");
    browser.key("enter");
    assert_eq!(showing_page(&browser).id, FILM);
    (browser, bus)
}

// Put focus on the mark that recommends the film, and press it.
fn ask(browser: &mut Browser<Fake, NoArt>) {
    let index = showing_page(browser)
        .marks()
        .iter()
        .position(|mark| *mark == Mark::Recommend)
        .expect("the page has the mark");
    browser.key("down");
    for _ in 0..index {
        browser.key("right");
    }
    browser.key("enter");
}

// Every recommendation the browser published, in order.
fn sent(bus: &FakeBus) -> Vec<serde_json::Value> {
    bus.published
        .lock()
        .expect("no test panics with the lock")
        .iter()
        .filter(|(topic, _, kept)| topic.starts_with(RECOMMENDATIONS) && *kept == Kept::Each)
        .map(|(_, payload, _)| serde_json::from_slice(payload).expect("the press is JSON"))
        .collect()
}

fn deliver(bus: &FakeBus, moment: Moment) {
    bus.inbound
        .lock()
        .expect("no test panics with the lock")
        .push(moment);
}

fn chosen(browser: &Browser<Fake, NoArt>) -> Option<Vec<String>> {
    browser
        .recommending
        .picker
        .as_ref()
        .map(|picker| picker.chosen())
}

#[test]
fn a_film_goes_to_the_people_chosen_and_its_page_says_so_at_once() {
    let (mut browser, bus) = on_the_film(&["ada"], |_| {});

    ask(&mut browser);
    for key in ["enter", "right", "enter", "down", "enter"] {
        browser.key(key);
    }

    assert_eq!(chosen(&browser), None);
    assert_eq!(showing_page(&browser).told.to, names(&["bo", "cy"]));
    assert_eq!(
        sent(&bus),
        [serde_json::json!({
            "act": "recommend",
            "kind": "movie",
            "from": ["ada"],
            "to": ["bo", "cy"],
            "aliases": {"tmdb": "7001"},
            "player": "den",
            "at": NOW,
        })]
    );
}

#[test]
fn the_picker_starts_with_the_people_who_have_it_and_takes_it_from_the_ones_who_leave() {
    let (mut browser, bus) = on_the_film(&["ada"], |source| {
        source.told.insert(FILM.into(), told(&[], &[("ada", "bo")]));
    });

    ask(&mut browser);
    assert_eq!(chosen(&browser), Some(names(&["bo"])));
    for key in ["enter", "down", "enter"] {
        browser.key(key);
    }

    assert_eq!(showing_page(&browser).told.to, names(&[]));
    assert_eq!(sent(&bus)[0]["act"], "withdraw");
}

#[test]
fn a_press_that_changes_nothing_sends_nothing() {
    let cases: &[&[&str]] = &[
        &["enter", "escape"],
        &["enter", "backspace"],
        &["enter", "home"],
        &["enter", "people"],
        &["down", "enter"],
    ];
    for keys in cases {
        let (mut browser, bus) = on_the_film(&["ada"], |_| {});
        ask(&mut browser);
        for key in *keys {
            browser.key(key);
        }
        assert_eq!(chosen(&browser), None, "{keys:?}");
        assert_eq!(sent(&bus), Vec::<serde_json::Value>::new(), "{keys:?}");
    }
}

#[test]
fn a_new_session_of_the_bus_gets_the_press_again_until_the_store_has_it() {
    let (mut browser, bus) = on_the_film(&["ada"], |_| {});
    ask(&mut browser);
    for key in ["enter", "down", "enter"] {
        browser.key(key);
    }

    deliver(&bus, Moment::Connected);
    browser.pump(1.0);
    assert_eq!(sent(&bus).len(), 2);

    browser.source.stored = vec![browser.source.held[0].name.clone()];
    browser
        .source
        .told
        .insert(FILM.into(), told(&[], &[("ada", "bo")]));
    browser.source.retold = vec![Touched {
        works: vec![(FILMS.into(), FILM.into())],
        people: names(&["ada", "bo"]),
    }];
    browser.pump(2.0);
    deliver(&bus, Moment::Connected);
    browser.pump(3.0);

    assert_eq!(sent(&bus).len(), 2);
    assert_eq!(showing_page(&browser).told.to, names(&["bo"]));
}

#[test]
fn a_recommendation_from_another_screen_arrives_on_the_page_with_no_press() {
    let (mut browser, _bus) = on_the_film(&["ada"], |_| {});
    browser.source.told.insert(FILM.into(), told(&["bo"], &[]));
    browser.source.retold = vec![Touched {
        works: vec![(FILMS.into(), FILM.into())],
        people: names(&["bo", "ada"]),
    }];

    assert!(browser.pump(1.0));

    assert_eq!(showing_page(&browser).told.by, names(&["bo"]));
}

// A person who joins the list can be recommended the title, so the picker
// that is up offers them and keeps what was chosen.
#[test]
fn a_new_person_joins_the_picker_and_the_choice_stays() {
    let (mut browser, _bus) = on_the_film(&["ada"], |_| {});
    ask(&mut browser);
    browser.key("enter");

    let mut people = browser.audience.known().to_vec();
    people.push(crate::audience::Person {
        name: "di".into(),
        display_name: "DI".into(),
        thumbnail: None,
    });
    browser.relist(people);

    let picker = browser.recommending.picker.as_ref().expect("it is up");
    assert_eq!(picker.people(), 3);
    assert_eq!(picker.chosen(), names(&["bo"]));
}

// The film that somebody recommended, as the strip has it.
fn recommended() -> Slot {
    Slot {
        library: FILMS.into(),
        kind: "movies".into(),
        id: "movies:2".into(),
        title: "Entry 2".into(),
        released: "1980".into(),
        recommenders: names(&["bo"]),
        ..Slot::default()
    }
}

#[test]
fn the_strip_is_under_continue_watching_and_leads_the_page_without_it() {
    let play = super::resume::play("movie", FILM, "Entry 1", reached(600, 5_400, (0, 0), 10));
    // The page opens on the first strip, or on the row of what the person is
    // in the middle of.
    let cases = [(vec![play], 1), (Vec::new(), 2)];
    for (continues, led) in cases {
        let (browser, _bus) = household(&["ada"], |source| {
            source.continues = continues;
            source.recommended = vec![recommended()];
        });
        let strip = strip_at(&browser, 2);
        assert_eq!(strip.heading, "Recommended to you");
        assert_eq!(strip.items[0].by, names(&["bo"]));
        assert_eq!(showing_home(&browser).focus, led);
    }
}

#[test]
fn a_recommendation_joins_the_home_page_with_no_press_and_reads_no_other_row() {
    let (mut browser, _bus) = household(&["ada"], |_| {});
    browser.source.calls.clear();
    browser.source.recommended = vec![recommended()];
    browser.source.retold = vec![Touched {
        works: vec![(FILMS.into(), "movies:2".into())],
        people: names(&["bo", "ada"]),
    }];

    assert!(browser.pump(1.0));

    assert_eq!(strip_at(&browser, 2).items.len(), 1);
    assert!(!browser.source.calls.contains(&"pool"));
}

#[test]
fn a_room_of_nobody_has_no_strip() {
    let (browser, _bus) = household(&[], |source| source.recommended = vec![recommended()]);
    let strips = showing_home(&browser)
        .blocks
        .iter()
        .filter_map(|block| block.strip())
        .filter(|strip| strip.heading == "Recommended to you");
    assert_eq!(strips.count(), 0);
}

#[test]
fn past_the_usual_count_the_strip_ends_in_see_all_which_opens_the_wall_of_it() {
    let (mut browser, _bus) = household(&["ada"], |source| {
        source.recommended = (1..=30)
            .map(|number| Slot {
                id: format!("movies:{number}"),
                ..recommended()
            })
            .collect();
    });
    let shown = strip_at(&browser, 2).items.len();

    browser.key("up");
    browser.key("down");
    browser.key("down");
    while showing_home(&browser).focus != 2 {
        browser.key("up");
    }
    for _ in 0..shown {
        browser.key("right");
    }
    browser.key("enter");

    let wall = showing_wall(&browser);
    assert_eq!(wall.slots.items.len(), 30);
    assert_eq!(wall.slots.items[0].by, names(&["bo"]));
}

// The film's page after the film it asked for ended, where the store says
// the room reached this position in it. The position can arrive before the
// player goes idle or after.
fn after_the_film(here: &[&str], position: i64, late: bool) -> Browser<Fake, NoArt> {
    let (mut browser, bus) = on_the_film(here, |_| {});
    browser.key("enter");
    deliver(&bus, status(Activity::Playing));
    browser.pump(1.0);
    let record = |browser: &mut Browser<Fake, NoArt>| {
        browser.source.reached.insert(
            (FILMS.into(), FILM.into()),
            reached(position, 5_400, (0, 0), 60),
        );
        browser.source.touched = vec![Touched {
            works: vec![(FILMS.into(), FILM.into())],
            people: names(here),
        }];
    };
    if !late {
        record(&mut browser);
    }
    browser.pump(2.0);
    deliver(&bus, status(Activity::Idle));
    browser.pump(3.0);
    if late {
        record(&mut browser);
    }
    browser.pump(4.0);
    browser
}

#[test]
fn a_finished_film_leaves_focus_on_the_mark_and_a_stopped_one_on_play() {
    let everyone: &[&str] = &["ada", "bo", "cy"];
    let cases: [(&[&str], i64, bool, bool); 5] = [
        (&["ada"], 5_400, false, true),
        (&["ada"], 5_400, true, true),
        (&["ada", "bo"], 5_400, false, true),
        (&["ada"], 2_700, false, false),
        (everyone, 5_400, false, false),
    ];
    for (here, position, late, on_the_mark) in cases {
        let browser = after_the_film(here, position, late);
        let page = showing_page(&browser);
        let focused = match page.focus {
            Focus::Marks(index) => page.marks()[index] == Mark::Recommend,
            _ => false,
        };
        assert_eq!(focused, on_the_mark, "{here:?} at {position}, late {late}");
        assert_eq!(chosen(&browser), None);
    }
}

// The wall of series, and its first series with no trailer. The mark follows
// Play and Mark watched on the row.
#[test]
fn up_from_the_first_episodes_reaches_the_mark_of_a_series_with_no_trailer() {
    let (mut browser, bus) = household(&["ada"], |_| {});
    for key in [
        "right", "enter", "enter", "up", "right", "right", "enter", "enter", "down", "enter",
    ] {
        browser.key(key);
    }

    assert_eq!(showing_series(&browser).told.to, names(&["bo"]));
    assert_eq!(sent(&bus)[0]["kind"], "series");
}

#[test]
fn the_continue_watching_row_keeps_its_place_over_the_strip() {
    let play = super::resume::play("movie", FILM, "Entry 1", reached(600, 5_400, (0, 0), 10));
    let (browser, _bus) = household(&["ada"], |source| {
        source.continues = vec![play];
        source.recommended = vec![recommended()];
    });
    assert_eq!(row(&browser).items[0].id, FILM);
}
