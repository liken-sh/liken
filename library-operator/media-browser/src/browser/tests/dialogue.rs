// Lines of dialogue on the search wall: when the wall asks for them, where
// they stand among the titles, what an answer that lands late may move, and
// the play a line starts.

use super::*;
use crate::catalog::dialogue::{How, Moment, Quote, Said};
use crate::views::Card;

const FILMS: &str = "screening/films";

// A browser over this many films whose source searches dialogue.
fn listening(films: usize) -> Browser<Fake, NoArt> {
    Browser::new(
        Fake {
            movies: films,
            listens: true,
            ..Fake::default()
        },
        NoArt::default(),
    )
}

fn wall(browser: &Browser<Fake, NoArt>) -> &Wall {
    match browser.top() {
        screens::Screen::Wall(wall) => wall,
        _ => panic!("the browser is not showing a wall"),
    }
}

// Type a text, one key at a time, as the browser names each key.
fn type_in(browser: &mut Browser<Fake, NoArt>, text: &str) {
    for letter in text.chars() {
        browser.key(&letter.to_string());
    }
}

fn said(at: i64) -> Option<Box<Said>> {
    Some(Box::new(Said {
        quote: Quote {
            words: ["Bring", "the", "lantern", "down."]
                .map(String::from)
                .to_vec(),
            met: (0, 2),
        },
        at,
        frame: Some(Moment {
            trickplay: "film.trickplay".into(),
            second: at as u32,
        }),
    }))
}

// A line of one of the fake's films.
fn line(number: usize) -> Slot {
    Slot {
        library: FILMS.into(),
        kind: "movies".into(),
        id: format!("movies:{number}"),
        title: format!("Entry {number}"),
        released: "1980".into(),
        said: said(3_437),
        ..Slot::default()
    }
}

// An answer to the text the wall asked for, delivered as the loop does.
fn answer(browser: &mut Browser<Fake, NoArt>, lines: Vec<Slot>, how: How, more: bool) -> bool {
    let text = browser.source.asked.clone().expect("the wall asked").text;
    browser.source.heard = Some(Heard {
        text,
        lines,
        how,
        more,
    });
    browser.pump(1.0)
}

// The cards of the wall: a line as its number in quotation marks, and a
// title as its number.
fn cards(browser: &Browser<Fake, NoArt>) -> Vec<String> {
    wall(browser)
        .slots
        .items
        .iter()
        .map(|item| match item.said {
            Some(_) => format!("\"{}\"", numbered(&item.id)),
            None => numbered(&item.id).to_string(),
        })
        .collect()
}

fn focused(browser: &Browser<Fake, NoArt>) -> String {
    cards(browser)[wall(browser).slots.focus].clone()
}

#[test]
fn a_text_of_three_words_asks_and_a_shorter_one_that_found_titles_does_not() {
    let mut browser = listening(3);
    type_in(&mut browser, "entry");
    assert_eq!(browser.source.asked, None);

    type_in(&mut browser, " of the");
    let asked = browser.source.asked.clone().unwrap();
    assert_eq!(asked.text, "entry of the");
    assert!(asked.named.is_empty());
}

#[test]
fn an_empty_wall_says_that_nothing_matches_only_once_the_lines_answered() {
    let mut browser = listening(3);
    type_in(&mut browser, "bring the lantern");
    assert_eq!(wall(&browser).heading, "Search");

    assert!(answer(&mut browser, vec![line(9)], How::Exact, true));
    assert_eq!(wall(&browser).heading, "bring the lantern · 1");

    type_in(&mut browser, "s");
    answer(&mut browser, Vec::new(), How::Exact, false);
    assert_eq!(wall(&browser).heading, "No titles match");
}

#[test]
fn a_line_card_is_its_frame_over_the_quote_the_title_and_the_time() {
    let mut browser = listening(3);
    type_in(&mut browser, "bring the lantern");
    answer(&mut browser, vec![line(9)], How::Exact, false);
    let item = &wall(&browser).slots.items[0];
    assert_eq!(item.fitted(), "\u{201c}Bring the lantern down.\u{201d}");
    assert_eq!(item.under_fitted(), "Entry 9 · 1980 · 57:17");
    assert_eq!(item.moment().unwrap().second, 3_437);
    assert_eq!(item.ratio(), views::wall::STILL);
}

#[test]
fn a_long_title_gives_way_to_the_time_of_the_line() {
    let mut browser = listening(3);
    type_in(&mut browser, "bring the lantern");
    let long = Slot {
        title: "The Long Voyage of the Little Lantern Boat to the Far Harbour".into(),
        ..line(9)
    };
    answer(&mut browser, vec![long], How::Exact, false);
    let under = wall(&browser).slots.items[0].under_fitted().to_string();
    assert!(under.starts_with("The Long Voyage"), "{under}");
    assert!(under.ends_with("\u{2026} · 57:17"), "{under}");
}

#[test]
fn lines_stand_by_how_sure_they_are_among_the_titles() {
    let cases = [
        (How::Exact, vec!["1", "\"9\"", "2", "3"]),
        (How::Common, vec!["1", "2", "3", "\"9\""]),
        (How::Loose, vec!["1", "2", "3", "\"9\""]),
    ];
    for (how, stand) in cases {
        let mut browser = listening(3);
        browser.source.aside_from = 2;
        browser.key("e");
        asks(&mut browser);
        answer(&mut browser, vec![line(9)], how, false);
        assert_eq!(cards(&browser), stand, "{how:?}");
    }
}

// The fake finds its films by one letter, which reads no dialogue, so a
// case over both kinds of card gives the wall the ask it would make.
fn asks(browser: &mut Browser<Fake, NoArt>) {
    let text = wall(browser)
        .search
        .as_ref()
        .unwrap()
        .field
        .text()
        .to_string();
    browser.source.asked = Some(Ask {
        text,
        named: Vec::new(),
    });
}

#[test]
fn a_late_answer_never_moves_the_card_a_person_is_on() {
    // How many presses to the right, and the card they stand on.
    let cases = [(0, "1"), (1, "2"), (2, "3")];
    for (presses, on) in cases {
        let mut browser = listening(3);
        browser.source.aside_from = 2;
        browser.key("e");
        asks(&mut browser);
        for _ in 0..presses {
            browser.key("right");
        }
        let place = wall(&browser).slots.focus;
        answer(&mut browser, vec![line(8), line(9)], How::Exact, false);
        assert_eq!(focused(&browser), on);
        assert_eq!(wall(&browser).slots.focus, place);
    }
}

// The first answer puts its lines over the titles that only a plot matched.
// Once a person is on one of those, nothing over it may grow or leave.
#[test]
fn a_wider_answer_leaves_the_lines_over_a_title_a_person_is_on() {
    let wider = [
        vec![line(8), line(9)],
        vec![line(9)],
        vec![line(4), line(5), line(6), line(7), line(8)],
        Vec::new(),
    ];
    for lines in wider {
        let mut browser = listening(3);
        browser.source.aside_from = 2;
        browser.key("e");
        asks(&mut browser);
        answer(&mut browser, vec![line(8)], How::Exact, true);
        for _ in 0..2 {
            browser.key("right");
        }
        assert_eq!(focused(&browser), "2");
        let stood = wall(&browser).marked(views::screen::FRAME);

        answer(&mut browser, lines, How::Exact, false);

        assert_eq!(cards(&browser), ["1", "\"8\"", "2", "3"]);
        assert_eq!(focused(&browser), "2");
        assert_eq!(wall(&browser).marked(views::screen::FRAME), stood);
    }
}

#[test]
fn a_wider_answer_adds_its_lines_after_the_one_a_person_is_on() {
    let mut browser = listening(0);
    type_in(&mut browser, "bring the lantern");
    answer(&mut browser, vec![line(7), line(8)], How::Exact, true);
    browser.key("right");

    answer(
        &mut browser,
        vec![line(9), line(8), line(7), line(6)],
        How::Exact,
        false,
    );

    assert_eq!(cards(&browser), ["\"7\"", "\"8\"", "\"9\"", "\"6\""]);
    assert_eq!(focused(&browser), "\"8\"");
}

#[test]
fn an_answer_for_another_text_changes_nothing() {
    let mut browser = listening(0);
    type_in(&mut browser, "bring the lantern");
    let early = browser.source.asked.clone();
    type_in(&mut browser, "s");
    browser.source.asked = early;
    answer(&mut browser, vec![line(9)], How::Exact, false);
    assert!(cards(&browser).is_empty());
    assert_eq!(wall(&browser).heading, "Search");
}

#[test]
fn the_lines_stand_while_the_next_key_is_read_and_leave_with_the_text() {
    let mut browser = listening(0);
    type_in(&mut browser, "bring the lantern");
    answer(&mut browser, vec![line(9)], How::Exact, false);

    type_in(&mut browser, " d");
    assert_eq!(cards(&browser), ["\"9\""]);

    browser.key("escape");
    assert!(cards(&browser).is_empty());
    assert_eq!(wall(&browser).heading, "Search");
}

#[test]
fn a_changed_catalog_keeps_the_lines_and_the_card_a_person_is_on() {
    let mut browser = listening(3);
    browser.key("e");
    asks(&mut browser);
    answer(&mut browser, vec![line(8), line(9)], How::Exact, false);
    for _ in 0..4 {
        browser.key("right");
    }
    assert_eq!(focused(&browser), "\"9\"");
    browser.source.changed = true;
    browser.pump(2.0);
    assert_eq!(cards(&browser), ["1", "2", "3", "\"8\"", "\"9\""]);
    assert_eq!(focused(&browser), "\"9\"");
}

#[test]
fn an_answer_lands_on_the_wall_under_the_page_that_covers_it() {
    let mut browser = listening(3);
    browser.key("e");
    asks(&mut browser);
    browser.key("enter");
    assert!(!answer(&mut browser, vec![line(9)], How::Exact, false));
    browser.key("escape");
    assert_eq!(cards(&browser), ["1", "2", "3", "\"9\""]);
}

#[test]
fn the_outline_and_the_presses_cross_from_the_posters_to_the_frames() {
    let mut browser = listening(3);
    browser.key("e");
    asks(&mut browser);
    answer(
        &mut browser,
        vec![line(7), line(8), line(9)],
        How::Exact,
        false,
    );
    let frame = views::screen::FRAME;
    let poster = wall(&browser).marked(frame).unwrap();

    browser.key("down");

    assert_eq!(focused(&browser), "\"7\"");
    let still = wall(&browser).marked(frame).unwrap();
    assert!((still.x - poster.x).abs() < 0.5);
    assert!(still.width > poster.width && still.height < poster.height);

    browser.key("up");
    assert_eq!(focused(&browser), "1");
    browser.key("up");
    assert!(browser.on_strip);
}

// The browser on the page a line of the first film opened, with a bus.
fn on_the_page(slot: Slot) -> (Browser<Fake, NoArt>, FakeBus) {
    let (mut browser, bus) = playing(vec![one_item()]);
    browser.source.listens = true;
    type_in(&mut browser, "bring the lantern");
    answer(&mut browser, vec![slot], How::Exact, false);
    browser.key("enter");
    (browser, bus)
}

fn aliased() -> Identity {
    Identity {
        aliases: [("tmdb".to_string(), "7001".to_string())].into(),
        ..Identity::default()
    }
}

#[test]
fn enter_on_a_line_opens_the_film_with_focus_on_the_play_from_it() {
    let (mut browser, bus) = on_the_page(line(1));
    browser.source.identity = aliased();
    let page = showing_page(&browser);
    let words: Vec<_> = page.buttons().iter().map(|button| button.word()).collect();
    assert_eq!(words, ["Play", "Play from 57:17"]);
    assert_eq!(page.focus, Focus::Buttons(1));

    browser.key("enter");

    // The play starts a little before the line, and it names no work, so it
    // leaves the place the audience had.
    let sent = published(&bus);
    assert_eq!(sent["start"], "3432");
    assert_eq!(sent.get("aliases"), None);
}

#[test]
fn play_beside_it_is_the_whole_film_and_is_recorded() {
    let (mut browser, bus) = on_the_page(line(1));
    browser.source.identity = aliased();
    browser.key("left");
    browser.key("enter");
    let sent = published(&bus);
    assert_eq!(sent.get("start"), None);
    assert_eq!(sent["aliases"]["tmdb"], "7001");
}

#[test]
fn a_film_the_audience_is_in_the_middle_of_keeps_resume_and_the_focus_on_the_line() {
    let mut browser = listening(3);
    browser.source.reached.insert(
        (FILMS.into(), "movies:1".into()),
        Progress {
            position: 1_200,
            duration: 5_400,
            ..Progress::default()
        },
    );
    type_in(&mut browser, "bring the lantern");
    answer(&mut browser, vec![line(1)], How::Exact, false);
    browser.key("enter");

    let words = |browser: &Browser<Fake, NoArt>| -> Vec<String> {
        let page = showing_page(browser);
        page.buttons()
            .iter()
            .map(|button| button.word().into_owned())
            .collect()
    };
    let row = ["Resume", "Start over", "Play from 57:17"];
    assert_eq!(words(&browser), row);
    assert_eq!(showing_page(&browser).focus, Focus::Buttons(2));

    browser.source.changed = true;
    browser.pump(3.0);
    assert_eq!(words(&browser), row);
    assert_eq!(showing_page(&browser).focus, Focus::Buttons(2));
}

#[test]
fn a_line_of_an_episode_opens_its_row_and_back_returns_to_the_search() {
    let slot = Slot {
        library: SERIALS.into(),
        kind: "episodes".into(),
        id: "episode:1:3".into(),
        title: "Segment 3".into(),
        episode: Some(InSeries {
            series: SERIAL.into(),
            name: "The Serial".into(),
            season: 1,
            episode: 3,
        }),
        said: said(605),
        ..Slot::default()
    };
    let (mut browser, bus) = on_the_page(slot);
    browser.source.identity = aliased();
    let page = showing_series(&browser);
    let words: Vec<_> = page.buttons().iter().map(|button| button.word()).collect();
    assert!(words.contains(&"Play from 10:05".into()), "{words:?}");
    let at = words.iter().position(|word| word == "Play from 10:05");
    assert_eq!(page.focus, SeriesFocus::Episode(2, at.unwrap()));
    // The words beside the row are about the play from the line.
    let now = crate::clock::Time {
        hour: 20,
        minute: 0,
    };
    let from_the_line = page.ends(now);

    browser.key("left");
    assert_ne!(showing_series(&browser).ends(now), from_the_line);
    browser.key("right");
    browser.key("enter");
    let sent = published(&bus);
    assert_eq!(sent["start"], "600");
    assert_eq!(sent.get("aliases"), None);
}

#[test]
fn back_from_the_page_of_a_line_returns_to_the_wall_it_was_on() {
    let (mut browser, _bus) = on_the_page(line(1));
    browser.key("escape");
    assert_eq!(cards(&browser), ["\"1\""]);
}
