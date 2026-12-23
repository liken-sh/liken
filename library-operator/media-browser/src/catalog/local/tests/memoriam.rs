// The people who died lately, as the local catalog answers them and as the
// home page shows them.

use super::*;
use crate::catalog::draw::Date;
use crate::catalog::pool::Candidate;
use crate::screens::home::{self, Strip};

const FILMS: &str = "default/films";
const OTHER: &str = "default/other";
const DIED: &str = "2026-12-09";

fn day(iso: &str) -> Date {
    Date::from_seconds(crate::catalog::recency::date_seconds(iso).expect("a whole day"))
}

// One person who died, and the films they are credited in: each film's id,
// the part, and the billing. A film's id is also its release, so a later
// one is newer.
fn dead(path: &Path, library: &str, name: &str, dates: (&str, &str), films: &[(&str, &str, i64)]) {
    let entry = format!(".contributors/{name}");
    insert_contributor(path, library, &entry, name, (0, 0));
    Connection::open(path)
        .unwrap()
        .execute(
            "UPDATE contributors SET born = '1930-04-02', died = ?, died_found = ? \
             WHERE library = ? AND path = ?",
            (dates.0, dates.1, library, &entry),
        )
        .unwrap();
    for (film, part, billing) in films {
        credit(path, library, film, *billing, (&entry, name), part);
    }
}

// A credit in a film, which the library then holds.
fn credit(path: &Path, library: &str, film: &str, billing: i64, person: (&str, &str), part: &str) {
    Connection::open(path)
        .unwrap()
        .execute(
            "INSERT OR IGNORE INTO movies (library, id, kind, title, released, art, body) \
             VALUES (?, ?, 'movies', ?, ?, '', '{}')",
            (library, film, format!("Film {film}"), film),
        )
        .unwrap();
    insert_credit(path, library, film, billing, person, (part, ""));
}

// The name that makes two libraries' entries one person.
fn same_person(path: &Path, name: &str) {
    for library in [FILMS, OTHER] {
        Connection::open(path)
            .unwrap()
            .execute(
                "INSERT INTO contributor_aliases (library, scheme, id, path) \
                 VALUES (?, 'tmdb', ?, ?)",
                (library, name, format!(".contributors/{name}")),
            )
            .unwrap();
    }
}

fn led(ids: &[&'static str]) -> Vec<(&'static str, &'static str, i64)> {
    ids.iter().map(|id| (*id, "actor", 0)).collect()
}

fn shared(path: &Path, today: &str) -> Vec<String> {
    LocalCatalog::new(path, NO_AGENT)
        .remembered(day(today))
        .shared
        .iter()
        .map(|slot| slot.id.clone())
        .collect()
}

// The headings of the home page's strips on one day, and the cards of each.
fn page(path: &Path, today: &str) -> Vec<Strip> {
    let mut source = LocalCatalog::new(path, NO_AGENT);
    home::read(&mut source, day(today), &[], &[])
        .blocks
        .into_iter()
        .filter_map(|block| match block {
            home::Block::Strip(strip) => Some(strip),
            home::Block::Banner(_) => None,
        })
        .collect()
}

#[test]
fn a_person_is_shown_from_the_death_to_the_seventh_day() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    dead(&path, FILMS, "Ada Example", (DIED, ""), &led(&["1968"]));
    dead(
        &path,
        FILMS,
        "Bo Sample",
        (DIED, "2026-12-14"),
        &led(&["1970"]),
    );
    // An old death that a scan reads for the first time is no news.
    dead(
        &path,
        FILMS,
        "Cy Specimen",
        ("1999-05-06", "2026-12-14"),
        &led(&["1972"]),
    );
    dead(
        &path,
        FILMS,
        "Dee Player",
        ("2026-12", "2026-12-14"),
        &led(&["1974"]),
    );

    let cases = [
        ("2026-12-08", vec![]),
        ("2026-12-09", vec!["1968", "1970"]),
        ("2026-12-16", vec!["1968", "1970"]),
        ("2026-12-17", vec!["1970"]),
        ("2026-12-21", vec!["1970"]),
        ("2026-12-22", vec![]),
    ];
    for (today, want) in cases {
        assert_eq!(shared(&path, today), want, "{today}");
    }
}

#[test]
fn a_catalog_without_the_day_a_death_was_found_counts_from_the_death() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    dead(
        &path,
        FILMS,
        "Ada Example",
        (DIED, "2026-12-14"),
        &led(&["1968"]),
    );
    Connection::open(&path)
        .unwrap()
        .execute_batch("ALTER TABLE contributors DROP COLUMN died_found")
        .unwrap();

    assert_eq!(shared(&path, "2026-12-16"), ["1968"]);
    assert_eq!(shared(&path, "2026-12-17"), [] as [&str; 0]);
}

#[test]
fn a_person_in_two_libraries_is_shown_once_and_so_is_a_film() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    dead(
        &path,
        FILMS,
        "Ada Example",
        (DIED, ""),
        &led(&["1968", "1970"]),
    );
    // The film both libraries hold is a small part in this one's copy.
    let films = [("1970", "actor", 9), ("1972", "director", 20)];
    dead(&path, OTHER, "Ada Example", (DIED, ""), &films);
    same_person(&path, "Ada Example");

    assert_eq!(shared(&path, DIED), ["1972", "1970", "1968"]);
}

#[test]
fn the_parts_a_person_had_choose_their_films() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    let parts = [
        ("1960", "actor", 5),
        ("1962", "actor", 6),
        ("1964", "director", 30),
        ("1966", "writer", 0),
    ];
    dead(&path, FILMS, "Ada Example", (DIED, ""), &parts);
    assert_eq!(shared(&path, DIED), ["1964", "1960"]);

    dead(
        &path,
        FILMS,
        "Bo Sample",
        ("2026-12-10", ""),
        &[("1970", "actor", 6), ("1972", "writer", 0)],
    );
    dead(
        &path,
        FILMS,
        "Cy Specimen",
        ("2026-12-10", ""),
        &[("1974", "writer", 0)],
    );
    assert_eq!(shared(&path, "2026-12-10"), ["1970", "1964", "1960"]);
}

#[test]
fn the_shared_strip_is_first_and_a_strip_of_their_own_is_behind_the_next_one() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    let four = led(&["1968", "1970", "1972", "1974"]);
    dead(&path, FILMS, "Ada Example", (DIED, ""), &four);
    dead(
        &path,
        FILMS,
        "Bo Sample",
        ("2026-12-10", ""),
        &led(&["1980"]),
    );

    let mut strips = page(&path, "2026-12-10");
    strips.retain(|strip| !strip.items.is_empty());

    assert_eq!(strips[0].heading, "In memoriam");
    assert_eq!(strips[0].items.len(), 1);
    let card = &strips[0].items[0];
    assert_eq!(card.caption, "Bo Sample");
    assert_eq!(card.under, "1930\u{2013}2026");
    assert!(strips[0].last.is_none());
    assert_eq!(strips[1].heading, "Recently added");
    assert_eq!(
        strips[2].heading,
        "Ada Example · in memoriam · 1930\u{2013}2026"
    );
    let ids: Vec<&str> = strips[2]
        .items
        .iter()
        .map(|item| item.id.as_str())
        .collect();
    assert_eq!(ids, ["1974", "1972", "1970", "1968"]);
    let about = strips[2].last.as_ref().expect("the slot about them");
    assert_eq!(about.words, "About Ada Example");
}

#[test]
fn a_person_with_a_strip_of_their_own_is_not_drawn_as_well() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    let five = led(&["1968", "1970", "1972", "1974", "1976"]);
    dead(&path, FILMS, "Ada Example", (DIED, ""), &five);
    let theirs = |strips: &[Strip]| {
        strips
            .iter()
            .filter(|strip| strip.heading.starts_with("Ada Example"))
            .count()
    };
    let mut source = LocalCatalog::new(&path, NO_AGENT);
    let about = |candidate: &Candidate| matches!(candidate.query, Query::Person { .. });
    assert!(source.pool(day(DIED)).iter().any(about));

    assert_eq!(theirs(&page(&path, DIED)), 1);
    // The day after the last, the draw may take them again.
    assert_eq!(theirs(&page(&path, "2026-12-17")), 1);
    let strips = page(&path, "2026-12-17");
    assert!(
        !strips
            .iter()
            .any(|strip| strip.heading.contains("in memoriam"))
    );
}

#[test]
fn a_read_that_the_page_asks_twice_is_made_once() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    dead(&path, FILMS, "Ada Example", (DIED, ""), &led(&["1968"]));
    let mut source = LocalCatalog::new(&path, NO_AGENT);

    source.begin_page_read();
    let first = source.remembered(day(DIED));
    dead(&path, FILMS, "Bo Sample", (DIED, ""), &led(&["1970"]));
    assert_eq!(source.remembered(day(DIED)), first);
    source.end_page_read();

    assert_eq!(source.remembered(day(DIED)).shared.len(), 2);
}
