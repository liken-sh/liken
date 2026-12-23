// The genre read across libraries, and the pool read with its weights
// and floors.

use super::*;
use crate::catalog::draw::Date;
use crate::catalog::pool::{Candidate, Kind};
use crate::catalog::recency::{FLOOR, WORKS_FLOOR, date_seconds};
use crate::catalog::{Answer, GenreEntry, GenreSort, Order};

const FILMS: &str = "default/films";
const SHOWS: &str = "default/shows";

// A day nobody in these tests was born on.
const TODAY: Date = Date {
    year: 2026,
    month: 9,
    day: 3,
};

// One genre row of one title at its rank.
fn insert_genre(path: &Path, library: &str, item: &str, rank: i64, genre: &str) {
    let connection = Connection::open(path).unwrap();
    connection
        .execute(
            "INSERT INTO genres (library, item, rank, genre) VALUES (?, ?, ?, ?)",
            (library, item, rank, genre),
        )
        .unwrap();
}

fn genre(name: &str, order: Order) -> Query {
    Query::Genre {
        name: name.into(),
        order,
        sort: GenreSort::default(),
    }
}

// Three films and a serial carry Western. Two films and the serial lead
// with it, one lists it second, and `added` runs the other way from
// `released`, so the two orders differ.
fn westerns(path: &Path) {
    insert_added_movie(
        path,
        FILMS,
        "old",
        "1969",
        date_seconds("2026-09-01").unwrap(),
    );
    insert_added_movie(
        path,
        FILMS,
        "new",
        "1992",
        date_seconds("2026-08-01").unwrap(),
    );
    insert_added_movie(
        path,
        FILMS,
        "streak",
        "2007",
        date_seconds("2026-07-01").unwrap(),
    );
    insert_added_movie(
        path,
        FILMS,
        "apart",
        "1994",
        date_seconds("2026-06-01").unwrap(),
    );
    insert_series_page(path, SHOWS, "serial", "2004", "{}");
    insert_genre(path, FILMS, "old", 0, "Western");
    insert_genre(path, FILMS, "new", 0, "Western");
    insert_genre(path, FILMS, "new", 1, "Drama");
    insert_genre(path, FILMS, "streak", 0, "Crime");
    insert_genre(path, FILMS, "streak", 1, "Western");
    insert_genre(path, FILMS, "apart", 0, "Drama");
    insert_genre(path, SHOWS, "serial", 0, "Western");
}

fn ids(answer: &Answer) -> Vec<&str> {
    answer.slots.iter().map(|slot| slot.id.as_str()).collect()
}

#[test]
fn a_genre_reads_the_titles_that_lead_with_it_first_and_then_newest_release() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    westerns(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let answer = source.wall(&genre("Western", Order::Released));

    assert_eq!(answer.name, "Western");
    assert_eq!(ids(&answer), ["serial", "new", "old", "streak"]);
    assert_eq!(answer.slots[0].kind, "series");
    assert_eq!(answer.slots[0].library, SHOWS);
    assert_eq!(answer.slots[1].kind, "movies");
    assert_eq!(answer.slots[1].library, FILMS);
    assert_eq!(answer.slots[1].title, "Film new");
    assert_eq!(answer.slots[1].art, "new.jpg");
}

#[test]
fn a_series_of_a_genre_carries_the_seasons_its_episodes_fall_into() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    westerns(&path);
    for (season, episode) in [(1, 1), (1, 2), (2, 1)] {
        insert_episode(
            &path,
            SHOWS,
            &format!("episode:{season}-{episode}"),
            "serial",
            season,
            episode,
        );
    }

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let answer = source.wall(&genre("Western", Order::Released));

    assert_eq!(answer.slots[0].id, "serial");
    assert_eq!(answer.slots[0].seasons, 2);
    assert_eq!(answer.slots[1].seasons, 0);
}

#[test]
fn a_genre_ordered_by_arrival_keeps_the_rank_first() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    westerns(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let answer = source.wall(&genre("Western", Order::Added));

    assert_eq!(ids(&answer), ["old", "new", "serial", "streak"]);
}

#[test]
fn a_genre_no_title_carries_answers_nothing() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    westerns(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let answer = source.wall(&genre("Musical", Order::Released));

    assert_eq!(answer.name, "Musical");
    assert!(answer.slots.is_empty());
}

// The posters of one entry, each with the library it resolves against.
fn art(entries: &[GenreEntry], name: &str) -> Vec<(String, String)> {
    entries
        .iter()
        .find(|entry| entry.name == name)
        .expect("the fixture carries the genre")
        .art
        .clone()
}

// One poster of a library, as the entries name it.
fn poster(library: &str, id: &str) -> (String, String) {
    (library.to_string(), format!("{id}.jpg"))
}

#[test]
fn every_genre_carries_its_count_and_the_posters_of_its_newest_titles() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    westerns(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let entries = source.genres();

    let names: Vec<&str> = entries.iter().map(|entry| entry.name.as_str()).collect();
    assert_eq!(names, ["Crime", "Drama", "Western"]);
    let counts: Vec<u64> = entries.iter().map(|entry| entry.titles).collect();
    assert_eq!(counts, [1, 2, 4]);
    assert_eq!(art(&entries, "Crime"), [poster(FILMS, "streak")]);
    assert_eq!(
        art(&entries, "Drama"),
        [poster(FILMS, "apart"), poster(FILMS, "new")]
    );
    // Every Western poster but two stands on an earlier tile of the row.
    assert_eq!(
        art(&entries, "Western"),
        [poster(SHOWS, "serial"), poster(FILMS, "old")]
    );
}

#[test]
fn a_genre_leads_with_the_titles_it_is_the_main_genre_of_then_fills_by_release() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    for (id, released, rank) in [
        ("main-new", "2004", 0),
        ("main-old", "1969", 0),
        ("second", "1990", 1),
        ("third", "2010", 2),
    ] {
        insert_added_movie(&path, FILMS, id, released, 0);
        insert_genre(&path, FILMS, id, rank, "Western");
    }

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let entries = source.genres();

    assert_eq!(
        art(&entries, "Western"),
        [
            poster(FILMS, "main-new"),
            poster(FILMS, "main-old"),
            poster(FILMS, "third"),
            poster(FILMS, "second"),
        ]
    );
}

#[test]
fn a_genres_posters_come_from_every_library_and_skip_the_titles_with_no_art() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    westerns(&path);
    insert_added_movie(
        &path,
        FILMS,
        "bare",
        "2020",
        date_seconds("2026-10-01").unwrap(),
    );
    let connection = Connection::open(&path).unwrap();
    connection
        .execute("UPDATE movies SET art = '' WHERE id = 'bare'", ())
        .unwrap();
    insert_genre(&path, FILMS, "bare", 0, "Western");
    insert_genre(&path, FILMS, "bare", 1, "Silent");
    insert_genre(&path, SHOWS, "serial", 1, "Drama");

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let entries = source.genres();

    assert_eq!(
        art(&entries, "Drama"),
        [
            poster(FILMS, "apart"),
            poster(SHOWS, "serial"),
            poster(FILMS, "new"),
        ]
    );
    assert_eq!(art(&entries, "Western"), [poster(FILMS, "old")]);
    assert_eq!(
        entries.iter().find(|entry| entry.name == "Silent"),
        Some(&GenreEntry {
            name: "Silent".into(),
            titles: 1,
            art: Vec::new(),
        })
    );
    let counts: Vec<u64> = entries.iter().map(|entry| entry.titles).collect();
    assert_eq!(counts, [1, 3, 1, 5]);
}

// A person over the works floor, one at it, a set of each size from one to
// four, and no genre but Western with four titles.
fn a_pool(path: &Path) {
    westerns(path);
    insert_contributor(path, FILMS, ".contributors/busy", "A Busy One", (0, 1));
    insert_contributor(path, FILMS, ".contributors/rare", "A Rare One", (0, 0));
    for (billing, item) in ["old", "new", "streak", "apart"].into_iter().enumerate() {
        insert_credit(
            path,
            FILMS,
            item,
            billing as i64,
            (".contributors/busy", "A Busy One"),
            ("actor", "The Part"),
        );
    }
    // A second credit on one title is one work, not two.
    insert_credit(
        path,
        FILMS,
        "old",
        9,
        (".contributors/busy", "A Busy One"),
        ("director", ""),
    );
    for (billing, item) in ["old", "new", "streak"].into_iter().enumerate() {
        insert_credit(
            path,
            FILMS,
            item,
            10 + billing as i64,
            (".contributors/rare", "A Rare One"),
            ("writer", ""),
        );
    }
    insert_credit(path, FILMS, "apart", 20, ("", "Nobody"), ("writer", ""));
    insert_set(path, FILMS, "set:pair", "The Pair");
    insert_set(path, FILMS, "set:lone", "The Lone");
    let connection = Connection::open(path).unwrap();
    connection
        .execute(
            "UPDATE movies SET set_id = 'set:pair' WHERE id IN ('old', 'new')",
            (),
        )
        .unwrap();
    connection
        .execute(
            "UPDATE movies SET set_id = 'set:lone' WHERE id = 'apart'",
            (),
        )
        .unwrap();
    insert_set(path, FILMS, "set:three", "The Three");
    insert_set(path, FILMS, "set:four", "The Four");
    for number in 0..7 {
        let id = format!("part-{number}");
        insert_added_movie(path, FILMS, &id, "1990", 0);
        let set = ["set:three", "set:four"][usize::from(number >= 3)];
        connection
            .execute("UPDATE movies SET set_id = ? WHERE id = ?", (set, &id))
            .unwrap();
    }
}

#[test]
fn the_pool_holds_every_genre_weighed_with_its_leading_titles_twice() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_pool(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let pool = source.pool(TODAY);

    let genres: Vec<(&str, u64)> = pool
        .iter()
        .filter(|candidate| candidate.kind() == Kind::Genre)
        .map(|candidate| (candidate.name.as_str(), candidate.weight))
        .collect();
    assert_eq!(genres, [("Western", 7)]);
    assert_eq!(
        pool[0].query,
        Query::Genre {
            name: "Western".into(),
            order: Order::Released,
            sort: GenreSort::default(),
        }
    );
}

#[test]
fn the_pool_holds_a_person_over_the_floor_and_a_set_that_fills_a_strip() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_pool(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let pool = source.pool(TODAY);

    let rest: Vec<&Candidate> = pool
        .iter()
        .filter(|candidate| candidate.kind() != Kind::Genre)
        .collect();
    assert_eq!(
        rest,
        [
            &Candidate {
                query: Query::Person {
                    library: FILMS.into(),
                    path: ".contributors/busy".into(),
                },
                name: "A Busy One".into(),
                weight: WORKS_FLOOR + 1,
            },
            &Candidate {
                query: Query::Set {
                    library: FILMS.into(),
                    id: "set:four".into(),
                },
                name: "The Four".into(),
                weight: 4,
            },
        ]
    );
}

// Every candidate of the pool fills the strip the draw would give it. A
// set of three films and a genre of three titles once took a place in the
// day's draw, and the strip then drew nothing.
#[test]
fn every_candidate_of_the_pool_fills_a_strip() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_pool(&path);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let pool = source.pool(TODAY);

    let held: Vec<(&str, bool)> = pool
        .iter()
        .map(|candidate| {
            let slots = source.wall(&candidate.query).slots.len();
            (candidate.name.as_str(), slots >= FLOOR)
        })
        .collect();
    assert_eq!(
        held,
        [("Western", true), ("A Busy One", true), ("The Four", true)]
    );
}

#[test]
fn an_empty_catalog_has_an_empty_pool() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);

    let mut source = LocalCatalog::new(&path, NO_AGENT);
    assert!(source.pool(TODAY).is_empty());
}

// A second busy person beside the pool's, born on this date and leading
// this many films of their own, each billed fourth.
fn born(path: &Path, who: &str, date: &str, leads: i64) {
    let entry = format!(".contributors/{who}");
    insert_contributor(path, FILMS, &entry, who, (0, 0));
    Connection::open(path)
        .unwrap()
        .execute(
            "UPDATE contributors SET born = ? WHERE path = ?",
            (date, &entry),
        )
        .unwrap();
    for number in 0..leads {
        let item = format!("{who}-{number}");
        insert_added_movie(path, FILMS, &item, "1990", 0);
        insert_credit(path, FILMS, &item, 3, (&entry, who), ("actor", "The Part"));
    }
}

fn people(path: &Path, today: Date) -> Vec<(String, u64)> {
    LocalCatalog::new(path, NO_AGENT)
        .pool(today)
        .into_iter()
        .filter(|candidate| candidate.kind() == Kind::Person)
        .map(|candidate| (candidate.name, candidate.weight))
        .collect()
}

#[test]
fn a_birthday_takes_the_place_and_the_weight_of_every_other_person() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_pool(&path);
    born(&path, "Ada", "1962-09-03", 8);

    assert_eq!(people(&path, TODAY), [("Ada".to_string(), 8 + 4)]);
    let tomorrow = Date { day: 4, ..TODAY };
    assert_eq!(
        people(&path, tomorrow),
        [("A Busy One".to_string(), 4), ("Ada".to_string(), 8)]
    );
}

#[test]
fn two_birthdays_share_the_weight_by_the_works_each_leads() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    born(&path, "Ada", "1962-09-03", 8);
    born(&path, "Bram", "1931-09-03", 16);

    assert_eq!(
        people(&path, TODAY),
        [("Ada".to_string(), 8), ("Bram".to_string(), 16)]
    );
}

// Seven leads is under the floor, and January 1 is the date a provider
// gives a person whose year alone is known.
#[test]
fn a_birthday_with_few_leads_or_on_the_first_of_january_changes_nothing() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_pool(&path);
    born(&path, "Ada", "1962-09-03", 7);
    born(&path, "Bram", "1931-01-01", 16);

    assert_eq!(people(&path, TODAY).len(), 3);
    let new_year = Date {
        year: 2027,
        month: 1,
        day: 1,
    };
    assert_eq!(people(&path, new_year).len(), 3);
}
