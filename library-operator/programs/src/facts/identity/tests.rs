use std::time::Duration;

use serde_json::{Value, json};
use volume::{Ledger, read_ledger};

use super::*;
use crate::facts::testing::Rig;

const DAY: Duration = Duration::from_secs(24 * 60 * 60);

const FILM: &str = "The Long Survey (1982)";
const FILM_NFO: &str = "The Long Survey (1982)/movie.nfo";
const SERIES: &str = "Pine Hollow (1990)";
const SERIES_NFO: &str = "Pine Hollow (1990)/tvshow.nfo";

/// What Sonarr writes where it knows no id of TMDb.
const OF_SONARR: &str = "<tvshow>\n  <title>Pine Hollow</title>\n  \
                         <uniqueid type=\"tvdb\" default=\"true\">113981</uniqueid>\n  \
                         <uniqueid type=\"imdb\">tt0099864</uniqueid>\n  \
                         <uniqueid type=\"tvmaze\">9001</uniqueid>\n</tvshow>\n";

fn movies(document: Option<&str>) -> Rig {
    let rig = Rig::new(Kind::Movies).with("TMDB_TOKEN", "k");
    rig.write(&format!("{FILM}/survey.mkv"), "video");
    if let Some(document) = document {
        rig.write(FILM_NFO, document);
    }
    rig.walk();
    rig.answer("/3/search/movie", &films(&[(1101, "1982-05-14")]));
    rig.answer(
        "/3/movie/1101/external_ids",
        &json!({"imdb_id": "tt9000011", "tvdb_id": 12345}),
    );
    rig
}

fn a_series(document: &str) -> Rig {
    let rig = Rig::new(Kind::Series).with("TMDB_TOKEN", "k");
    rig.write(
        &format!("{SERIES}/Season 01/Pine Hollow - S01E01.mkv"),
        "video",
    );
    rig.write(SERIES_NFO, document);
    rig.walk();
    rig
}

fn films(found: &[(i64, &str)]) -> Value {
    let film = |(id, date): &(i64, &str)| json!({"id": id, "title": "The Long Survey", "release_date": date});
    json!({"results": found.iter().map(film).collect::<Vec<_>>()})
}

fn movie_with(id: &str) -> String {
    format!("<movie>\n  <title>The Long Survey</title>\n  {id}\n</movie>\n")
}

fn series_found(id: i64, date: &str) -> Value {
    json!({"movie_results": [], "tv_results": [{"id": id, "name": "Pine Hollow", "first_air_date": date}]})
}

fn identify(rig: &Rig) {
    rig.run(RUNS, "identity").unwrap();
}

fn ledger(rig: &Rig, folder: &str) -> Ledger {
    read_ledger(&rig.root().join(folder), "identity").unwrap()
}

fn result_of(rig: &Rig, folder: &str) -> Option<String> {
    ledger(rig, folder)
        .attempt_at(SELF)
        .map(|attempt| attempt.result.clone())
}

fn item(rig: &Rig, folder: &str) -> Item {
    ledger(rig, folder).item_at(SELF).unwrap().clone()
}

fn still_missing(rig: &Rig) -> usize {
    rig.work().gap(FACT).unwrap().len()
}

#[test]
fn every_id_that_tmdb_knows_goes_into_the_file() {
    let rig = movies(None);
    identify(&rig);
    let document = rig.read(FILM_NFO);
    for id in [
        "<uniqueid type=\"tmdb\" default=\"true\">1101</uniqueid>",
        "<uniqueid type=\"imdb\">tt9000011</uniqueid>",
        "<uniqueid type=\"tvdb\">12345</uniqueid>",
    ] {
        assert!(document.contains(id), "{document}");
    }
    let item = item(&rig, FILM);
    assert_eq!(item.reason, "title and year");
    assert_eq!(
        item.id,
        Ids::from([("imdb", "tt9000011"), ("tmdb", "1101"), ("tvdb", "12345")])
    );
    assert_eq!(result_of(&rig, FILM).as_deref(), Some(result::FOUND));
    assert_eq!(rig.column("SELECT id FROM movies"), ["movie:tmdb:1101"]);
    let aliases = rig.column("SELECT alias FROM aliases WHERE item = 'movie:tmdb:1101'");
    for alias in [
        "movie:tmdb:1101",
        "movie:imdb:tt9000011",
        "movie:tvdb:12345",
    ] {
        assert!(aliases.contains(&alias.to_owned()), "{aliases:?}");
    }
    assert_eq!(
        rig.requests(),
        [
            "/3/search/movie?query=The+Long+Survey&year=1982",
            "/3/movie/1101/external_ids"
        ]
    );
}

#[test]
fn a_title_that_no_answer_names_waits() {
    for (status, answer, want, items) in [
        (
            200,
            films(&[(1101, "1982-05-14"), (9999, "1982-01-01")]),
            result::CANDIDATES,
            1,
        ),
        (200, films(&[]), result::NOTHING, 0),
        (401, json!({}), result::ERROR, 0),
    ] {
        let rig = movies(None);
        rig.answer_with("/3/search/movie", status, answer.to_string().as_bytes());
        identify(&rig);
        assert_eq!(result_of(&rig, FILM).as_deref(), Some(want));
        assert_eq!(ledger(&rig, FILM).items.len(), items);
        assert!(!rig.has(FILM_NFO));
    }
}

#[test]
fn the_length_of_the_film_is_that_of_its_nfo_file() {
    let length = "<fileinfo><streamdetails><video><durationinseconds>6540</durationinseconds></video></streamdetails></fileinfo>";
    let rig = movies(None);
    rig.write(FILM_NFO, &movie_with(length));
    rig.answer(
        "/3/search/movie",
        &films(&[(1101, "1982-05-14"), (9999, "1982-01-01")]),
    );
    rig.answer("/3/movie/1101", &json!({"runtime": 109}));
    rig.answer("/3/movie/9999", &json!({"runtime": 42}));
    identify(&rig);
    assert_eq!(item(&rig, FILM).reason, "title, year, and runtime");
}

#[test]
fn a_series_is_found_by_the_names_of_its_episodes() {
    let rig = Rig::new(Kind::Series).with("TMDB_TOKEN", "k");
    rig.write(
        "Pine Hollow/Season 01/Pine Hollow - S01E01 - Pilot.mkv",
        "video",
    );
    rig.write(
        "Pine Hollow/Season 01/Pine Hollow - S01E02 - Lanterns at Dusk.mkv",
        "video",
    );
    rig.walk();
    let show =
        |id: i64, date: &str| json!({"id": id, "name": "Pine Hollow", "first_air_date": date});
    rig.answer(
        "/3/search/tv",
        &json!({"results": [show(2103, "1990-04-12"), show(9999, "2017-05-25")]}),
    );
    let season = |one: &str, two: &str| json!({"episodes": [{"episode_number": 1, "name": one}, {"episode_number": 2, "name": two}]});
    rig.answer("/3/tv/2103/season/1", &season("Pilot", "Lanterns at Dusk"));
    rig.answer(
        "/3/tv/9999/season/1",
        &season("The Revisit, Part 1", "The Revisit, Part 2"),
    );
    identify(&rig);
    let document = rig.read("Pine Hollow/tvshow.nfo");
    assert!(
        document.contains("<uniqueid type=\"tmdb\" default=\"true\">2103</uniqueid>"),
        "{document}"
    );
    assert_eq!(item(&rig, "Pine Hollow").reason, "title and episode names");
}

#[test]
fn twelve_episodes_are_compared_at_the_most() {
    let rig = Rig::new(Kind::Series);
    for episode in 1..=15 {
        rig.write(
            &format!("Pine Hollow/Season 01/Pine Hollow - S01E{episode:02} - Part {episode}.mkv"),
            "video",
        );
    }
    let clues = episodes::clues(&rig.work(), &rig.root().join("Pine Hollow"));
    assert_eq!(
        clues.iter().map(|clue| clue.episode).collect::<Vec<_>>(),
        (1..=12).collect::<Vec<_>>()
    );
}

#[test]
fn a_movie_with_one_id_gets_the_others() {
    let found = json!({"movie_results": [{"id": 1101}], "tv_results": []});
    for (id, want, reason) in [
        (
            "<uniqueid type=\"imdb\" default=\"true\">tt9000011</uniqueid>",
            "<uniqueid type=\"tmdb\">1101</uniqueid>",
            "find by imdb tt9000011",
        ),
        (
            "<uniqueid type=\"imdb\">tt9000011</uniqueid>",
            "<uniqueid type=\"tmdb\" default=\"true\">1101</uniqueid>",
            "find by imdb tt9000011",
        ),
        (
            "<uniqueid type=\"tmdb\">1101</uniqueid>",
            "<uniqueid type=\"imdb\">tt9000011</uniqueid>",
            "its tmdb id",
        ),
    ] {
        let rig = movies(Some(&movie_with(id)));
        rig.answer("/3/find/tt9000011", &found);
        identify(&rig);
        let document = rig.read(FILM_NFO);
        assert!(
            document.contains(id) && document.contains(want),
            "{document}"
        );
        assert_eq!(item(&rig, FILM).reason, reason);
        assert!(
            rig.requests()
                .iter()
                .all(|request| !request.contains("/search/"))
        );
        rig.clock.pass(400 * DAY);
        assert_eq!(still_missing(&rig), 0);
        assert_eq!(
            rig.column("SELECT item FROM aliases WHERE alias = 'movie:imdb:tt9000011'"),
            ["movie:tmdb:1101"]
        );
    }
}

#[test]
fn a_series_with_two_ids_gets_the_third() {
    let rig = a_series(OF_SONARR);
    for id in ["113981", "tt0099864"] {
        rig.answer(&format!("/3/find/{id}"), &series_found(2103, "1990-03-02"));
    }
    rig.answer(
        "/3/tv/2103/external_ids",
        &json!({"imdb_id": "tt0099864", "tvdb_id": 113981}),
    );
    identify(&rig);
    let document = rig.read(SERIES_NFO);
    assert!(
        document.contains("<uniqueid type=\"tmdb\">2103</uniqueid>"),
        "{document}"
    );
    assert_eq!(
        item(&rig, SERIES).reason,
        "find by tvdb 113981 and imdb tt0099864"
    );
    assert_eq!(
        rig.requests(),
        [
            "/3/find/113981?external_source=tvdb_id",
            "/3/find/tt0099864?external_source=imdb_id",
            "/3/tv/2103/external_ids"
        ]
    );
}

#[test]
fn two_ids_that_name_two_titles_wait_for_a_person() {
    let rig = a_series(OF_SONARR);
    rig.answer("/3/find/113981", &series_found(19614, "1990-11-18"));
    rig.answer("/3/find/tt0099864", &series_found(5150, "2017-09-08"));
    identify(&rig);
    assert_eq!(rig.read(SERIES_NFO), OF_SONARR);
    assert_eq!(result_of(&rig, SERIES).as_deref(), Some(result::CANDIDATES));
    let candidates = item(&rig, SERIES).candidates.into_iter();
    let said = candidates.map(|one| {
        (
            one.id["tmdb"].clone(),
            one.year,
            one.receipt["find"].clone(),
        )
    });
    let want = [
        ("19614", 1990, "tvdb 113981"),
        ("5150", 2017, "imdb tt0099864"),
    ];
    assert_eq!(
        said.collect::<Vec<_>>(),
        want.map(|(id, year, find)| (id.to_owned(), year, find.to_owned()))
    );
}

#[test]
fn an_id_without_a_title_is_a_miss_and_no_search() {
    let rig = movies(Some(&movie_with(
        "<uniqueid type=\"imdb\">tt9000011</uniqueid>",
    )));
    rig.answer(
        "/3/find/tt9000011",
        &json!({"movie_results": [], "tv_results": []}),
    );
    identify(&rig);
    assert_eq!(result_of(&rig, FILM).as_deref(), Some(result::NOTHING));
    assert_eq!(rig.requests().len(), 1);
}

#[test]
fn a_request_that_failed_is_made_again_after_a_day() {
    let (imdb, tmdb) = (
        movie_with("<uniqueid type=\"imdb\">tt9000011</uniqueid>"),
        movie_with("<uniqueid type=\"tmdb\">1101</uniqueid>"),
    );
    for (document, refused, want) in [
        (Some(imdb.as_str()), "/3/find/tt9000011", result::ERROR),
        (
            Some(tmdb.as_str()),
            "/3/movie/1101/external_ids",
            result::ERROR,
        ),
        (None, "/3/movie/1101/external_ids", result::PARTIAL),
    ] {
        let rig = movies(document);
        rig.answer_with(refused, 401, b"no");
        identify(&rig);
        assert_eq!(result_of(&rig, FILM).as_deref(), Some(want));
        assert_eq!(still_missing(&rig), 0);
        rig.clock.pass(2 * DAY);
        assert_eq!(still_missing(&rig), 1);
    }
}

/// The ledger after the series was found.
fn found_before(tvdb: &str) -> String {
    format!(
        "items:\n  - path: .\n    id: {{imdb: tt0099864, tmdb: 19614, tvdb: {tvdb}}}\n    \
         reason: find by tvdb 113981 and imdb tt0099864\n"
    )
}

#[test]
fn the_ledger_gives_back_an_id_that_sonarr_dropped() {
    for (tvdb, restored) in [("113981", true), ("999999", false)] {
        let rig = a_series(OF_SONARR);
        rig.write(
            &format!("{SERIES}/.liken/identity.yaml"),
            &found_before(tvdb),
        );
        for id in ["113981", "tt0099864"] {
            rig.answer(
                &format!("/3/find/{id}"),
                &json!({"movie_results": [], "tv_results": []}),
            );
        }
        identify(&rig);
        let has_it = rig
            .read(SERIES_NFO)
            .contains("<uniqueid type=\"tmdb\">19614</uniqueid>");
        assert_eq!(
            (has_it, rig.requests().is_empty()),
            (restored, restored),
            "{tvdb}"
        );
    }
}

#[test]
fn the_ledger_gives_back_the_ids_of_a_file_without_facts() {
    let without_ids = "<tvshow>\n  <title>Pine Hollow</title>\n  <plot>A town.</plot>\n</tvshow>\n";
    for (document, restored) in [
        ("<tvshow>\n  <title>Pine Hollow</title>\n</tvshow>\n", true),
        (without_ids, false),
    ] {
        let rig = a_series(document);
        rig.write(
            &format!("{SERIES}/.liken/identity.yaml"),
            &found_before("113981"),
        );
        rig.answer("/3/search/tv", &json!({"results": []}));
        identify(&rig);
        assert_eq!(
            rig.read(SERIES_NFO).contains(">19614<"),
            restored,
            "{document}"
        );
        assert_eq!(rig.requests().is_empty(), restored, "{document}");
    }
}

#[test]
fn a_file_that_takes_no_id_is_an_error() {
    let rig = movies(Some("this is not xml <<<"));
    identify(&rig);
    assert_eq!(result_of(&rig, FILM).as_deref(), Some(result::ERROR));
    assert_eq!(rig.read(FILM_NFO), "this is not xml <<<");
}

#[test]
fn a_job_asks_only_about_its_folders() {
    let rig = movies(None).with("SCAN_PATHS", &format!("[\"{FILM}\"]"));
    rig.write("Another Film (1979)/another.mkv", "video");
    rig.walk();
    identify(&rig);
    let requests = rig.requests();
    assert!(
        !requests.is_empty() && requests.iter().all(|request| !request.contains("Another")),
        "{requests:?}"
    );
}
