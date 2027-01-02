//! Tests of the facts over a library.

use std::fs::{self, File};
use std::time::{Duration, SystemTime};

use serde_json::json;
use volume::names::Kind;

use super::RUNS;
use crate::facts::testing::Rig;

const FILM: &str = "Harbor Lights (1931)";
const DAY: Duration = Duration::from_secs(24 * 60 * 60);

fn with_sources(kind: Kind) -> Rig {
    Rig::new(kind)
        .with("LIBRARY_SOURCES", "tmdb,fanart")
        .with("TMDB_TOKEN", "k1")
        .with("FANART_TOKEN", "k2")
}

fn a_film() -> Rig {
    let rig = with_sources(Kind::Movies);
    rig.write(
        &format!("{FILM}/movie.nfo"),
        "<movie><title>Harbor Lights</title><year>1931</year><uniqueid type=\"tmdb\">1002</uniqueid></movie>",
    );
    rig.write(&format!("{FILM}/{FILM}.mkv"), "a film");
    rig.walk();
    rig.lines();
    answer_the_settings(&rig);
    rig
}

fn answer_the_settings(rig: &Rig) {
    let images = json!({"secure_base_url": "https://images.example.org/t/p/", "poster_sizes": ["w780"], "still_sizes": ["w300"]});
    rig.answer("/3/configuration", &json!({"images": images}));
}

fn image(path: &str) -> serde_json::Value {
    json!({"file_path": path, "iso_639_1": "en", "vote_average": 5})
}

#[test]
fn a_poster_has_the_bytes_of_the_provider() {
    let rig = a_film();
    rig.answer(
        "/3/movie/1002/images",
        &json!({"posters": [image("/p.jpg")]}),
    );
    rig.answer_with("/t/p/w780/p.jpg", 200, b"\xff\xd8 a picture");

    rig.run(RUNS, "poster").unwrap();

    assert_eq!(
        rig.requests(),
        [
            "/3/movie/1002/images",
            "/3/configuration",
            "/t/p/w780/p.jpg"
        ]
    );
    assert_eq!(
        fs::read(rig.root().join(FILM).join("poster.jpg")).unwrap(),
        b"\xff\xd8 a picture"
    );
    assert_eq!(rig.results("poster"), [format!("{FILM}/poster.jpg found")]);
    let ledger = volume::read_ledger(&rig.root().join(FILM), "poster").unwrap();
    assert!(ledger.item_at("poster.jpg").unwrap().provider.is("tmdb"));
    assert!(
        rig.lines()
            .last()
            .unwrap()
            .ends_with("wrote 1 of the 1 poster files the library had none of")
    );
}

#[test]
fn the_next_provider_answers_where_the_first_has_no_picture() {
    let rig = a_film();
    rig.answer_with("/3/movie/1002/images", 500, b"down");
    rig.answer("/v3/movies/1002", &json!({"movieposter": [{"url": "https://assets.example.org/a.jpg", "lang": "en", "likes": "1"}]}));
    rig.answer_with("/a.jpg", 200, b"a picture");

    rig.run(RUNS, "poster").unwrap();

    assert_eq!(rig.read(&format!("{FILM}/poster.jpg")), "a picture");
}

#[test]
fn a_picture_that_nobody_has_is_an_attempt_without_a_file() {
    let rig = a_film();
    rig.answer("/3/movie/1002/images", &json!({"posters": []}));
    rig.run(RUNS, "poster").unwrap();
    assert_eq!(
        rig.results("poster"),
        [format!("{FILM}/poster.jpg nothing")]
    );

    rig.clock.pass(31 * DAY);
    rig.answer_with("/3/movie/1002/images", 500, b"down");
    rig.run(RUNS, "poster").unwrap();
    assert_eq!(rig.results("poster"), [format!("{FILM}/poster.jpg error")]);
    assert!(!rig.has(&format!("{FILM}/poster.jpg")));
}

#[test]
fn a_picture_that_does_not_arrive_is_an_error() {
    let rig = a_film();
    rig.answer(
        "/3/movie/1002/images",
        &json!({"posters": [image("/p.jpg")]}),
    );
    rig.answer_with("/t/p/w780/p.jpg", 500, b"down");

    rig.run(RUNS, "poster").unwrap();

    assert_eq!(rig.results("poster"), [format!("{FILM}/poster.jpg error")]);
    assert!(!rig.has(&format!("{FILM}/poster.jpg")));
}

#[test]
fn a_picture_that_came_since_the_walk_stays_and_asks_nobody() {
    let rig = a_film();
    rig.write(&format!("{FILM}/poster.jpg"), "the picture of a person");

    rig.run(RUNS, "poster").unwrap();

    assert_eq!(rig.requests(), [""; 0]);
    assert_eq!(
        rig.read(&format!("{FILM}/poster.jpg")),
        "the picture of a person"
    );
    let ledger = volume::read_ledger(&rig.root().join(FILM), "poster").unwrap();
    assert!(
        ledger
            .item_at("poster.jpg")
            .unwrap()
            .provider
            .is("existing")
    );
}

#[test]
fn a_job_for_one_folder_leaves_the_others() {
    let rig = a_film().with("SCAN_PATH", "The Quarry (1932)");
    rig.write("The Quarry (1932)/The Quarry (1932).mkv", "another film");
    rig.lines();

    rig.run(RUNS, "poster").unwrap();

    assert_eq!(rig.requests(), [""; 0]);
    let line = "wrote 0 of the 0 poster files the library had none of, and left 1 outside this Job's folders";
    assert!(rig.lines().last().unwrap().ends_with(line));
}

#[test]
fn a_fact_that_no_source_serves_reads_no_gap() {
    let rig = a_film().with("LIBRARY_SOURCES", "tmdb");
    rig.run(RUNS, "clearart").unwrap();
    assert_eq!(rig.lines(), [""; 0]);
}

#[test]
fn a_container_without_a_provider_is_an_error() {
    let rig = Rig::new(Kind::Movies).with("LIBRARY_SOURCES", "tmdb");
    let error = rig.run(RUNS, "logo").unwrap_err();
    assert_eq!(
        error,
        "no provider key reached this container, and the logo fact cannot ask without one"
    );
}

const SERIES: &str = "The Long Ward";

/// A series with one episode in its second season.
fn a_series() -> Rig {
    let rig = with_sources(Kind::Series);
    rig.write(
        &format!("{SERIES}/tvshow.nfo"),
        "<tvshow><title>The Long Ward</title><uniqueid type=\"tmdb\">1003</uniqueid></tvshow>",
    );
    rig.write(&format!("{SERIES}/Season 2/Ward S02E03.mkv"), "an episode");
    rig.walk();
    answer_the_settings(&rig);
    for (path, still) in [
        ("/3/tv/1003/season/2", "/first.jpg"),
        ("/3/tv/2001/season/1", "/second.jpg"),
    ] {
        rig.answer(
            &format!("{path}/images"),
            &json!({"posters": [image(still)]}),
        );
        rig.answer(
            &format!("{path}/episode/3/images"),
            &json!({"stills": [image(still)]}),
        );
    }
    for (path, picture) in [("first", "the first show"), ("second", "the second show")] {
        rig.answer_with(&format!("/t/p/w780/{path}.jpg"), 200, picture.as_bytes());
        rig.answer_with(&format!("/t/p/w300/{path}.jpg"), 200, picture.as_bytes());
    }
    rig
}

fn name_another_show(rig: &Rig) {
    rig.write(
        &format!("{SERIES}/Season 2/season.nfo"),
        "<season><showid type=\"tmdb\" season=\"1\">2001</showid></season>",
    );
    rig.walk();
}

#[test]
fn a_season_has_its_poster_in_the_folder_of_the_series() {
    let rig = a_series();
    rig.run(RUNS, "season-poster").unwrap();
    assert_eq!(
        rig.read(&format!("{SERIES}/season02-poster.jpg")),
        "the first show"
    );
}

#[test]
fn a_still_has_the_name_of_its_video() {
    let rig = a_series();
    rig.run(RUNS, "episode-thumb").unwrap();
    assert_eq!(
        rig.read(&format!("{SERIES}/Season 2/Ward S02E03-thumb.jpg")),
        "the first show"
    );
}

#[test]
fn a_season_that_names_another_show_gets_the_pictures_of_that_one() {
    let rig = a_series();
    for fact in ["season-poster", "episode-thumb"] {
        rig.run(RUNS, fact).unwrap();
    }
    // The fact wrote them at the time of its clock.
    let poster = rig.root().join(SERIES).join("season02-poster.jpg");
    let still = rig
        .root()
        .join(SERIES)
        .join("Season 2/Ward S02E03-thumb.jpg");
    for path in [&poster, &still] {
        File::options()
            .write(true)
            .open(path)
            .unwrap()
            .set_modified(rig.clock.now())
            .unwrap();
    }

    rig.clock.pass(DAY);
    name_another_show(&rig);
    for fact in ["season-poster", "episode-thumb"] {
        rig.run(RUNS, fact).unwrap();
    }

    assert_eq!(fs::read_to_string(poster).unwrap(), "the second show");
    assert_eq!(fs::read_to_string(still).unwrap(), "the second show");
}

#[test]
fn a_picture_that_a_person_changed_stays_under_another_show() {
    let rig = a_series();
    rig.run(RUNS, "season-poster").unwrap();
    let poster = rig.write(
        &format!("{SERIES}/season02-poster.jpg"),
        "the picture of a person",
    );
    let later: SystemTime = rig.clock.now() + DAY;
    File::options()
        .write(true)
        .open(poster)
        .unwrap()
        .set_modified(later)
        .unwrap();

    rig.clock.pass(2 * DAY);
    name_another_show(&rig);
    rig.run(RUNS, "season-poster").unwrap();

    assert_eq!(
        rig.read(&format!("{SERIES}/season02-poster.jpg")),
        "the picture of a person"
    );
}
