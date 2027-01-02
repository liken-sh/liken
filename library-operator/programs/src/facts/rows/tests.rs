//! The phases of a Job write rows while the walk of the same Job runs. The walk read a folder before
//! that, and what it deletes at its end is none of those rows.

use serde_json::json;
use volume::names::Kind;

use crate::catalog::marks;
use crate::facts::testing::Rig;
use crate::facts::{FactRun, art, contributors, identity, keywords, nfo, trailers};

const FILM: &str = "Winter Harbour (2011)";
const OREN: &str = ".contributors/or/oren-tally";
const OTHER: &str = ".contributors/or/oren-tally-imdb-nm9000031";

/// A library with one film, as a walk read it, and a TMDb that knows it. Without an id, the film has
/// the name of a set.
fn a_film(id: &str) -> Rig {
    let rig = Rig::new(Kind::Movies)
        .with("LIBRARY_SOURCES", "tmdb")
        .with("LIBRARY_LANGUAGES", "en")
        .with("KEYWORD_SOURCES", "tmdb")
        .with("TMDB_TOKEN", "k")
        .with(
            "LIBRARY_SUBGENRES",
            r#"[{"theme": "heists", "name": "Heists", "keywords": ["heist"]}]"#,
        );
    rig.write(&format!("{FILM}/{FILM}.mkv"), "a film");
    rig.write(
        &format!("{FILM}/movie.nfo"),
        &format!("<movie>\n  <title>Winter Harbour</title>\n  {id}\n</movie>\n"),
    );
    rig.walk();
    rig.answer(
        "/3/search/movie",
        &json!({"results": [{"id": 11, "title": "Winter Harbour", "release_date": "2011-05-06"}]}),
    );
    rig.answer("/3/movie/11/external_ids", &json!({}));
    rig.answer(
        "/3/movie/11",
        &json!({"id": 11, "overview": "A harbour.", "genres": [{"id": 1, "name": "Drama"}]}),
    );
    rig.answer(
        "/3/movie/11/credits",
        &json!({"cast": [{"id": 1, "name": "Ada Ferris", "character": "Keeper", "order": 0}]}),
    );
    rig.answer(
        "/3/movie/11/keywords",
        &json!({"keywords": [{"name": "heist"}]}),
    );
    rig.answer(
        "/3/movie/11/videos",
        &json!({"results": [{"name": "Trailer", "key": "k1", "site": "YouTube", "type": "Trailer", "official": true, "size": 720, "iso_639_1": "en"}]}),
    );
    rig.answer(
        "/3/movie/11/images",
        &json!({"posters": [{"file_path": "/p.jpg", "iso_639_1": "en", "vote_average": 5}]}),
    );
    rig.answer(
        "/3/configuration",
        &json!({"images": {"secure_base_url": "https://images.example.org/t/p/", "poster_sizes": ["w780"]}}),
    );
    rig.answer_with("/t/p/w780/p.jpg", 200, b"a picture");
    rig
}

fn a_known_film() -> Rig {
    a_film("<uniqueid type=\"tmdb\" default=\"true\">11</uniqueid>")
}

fn a_film_of_a_set() -> Rig {
    a_film("<set><name>The Harbour Films</name></set>")
}

/// Entries of one person, and a credit of the one that goes when they become one.
fn a_person(entries: &[(&str, &str)]) -> Rig {
    let rig = Rig::new(Kind::Movies).with("TMDB_TOKEN", "k");
    for (path, ids) in entries {
        rig.write(
            &format!("{path}/contributor.yaml"),
            &format!("name: Oren Tally\nids: {{{ids}}}\n"),
        );
    }
    rig.walk();
    rig.answer(
        "/3/person/9031",
        &json!({"id": 9031, "name": "Oren Tally", "birthday": "1961-03-14"}),
    );
    rig.answer(
        "/3/person/9031/external_ids",
        &json!({"imdb_id": "nm9000031"}),
    );
    rig.set(&format!(
        "INSERT INTO credits (library, item, contributor, name) VALUES ('house/films', 'movie:tmdb:11', '{OTHER}', 'Oren Tally')"
    ));
    rig
}

/// Runs a fact after the walk began, and ends the walk. The rows of each query are those that the
/// fact wrote, and they stay.
fn keeps(rig: &Rig, runs: &[FactRun], fact: &str, queries: &[&str]) {
    let epoch = marks::time_of(rig.clock.now());
    rig.run(runs, fact).unwrap();
    for query in queries {
        let written = rig.column(query);
        assert!(!written.is_empty(), "{fact} wrote nothing for {query}");
    }
    let held = || queries.iter().map(|query| rig.column(query)).collect();
    let written: Vec<Vec<String>> = held();
    rig.work().catalog.prune("house/films", epoch).unwrap();
    assert_eq!(held(), written, "{fact}");
}

#[test]
fn the_rows_of_a_fact_about_a_title_outlive_the_walk_beside_it() {
    let credits = [
        "SELECT item || name FROM credits",
        "SELECT path FROM contributors",
        "SELECT path || id FROM contributor_ids",
        "SELECT item FROM attempts WHERE concern = 'credits'",
    ];
    keeps(&a_known_film(), nfo::RUNS, "credits", &credits);
    let genres = ["SELECT item || genre FROM genres"];
    keeps(&a_known_film(), nfo::RUNS, "overview", &genres);
    let themes = ["SELECT item || theme FROM themes"];
    keeps(&a_known_film(), keywords::RUNS, "keywords", &themes);
    let trailers = [
        "SELECT item || key FROM trailers",
        "SELECT item FROM attempts WHERE concern = 'trailer'",
    ];
    keeps(&a_known_film(), trailers::RUNS, "trailer", &trailers);
    let posters = [
        "SELECT path FROM files WHERE path LIKE '%poster.jpg'",
        "SELECT path || item FROM file_items WHERE path LIKE '%poster.jpg'",
        "SELECT item FROM attempts WHERE concern = 'poster'",
    ];
    keeps(&a_known_film(), art::RUNS, "poster", &posters);
}

#[test]
fn the_rows_under_a_new_id_outlive_the_walk_beside_it() {
    let rows = [
        "SELECT id FROM movies WHERE id = 'movie:tmdb:11'",
        "SELECT id FROM sets",
        "SELECT alias FROM aliases WHERE item = 'movie:tmdb:11'",
        "SELECT path FROM file_items WHERE item = 'movie:tmdb:11'",
    ];
    keeps(&a_film_of_a_set(), identity::RUNS, "identity", &rows);
}

#[test]
fn the_rows_of_a_person_outlive_the_walk_beside_them() {
    let rows = [
        "SELECT path || id FROM contributor_ids",
        "SELECT path || id FROM contributor_aliases",
        "SELECT item FROM attempts WHERE concern = 'contributor.ids'",
    ];
    let one = a_person(&[(OREN, "tmdb: 9031")]);
    keeps(&one, contributors::RUNS, "contributor.ids", &rows);

    let two = a_person(&[(OREN, "tmdb: 9031"), (OTHER, "imdb: nm9000031, tmdb: 9031")]);
    let merged = ["SELECT path FROM contributor_merges", rows[0], rows[1]];
    keeps(&two, contributors::RUNS, "contributor.ids", &merged);
}
