// The recommendation reads over a real catalog file and a real progress
// file: the strip of a room, the page of a title, how far the people who are
// away got, and whether the store has a press the browser sent.

use super::*;
use crate::bus::recommend::{Choice, Presses, Sent};
use crate::catalog::recommend::{Act, Kind, Press};
use crate::catalog::{Got, Pair, Room, Touched};

const KNOWN: [&str; 6] = ["ada", "bo", "cy", "di", "xan", "yve"];

fn room(here: &[&str]) -> Room {
    Room {
        here: names(here),
        known: names(&KNOWN),
    }
}

fn run(store: &Path, sql: &str) {
    Connection::open(store).unwrap().execute_batch(sql).unwrap();
}

// One press of the film or the show, as the progress role writes it. A pair
// is `recommender>recipient`, and one that ends in `-` is withdrawn.
fn press(store: &Path, name: &str, kind: &str, alias: (&str, &str), at: i64, pairs: &[&str]) {
    let mut sql = format!(
        "INSERT INTO recommendations VALUES ('{name}', '{kind}', 'den', {at}); \
         INSERT INTO recommendation_aliases VALUES ('{name}', '{}', '{}');",
        alias.0, alias.1
    );
    for pair in pairs {
        let withdrawn = i64::from(pair.ends_with('-'));
        let (recommender, recipient) = pair.trim_end_matches('-').split_once('>').unwrap();
        sql.push_str(&format!(
            "INSERT INTO recommendation_people \
             VALUES ('{name}', '{recommender}', '{recipient}', {withdrawn});"
        ));
    }
    run(store, &sql);
}

fn film_press(store: &Path, name: &str, at: i64, pairs: &[&str]) {
    press(store, name, "movie", FILM_ALIAS, at, pairs);
}

// The film and the show in the catalog, and what a case writes to the store.
fn over(dir: &TempDir, writes: impl FnOnce(&Path)) -> LocalCatalog {
    let catalog = fixture(dir);
    let store = progress_fixture(dir);
    a_film(&catalog);
    a_show(&catalog);
    insert_episode(&catalog, SHOWS, "episode:1", SHOW, 1, 1);
    insert_episode(&catalog, SHOWS, "episode:2", SHOW, 1, 2);
    writes(&store);
    source_over(&catalog, store)
}

fn ids(slots: &[Slot]) -> Vec<&str> {
    slots.iter().map(|slot| slot.id.as_str()).collect()
}

fn finish_film(store: &Path, play: &str, person: &str, recorded: i64) {
    film_play(store, play, &[person], (6000, 6000, recorded));
    end_play(store, play, recorded);
}

// Each case is the pairs of one press each, a second apart, and what every
// room sees of the film: nothing, or the recommenders, newest first.
#[test]
fn a_room_sees_what_was_recommended_to_everyone_in_it() {
    let rooms: [&[&str]; 5] = [
        &["ada"],
        &["bo"],
        &["ada", "bo"],
        &["bo", "cy"],
        &["ada", "bo", "cy"],
    ];
    let cases: [(&[&str], [&[&str]; 5]); 7] = [
        (&["ada>bo"], [&[], &["ada"], &["ada"], &[], &[]]),
        (
            &["xan>ada", "yve>bo"],
            [&["xan"], &["yve"], &["yve", "xan"], &[], &[]],
        ),
        (&["xan>ada"], [&["xan"], &[], &[], &[], &[]]),
        (
            &["ada>bo", "bo>cy"],
            [&[], &["ada"], &["ada"], &["bo", "ada"], &["bo", "ada"]],
        ),
        (&["ada>di", "xan>bo"], [&[], &["xan"], &[], &[], &[]]),
        (&["ada>bo-"], [&[], &[], &[], &[], &[]]),
        // The browser knows nobody by the name of the first recommender.
        (
            &["gone>bo", "gone>ada", "xan>bo"],
            [&[], &["xan"], &[], &[], &[]],
        ),
    ];
    for (pairs, expected) in cases {
        let dir = TempDir::new().unwrap();
        let mut source = over(&dir, |store| {
            for (second, pair) in (1..).zip(pairs) {
                film_press(store, &format!("press-{second}"), second, &[pair]);
            }
        });
        for (here, by) in rooms.iter().zip(expected) {
            let strip = source.recommended(&room(here));
            let found: Vec<&[String]> = strip.iter().map(|slot| &slot.recommenders[..]).collect();
            let wanted = names(by);
            let wanted: Vec<&[String]> = match by.is_empty() {
                true => Vec::new(),
                false => vec![&wanted],
            };
            assert_eq!(found, wanted, "{pairs:?} for {here:?}");
        }
    }
}

#[test]
fn the_strip_is_newest_first_and_has_the_slots_of_a_wall() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_press(store, "one", 10, &["ada>bo"]);
        press(store, "two", "series", SHOW_ALIAS, 20, &["ada>bo"]);
    });
    let strip = source.recommended(&room(&["bo"]));
    assert_eq!(ids(&strip), [SHOW, FILM]);
    assert_eq!((strip[0].kind.as_str(), strip[0].seasons), ("series", 1));
    assert_eq!(
        Slot {
            recommenders: Vec::new(),
            ..strip[1].clone()
        },
        source.wall(&library(FILMS)).slots[0]
    );
    let wall = source.wall(&Query::Recommended {
        room: room(&["bo"]),
    });
    assert_eq!(wall.slots, strip);
}

// TMDb numbers its films and its series apart, so a press of the series with
// the film's number is not a press of the film.
#[test]
fn a_press_of_a_series_is_not_one_of_the_film_with_its_number() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        press(store, "one", "series", FILM_ALIAS, 10, &["ada>bo"]);
    });
    assert!(source.recommended(&room(&["bo"])).is_empty());
    let page = source.recommendations(FILMS, FILM, &room(&["bo"]));
    assert!(page.by.is_empty());
}

// A title stays for a room until everyone in it has finished it, and a clear
// brings it back.
#[test]
fn a_film_leaves_the_strip_once_everyone_at_the_screen_finished_it() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_press(store, "one", 5, &["xan>ada", "xan>bo"]);
    });
    let store = dir.path().join("progress.db");
    let mut stands = |step: &str, expected: [bool; 3]| {
        let rooms: [&[&str]; 3] = [&["ada"], &["bo"], &["ada", "bo"]];
        let found = rooms.map(|here| !source.recommended(&room(here)).is_empty());
        assert_eq!(found, expected, "{step}");
    };
    stands("nobody watched", [true, true, true]);
    film_play(&store, "half", &["ada"], (3000, 6000, 10));
    stands("ada is halfway", [true, true, true]);
    finish_film(&store, "first", "ada", 20);
    stands("ada finished", [false, true, true]);
    finish_film(&store, "second", "bo", 30);
    stands("both finished", [false, false, false]);
    film_play(&store, "clear", &["ada"], (0, 6000, 40));
    stands("ada cleared it", [true, false, true]);
}

#[test]
fn a_series_leaves_the_strip_after_one_episode() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        press(store, "one", "series", SHOW_ALIAS, 5, &["xan>first"]);
    });
    let store = dir.path().join("progress.db");
    let room = Room {
        here: names(&["first"]),
        known: names(&["first", "xan"]),
    };
    show_play(&store, "part", (600, 2760, 10), (1, 1));
    assert_eq!(ids(&source.recommended(&room)), [SHOW]);
    show_play(&store, "whole", (2760, 2760, 20), (1, 1));
    assert!(source.recommended(&room).is_empty());
    // The page still says who recommended it.
    assert_eq!(source.recommendations(SHOWS, SHOW, &room).by, ["xan"]);
}

#[test]
fn a_title_of_two_libraries_is_one_slot_and_a_title_that_left_is_none() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_press(store, "one", 5, &["ada>bo"]);
    });
    let catalog = dir.path().join("catalog.db");
    insert_movie(
        &catalog,
        "default/more",
        FILM,
        "Some Film (1999)",
        "some film",
    );
    insert_alias(&catalog, "default/more", FILM, FILM);

    let strip = source.recommended(&room(&["bo"]));
    assert_eq!(ids(&strip), [FILM]);
    assert_eq!(strip[0].library, FILMS);
    for library in [FILMS, "default/more"] {
        let page = source.recommendations(library, FILM, &room(&["bo"]));
        assert_eq!(page.by, ["ada"], "{library}");
    }

    run(
        &catalog,
        "DELETE FROM movies WHERE library = 'default/films'",
    );
    let strip = source.recommended(&room(&["bo"]));
    assert_eq!(strip[0].library, "default/more");
    run(&catalog, "DELETE FROM movies; DELETE FROM aliases");
    assert!(source.recommended(&room(&["bo"])).is_empty());
}

#[test]
fn a_page_names_who_recommended_it_and_whom_the_room_told() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_press(store, "one", 5, &["yve>ada", "bo>cy"]);
        film_press(
            store,
            "two",
            6,
            &["xan>bo", "gone>bo", "ada>cy", "ada>gone"],
        );
        film_press(store, "three", 7, &["yve>bo", "xan>cy", "ada>di-"]);
    });
    let page = source.recommendations(FILMS, FILM, &room(&["ada", "bo"]));
    assert_eq!(page.by, ["yve", "xan"]);
    let told: Vec<(&str, Vec<(&str, &str)>)> = page
        .to
        .iter()
        .map(|given| {
            let pairs = given.pairs.iter();
            let pairs = pairs.map(|pair| (&pair.recommendation[..], &pair.recommender[..]));
            (&given.person[..], pairs.collect())
        })
        .collect();
    assert_eq!(told, [("cy", vec![("one", "bo"), ("two", "ada")])]);
    // A person at the screen can be one who recommended it to the other.
    let page = source.recommendations(FILMS, FILM, &room(&["ada", "yve"]));
    assert_eq!(page.by, ["yve"]);
    assert!(
        source
            .recommendations(SHOWS, SHOW, &room(&["ada"]))
            .by
            .is_empty()
    );
}

#[test]
fn the_people_who_are_away_got_as_far_as_their_own_plays_say() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_play(store, "one", &["bo"], (4080, 6000, 10));
        finish_film(store, "two", "cy", 10);
        finish_film(store, "three", "di", 10);
        film_play(store, "four", &["di"], (0, 6000, 20));
        // One of the two episodes the catalog has.
        show_play(store, "five", (2760, 2760, 10), (1, 1));
    });
    let film = source.got(FILMS, FILM, &names(&["bo", "cy", "di", "xan"]));
    let film: Vec<Got> = film.into_iter().map(|(_, got)| got).collect();
    assert_eq!(
        film,
        [Got::Share(0.68), Got::Finished, Got::Nothing, Got::Nothing]
    );
    let store = dir.path().join("progress.db");
    let show = |source: &mut LocalCatalog| source.got(SHOWS, SHOW, &names(&["first"]))[0].1;
    assert_eq!(show(&mut source), Got::Share(0.5));
    show_play(&store, "six", (2760, 2760, 20), (1, 2));
    assert_eq!(show(&mut source), Got::Finished);
    assert!(source.got(FILMS, FILM, &[]).is_empty());
}

// A read of the people who are away leaves the copy of the room's plays, so
// the page that opens under the picker does not read them again.
#[test]
fn the_read_of_the_people_who_are_away_keeps_the_room_s_plays() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_play(store, "one", &["ada", "bo"], (600, 6000, 10));
    });
    let before = source.seen(&names(&["ada"]));
    source.got(FILMS, FILM, &names(&["bo"]));
    assert!(Arc::ptr_eq(&before, &source.seen(&names(&["ada"]))));
}

// A progress agent that has not loaded the new schema leaves the plays
// readable, and the browser answers no recommendation.
#[test]
fn a_store_without_the_tables_answers_no_recommendation_and_keeps_its_plays() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_play(store, "one", &["bo"], (600, 6000, 10));
        run(
            store,
            "DROP TABLE recommendations; DROP TABLE recommendation_aliases; \
             DROP TABLE recommendation_people;",
        );
    });
    let bo = room(&["bo"]);
    assert!(source.recommended(&bo).is_empty());
    assert!(source.recommendations(FILMS, FILM, &bo).by.is_empty());
    assert!(!source.recorded(&sent("one", &["ada"], &["bo"])));
    assert_eq!(
        source.got(FILMS, FILM, &names(&["bo"]))[0].1,
        Got::Share(0.1)
    );
    assert_eq!(watching(&mut source, &["bo"]).len(), 1);
}

#[test]
fn a_run_with_no_store_answers_no_recommendation() {
    let dir = TempDir::new().unwrap();
    let catalog = fixture(&dir);
    a_film(&catalog);
    let mut source = LocalCatalog::new(&catalog);
    let bo = room(&["bo"]);
    assert!(source.recommended(&bo).is_empty());
    assert!(source.recommendations(FILMS, FILM, &bo).to.is_empty());
    assert_eq!(source.got(FILMS, FILM, &names(&["bo"]))[0].1, Got::Nothing);
    assert!(!source.recorded(&sent("one", &["ada"], &["bo"])));
}

fn sent(name: &str, from: &[&str], to: &[&str]) -> Press {
    Press {
        name: name.into(),
        work: (FILMS.into(), FILM.into()),
        message: ::progress::Press {
            act: Act::Recommend {
                kind: Kind::Movie,
                from: names(from),
                to: names(to),
                aliases: [("tmdb".to_string(), "7001".to_string())].into(),
            },
            player: "den".into(),
            at: 5,
        },
    }
}

fn pair(recommendation: &str, recommender: &str, recipient: &str) -> Pair {
    Pair {
        recommendation: recommendation.into(),
        recommender: recommender.into(),
        recipient: recipient.into(),
    }
}

// A withdraw of a row that a forget deleted is recorded where its press is,
// or the browser would publish it again for good.
#[test]
fn a_withdraw_is_recorded_once_no_row_of_it_stands() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_press(store, "one", 5, &["ada>bo-", "ada>cy"]);
    });
    let cases = [
        (vec![pair("one", "ada", "bo")], true),
        (
            vec![pair("one", "ada", "bo"), pair("one", "ada", "cy")],
            false,
        ),
        (vec![pair("one", "ada", "di")], true),
        (vec![pair("two", "ada", "bo")], false),
    ];
    for (rows, expected) in cases {
        let mut press = sent("three", &[], &[]);
        press.message.act = Act::Withdraw { rows: rows.clone() };
        assert_eq!(source.recorded(&press), expected, "{rows:?}");
    }
    assert!(source.recorded(&sent("one", &["ada"], &["bo"])));
    assert!(!source.recorded(&sent("two", &["ada"], &["bo"])));
}

#[test]
fn a_press_that_changed_names_its_works_and_everyone_on_it() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |store| {
        film_press(store, "one", 5, &["ada>bo"]);
        press(store, "two", "movie", ("tmdb", "9999"), 5, &["ada>bo"]);
    });
    // The row of cy was deleted, so only the event names them.
    let shared = source.shared.clone();
    shared.touch_press("one".into(), names(&["ada", "cy"]));
    shared.touch_press("two".into(), Vec::new());
    assert_eq!(
        source.recommendations_touched(),
        [
            Touched {
                works: vec![(FILMS.into(), FILM.into())],
                people: names(&["ada", "bo", "cy"]),
            },
            Touched {
                works: Vec::new(),
                people: names(&["ada", "bo"]),
            },
        ]
    );
    assert_eq!(source.recommendations_touched(), []);
}

// The strip finds its rows from the people at the screen, and not from every
// recommendation of the store.
#[test]
fn the_strip_reads_one_person_s_rows_through_the_index() {
    let dir = TempDir::new().unwrap();
    let mut source = over(&dir, |_| {});
    let plan = source.read(|connection| {
        super::super::super::recommend::plan(connection, &names(&["ada", "bo"]))
    });
    assert!(
        plan.iter()
            .any(|line| line.contains("recommendation_people_recipient")),
        "{plan:?}"
    );
}

mod presses;
