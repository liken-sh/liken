// The two rating orders, as the local catalog answers them on a library's
// wall, a genre's, and a studio's: by the rating column, and by the body for
// a row the scan has not written since the column arrived.

use super::*;
use crate::catalog::{GenreSort, Order};

const FILMS: &str = "default/films";
const SHOWS: &str = "default/shows";
const STUDIO: &str = "Gullwing Pictures";
const GENRE: &str = "Drama";

// One title of the genre and the studio, with the scores its body holds and
// the rating column as the scan wrote it, or NULL where the scan has not.
fn insert(path: &Path, table: &str, id: &str, scores: &str, rating: Option<f64>) {
    let library = match table {
        "movies" => FILMS,
        _ => SHOWS,
    };
    let body = format!(r#"{{"studios": ["{STUDIO}"], "ratings": {scores}}}"#);
    let connection = Connection::open(path).unwrap();
    connection
        .execute(
            &format!(
                "INSERT INTO {table} (library, id, kind, title, sort_key, body, rating) \
                 VALUES (?1, ?2, ?3, ?2, ?2, ?4, ?5)"
            ),
            (library, id, table, body, rating),
        )
        .unwrap();
    connection
        .execute(
            "INSERT INTO genres (library, item, rank, genre) VALUES (?, ?, 0, ?)",
            (library, id, GENRE),
        )
        .unwrap();
}

// Four films and a series. Two films share a rating, one has TMDb's alone,
// and one has no score out of ten. `filled` is whether a scan has written
// the rating column.
fn rated(path: &Path, filled: impl Fn(&str) -> bool) {
    for (table, id, scores, rating) in [
        (
            "movies",
            "amber",
            r#"{"imdb": 6.1, "themoviedb": 9.0}"#,
            Some(6.1),
        ),
        ("movies", "brine", r#"{"metacritic": 88}"#, None),
        ("movies", "cusp", r#"{"themoviedb": 2.94}"#, Some(2.9)),
        ("movies", "delta", r#"{"imdb": 6.1}"#, Some(6.1)),
        ("series", "ember", r#"{"imdb": 7}"#, Some(7.0)),
    ] {
        insert(path, table, id, scores, rating.filter(|_| filled(id)));
    }
}

fn library(sort: Sort) -> Query {
    Query::Library {
        library: FILMS.into(),
        sort,
    }
}

fn genre(sort: Sort) -> Query {
    Query::Genre {
        name: GENRE.into(),
        order: Order::Released,
        sort: GenreSort::By(sort),
    }
}

fn studio(sort: Sort) -> Query {
    Query::Studio {
        name: STUDIO.into(),
        sort,
    }
}

// Each title of one wall with the number its card shows.
fn read(source: &mut LocalCatalog, query: &Query) -> Vec<String> {
    let slots = source.wall(query).slots;
    slots
        .iter()
        .map(|slot| match slot.score {
            Some(score) => format!("{} {score}", slot.id),
            None => slot.id.clone(),
        })
        .collect()
}

// Every state of the rating column a browser can meet, by the titles whose
// column a scan has written: none before the first walk, some part way
// through it, and all of them after it.
const WRITTEN: [&[&str]; 3] = [
    &[],
    &["delta"],
    &["amber", "brine", "cusp", "delta", "ember"],
];

fn every_state(check: impl Fn(&mut LocalCatalog, &[&str])) {
    for written in WRITTEN {
        let dir = TempDir::new().unwrap();
        let path = fixture(&dir);
        rated(&path, |id| written.contains(&id));
        check(&mut LocalCatalog::new(&path, NO_AGENT), written);
    }
}

// A catalog whose agent has not loaded the schema with the rating column,
// which is every catalog for a while during an upgrade.
fn without_the_column(path: &Path) {
    rated(path, |_| false);
    Connection::open(path)
        .unwrap()
        .execute_batch(
            "DROP INDEX movies_library_rating; DROP INDEX series_library_rating; \
             ALTER TABLE movies DROP COLUMN rating; ALTER TABLE series DROP COLUMN rating;",
        )
        .unwrap();
}

#[test]
fn a_catalog_without_the_rating_column_reads_every_score_from_the_body() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    without_the_column(&path);
    let mut source = LocalCatalog::new(&path, NO_AGENT);

    let highest = ["ember 7.0", "amber 6.1", "delta 6.1", "cusp 2.9", "brine"];
    let lowest = ["cusp 2.9", "amber 6.1", "delta 6.1", "ember 7.0", "brine"];
    assert_eq!(read(&mut source, &library(Sort::Highest)), highest[1..]);
    assert_eq!(
        read(&mut source, &library(Sort::Lowest)),
        ["cusp 2.9", "amber 6.1", "delta 6.1", "brine"]
    );
    for query in [genre, studio] {
        assert_eq!(read(&mut source, &query(Sort::Highest)), highest);
        assert_eq!(read(&mut source, &query(Sort::Lowest)), lowest);
    }
    assert!(source.connection.is_some());
}

#[test]
fn a_library_wall_answers_both_rating_orders_with_the_unrated_last() {
    every_state(|source, written| {
        assert_eq!(
            read(source, &library(Sort::Highest)),
            ["amber 6.1", "delta 6.1", "cusp 2.9", "brine"],
            "{written:?}"
        );
        assert_eq!(
            read(source, &library(Sort::Lowest)),
            ["cusp 2.9", "amber 6.1", "delta 6.1", "brine"],
            "{written:?}"
        );
    });
}

#[test]
fn a_genre_wall_and_a_studio_wall_order_the_titles_of_both_kinds() {
    every_state(|source, written| {
        for query in [genre, studio] {
            assert_eq!(
                read(source, &query(Sort::Highest)),
                ["ember 7.0", "amber 6.1", "delta 6.1", "cusp 2.9", "brine"],
                "{written:?}"
            );
            assert_eq!(
                read(source, &query(Sort::Lowest)),
                ["cusp 2.9", "amber 6.1", "delta 6.1", "ember 7.0", "brine"],
                "{written:?}"
            );
        }
    });
}

#[test]
fn a_wall_in_any_other_order_carries_no_score() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    rated(&path, |_| true);
    let mut source = LocalCatalog::new(&path, NO_AGENT);

    for query in [
        library(Sort::Title),
        genre(Sort::Newest),
        studio(Sort::Oldest),
    ] {
        let slots = source.wall(&query).slots;
        assert!(!slots.is_empty(), "{query:?}");
        assert!(slots.iter().all(|slot| slot.score.is_none()), "{query:?}");
    }
}
