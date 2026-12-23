// The lists the day may draw, as the local catalog answers them: the
// anniversaries, and the films the viewers and the critics disagreed on.

use super::*;
use crate::catalog::draw::Date;
use crate::catalog::pool::Kind;
use crate::catalog::reception::{Scores, Side};
use crate::catalog::{Answer, Slot};

const FILMS: &str = "default/films";
const OTHER: &str = "default/other";

const TODAY: Date = Date {
    year: 2026,
    month: 12,
    day: 28,
};

fn ids(answer: &Answer) -> Vec<&str> {
    answer.slots.iter().map(|slot| slot.id.as_str()).collect()
}

fn anniversaries(path: &Path) -> Answer {
    LocalCatalog::new(path, NO_AGENT).wall(&Query::Anniversaries { today: TODAY })
}

fn disputed(path: &Path, side: Side) -> Answer {
    LocalCatalog::new(path, NO_AGENT).wall(&Query::Disputed { side })
}

// One film with these ratings in its body.
fn rated(path: &Path, library: &str, id: &str, ratings: serde_json::Value) {
    let body = serde_json::json!({ "ratings": ratings }).to_string();
    Connection::open(path)
        .unwrap()
        .execute(
            "INSERT INTO movies (library, id, kind, title, released, body) \
             VALUES (?, ?, 'movies', ?, '1999', ?)",
            (library, id, format!("Film {id}"), body),
        )
        .unwrap();
}

fn three(imdb: f64, metacritic: i64, tomatometer: i64) -> serde_json::Value {
    serde_json::json!({
        "imdb": imdb,
        "metacritic": metacritic,
        "tomatometerallcritics": tomatometer,
    })
}

#[test]
fn the_anniversaries_come_from_every_library_across_the_turn_of_the_year() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    for (library, id, released) in [
        (FILMS, "today", "1996-12-28"),
        (FILMS, "after", "2017-01-04"),
        (OTHER, "before", "2001-12-24"),
        (FILMS, "far", "1996-12-01"),
        (FILMS, "odd", "1999-12-28"),
        // A year alone sorts between the last day of one year and the
        // first of the next, inside a run that turns the year.
        (FILMS, "year", "2017"),
    ] {
        insert_added_movie(&path, library, id, released, 0);
    }

    let answer = anniversaries(&path);

    assert_eq!(ids(&answer), ["today", "before", "after"]);
    assert_eq!(answer.slots[1].library, OTHER);
    assert_eq!(answer.slots[0].title, "Film today");
    assert_eq!(answer.slots[0].art, "today.jpg");
}

#[test]
fn a_disputed_film_carries_its_scores_and_the_widest_gap_leads() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    rated(&path, FILMS, "near", three(7.0, 40, 40));
    rated(&path, OTHER, "wide", three(7.6, 30, 34));
    rated(&path, FILMS, "agreed", three(7.0, 70, 70));
    rated(&path, FILMS, "acclaimed", three(5.8, 86, 85));

    let viewers = disputed(&path, Side::Viewers);
    assert_eq!(ids(&viewers), ["wide", "near"]);
    let wide: &Slot = &viewers.slots[0];
    assert_eq!(
        (wide.library.as_str(), wide.title.as_str()),
        (OTHER, "Film wide")
    );
    assert_eq!(
        wide.scores,
        Some(Scores {
            imdb: 76,
            metacritic: 30,
            tomatometer: 34,
        })
    );
    assert_eq!(ids(&disputed(&path, Side::Critics)), ["acclaimed"]);
}

#[test]
fn a_film_without_three_numbers_is_in_neither_list() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    rated(&path, FILMS, "unscored", serde_json::json!({}));
    rated(&path, FILMS, "viewers", serde_json::json!({ "imdb": 9.0 }));
    rated(
        &path,
        FILMS,
        "critics",
        serde_json::json!({ "metacritic": 90, "tomatometerallcritics": 95 }),
    );
    rated(
        &path,
        FILMS,
        "words",
        serde_json::json!({
            "imdb": "nine",
            "metacritic": 30,
            "tomatometerallcritics": 30,
        }),
    );

    assert!(disputed(&path, Side::Viewers).slots.is_empty());
    assert!(disputed(&path, Side::Critics).slots.is_empty());
}

// Four viewers' films, three the critics liked more, and three
// anniversaries: only the first fills a strip.
#[test]
fn the_pool_holds_a_list_only_where_it_fills_a_strip() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    for number in 0..4 {
        rated(&path, FILMS, &format!("liked-{number}"), three(8.0, 30, 30));
    }
    for number in 0..3 {
        rated(
            &path,
            FILMS,
            &format!("lauded-{number}"),
            three(5.0, 90, 90),
        );
        insert_added_movie(&path, FILMS, &format!("aged-{number}"), "1996-12-28", 0);
    }

    let lists: Vec<(Query, u64)> = LocalCatalog::new(&path, NO_AGENT)
        .pool(TODAY)
        .into_iter()
        .filter(|candidate| candidate.kind() == Kind::List)
        .map(|candidate| (candidate.query, candidate.weight))
        .collect();

    assert_eq!(
        lists,
        [(
            Query::Disputed {
                side: Side::Viewers
            },
            1
        )]
    );
}

// The pool weighs both sides and the drawn strip reads one, so a page
// walks the films for their scores once. The film that lands between the
// two reads is the proof.
#[test]
fn one_page_reads_the_scores_once() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    rated(&path, FILMS, "first", three(8.0, 30, 30));
    let viewers = Query::Disputed {
        side: Side::Viewers,
    };
    let mut source = LocalCatalog::new(&path, NO_AGENT);

    source.begin_page_read();
    source.pool(TODAY);
    rated(&path, FILMS, "second", three(8.0, 20, 20));
    assert_eq!(ids(&source.wall(&viewers)), ["first"]);
    source.end_page_read();

    assert_eq!(ids(&source.wall(&viewers)), ["second", "first"]);
}
