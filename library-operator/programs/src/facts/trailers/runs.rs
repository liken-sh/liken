//! Tests of the two facts over a library.

use std::fs;
use std::path::Path;

use serde_json::json;
use volume::names::Kind;

use super::pull::Tools;
use super::{RUNS, pulled};
use crate::facts::Work;
use crate::facts::testing::Rig;

const SEARCH: &str = "/api/v1/search/videos";
const TITLE: &str = "Harbor Lights (1931)";

/// A library with one film, whose sources are TMDb and a PeerTube server.
fn a_film() -> Rig {
    let rig = Rig::new(Kind::Movies)
        .with("LIBRARY_SOURCES", "tmdb,peertube")
        .with("LIBRARY_LANGUAGES", "en")
        .with("TMDB_TOKEN", "a-key")
        .with("PEERTUBE_ENDPOINT", "https://videos.example.org");
    rig.write(
        &format!("{TITLE}/movie.nfo"),
        "<movie><title>Harbor Lights</title><year>1931</year><uniqueid type=\"tmdb\">1002</uniqueid></movie>",
    );
    rig.write(&format!("{TITLE}/{TITLE}.mkv"), "a film");
    rig.walk();
    rig
}

fn answer_the_search(rig: &Rig) {
    let video = json!({"uuid": "v1", "shortUUID": "s1", "name": "Harbor Lights (1931) Trailer [480p]", "publishedAt": "2020-05-06T00:00:00Z"});
    rig.answer(SEARCH, &json!({"data": [video]}));
}

fn answer_tmdb(rig: &Rig) {
    let video = json!({"name": "Teaser", "key": "k1", "site": "YouTube", "type": "Teaser", "official": true, "size": 720, "iso_639_1": "en"});
    rig.answer("/3/movie/1002/videos", &json!({"results": [video]}));
}

fn names(rig: &Rig) -> Vec<String> {
    rig.column("SELECT provider || ' ' || name || ' ' || score FROM trailers ORDER BY provider")
}

#[test]
fn a_title_has_the_trailers_of_every_provider() {
    let rig = a_film();
    answer_the_search(&rig);
    answer_tmdb(&rig);

    rig.run(RUNS, "trailer").unwrap();

    assert_eq!(
        names(&rig),
        [
            "peertube Harbor Lights (1931) Trailer [480p] 85",
            "tmdb Teaser 90"
        ]
    );
    assert_eq!(rig.results("trailer"), ["movie:tmdb:1002 found"]);
    assert!(
        rig.lines()
            .last()
            .unwrap()
            .ends_with("named the trailers of 1 of the 1 titles the gap held")
    );
    let ledger = volume::read_ledger(&rig.root().join(TITLE), "trailer").unwrap();
    assert_eq!(
        *ledger.attempt_at(".").unwrap().provider,
        ["tmdb", "peertube"]
    );
    rig.requests();
    rig.run(RUNS, "trailer").unwrap();
    assert_eq!(rig.requests(), [""; 0]);
}

#[test]
fn a_provider_that_is_down_leaves_the_others() {
    let rig = a_film();
    answer_the_search(&rig);

    rig.run(RUNS, "trailer").unwrap();

    assert_eq!(
        names(&rig),
        ["peertube Harbor Lights (1931) Trailer [480p] 85"]
    );
    assert_eq!(rig.results("trailer"), ["movie:tmdb:1002 found"]);
}

#[test]
fn an_error_keeps_the_list_and_an_empty_answer_does_not() {
    let rig = a_film();
    answer_tmdb(&rig);
    rig.run(RUNS, "trailer").unwrap();
    let year = std::time::Duration::from_secs(366 * 24 * 60 * 60);

    rig.clock.pass(year);
    rig.answer_with("/3/movie/1002/videos", 500, b"down");
    rig.answer_with(SEARCH, 500, b"down");
    rig.run(RUNS, "trailer").unwrap();
    assert_eq!(rig.results("trailer"), ["movie:tmdb:1002 error"]);
    assert_eq!(names(&rig), ["tmdb Teaser 90"]);

    rig.clock.pass(year);
    rig.answer(SEARCH, &json!({"data": []}));
    rig.answer("/3/movie/1002/videos", &json!({"results": []}));
    rig.run(RUNS, "trailer").unwrap();
    assert_eq!(rig.results("trailer"), ["movie:tmdb:1002 nothing"]);
    assert_eq!(
        volume::read_ledger(&rig.root().join(TITLE), "trailer")
            .unwrap()
            .trailers,
        []
    );
}

#[test]
fn a_container_without_a_provider_is_an_error() {
    let rig = Rig::new(Kind::Movies).with("LIBRARY_SOURCES", "tmdb");
    assert!(
        rig.run(RUNS, "trailer")
            .unwrap_err()
            .starts_with("no provider key reached this container")
    );
    assert!(
        rig.run(RUNS, "trailerfile")
            .unwrap_err()
            .ends_with("LIBRARY_SOURCES is \"tmdb\"")
    );
}

/// The steps of a pull without ffmpeg.
fn copied(_: &Work, from: &Path, to: &Path) -> Result<(), String> {
    fs::copy(from, to)
        .map(drop)
        .map_err(|error| error.to_string())
}

const GOOD: Tools = Tools {
    remux: copied,
    check: |_, _| Ok(()),
};

/// The same film, whose trailer is known, with a file of it on the server.
fn a_trailer() -> Rig {
    let rig = a_film();
    answer_the_search(&rig);
    rig.run(RUNS, "trailer").unwrap();
    let file = json!({"resolution": {"id": 480}, "size": 7, "fileDownloadUrl": "https://videos.example.org/v1-480.mp4"});
    rig.answer("/api/v1/videos/v1", &json!({"files": [file]}));
    rig.answer_with("/v1-480.mp4", 200, b"a video");
    rig.lines();
    rig.requests();
    rig
}

fn files_in_trailers(rig: &Rig) -> Vec<String> {
    let entries = fs::read_dir(rig.root().join(TITLE).join("trailers")).unwrap();
    entries
        .map(|entry| entry.unwrap().file_name().into_string().unwrap())
        .collect()
}

#[test]
fn a_trailer_is_pulled_beside_its_title() {
    let rig = a_trailer();

    pulled::run_with(&rig.work(), &GOOD).unwrap();

    assert_eq!(rig.requests(), ["/api/v1/videos/v1", "/v1-480.mp4"]);
    let path = format!("{TITLE}/trailers/Harbor Lights (1931) Trailer [480p].mp4");
    assert_eq!(rig.read(&path), "a video");
    assert_eq!(files_in_trailers(&rig).len(), 1);
    assert_eq!(rig.results("trailerfile"), ["movie:tmdb:1002 found"]);
    let entry = volume::read_ledger(&rig.root().join(TITLE), "trailerfile")
        .unwrap()
        .trailer_file
        .unwrap();
    assert_eq!(
        (&*entry.provider, &*entry.key, entry.height, entry.size),
        ("peertube", "v1", 480, 7)
    );
    assert_eq!(format!("{TITLE}/{}", entry.file), path);
    assert!(
        rig.lines()
            .last()
            .unwrap()
            .ends_with("pulled the trailer of 1 of the 1 titles the gap held")
    );
}

#[test]
fn a_trailer_that_somebody_deleted_is_pulled_again() {
    let rig = a_trailer();
    pulled::run_with(&rig.work(), &GOOD).unwrap();
    rig.walk_everything();
    rig.requests();
    pulled::run_with(&rig.work(), &GOOD).unwrap();
    assert_eq!(rig.requests(), [""; 0]);

    let path = format!("{TITLE}/trailers/Harbor Lights (1931) Trailer [480p].mp4");
    fs::remove_file(rig.root().join(&path)).unwrap();
    rig.walk_everything();
    pulled::run_with(&rig.work(), &GOOD).unwrap();

    assert_eq!(rig.read(&path), "a video");
}

#[test]
fn a_file_that_is_no_trailer_leaves_nothing() {
    for tools in [
        Tools {
            remux: |_, _, _| Err("ffmpeg: exit status 1: no".to_owned()),
            ..GOOD
        },
        Tools {
            check: |_, _| Err("the file holds no video stream".to_owned()),
            ..GOOD
        },
    ] {
        let rig = a_trailer();

        pulled::run_with(&rig.work(), &tools).unwrap();

        assert_eq!(files_in_trailers(&rig), [""; 0]);
        assert_eq!(rig.results("trailerfile"), ["movie:tmdb:1002 error"]);
    }
}

#[test]
fn a_trailer_without_a_file_to_take_leaves_nothing() {
    let nothing: &[u8] = br#"{"files": []}"#;
    for (status, body, result) in [(500, &b"down"[..], "error"), (200, nothing, "nothing")] {
        let rig = a_trailer();
        rig.answer_with("/api/v1/videos/v1", status, body);

        pulled::run_with(&rig.work(), &GOOD).unwrap();

        assert_eq!(rig.requests(), ["/api/v1/videos/v1"]);
        assert_eq!(
            rig.results("trailerfile"),
            [format!("movie:tmdb:1002 {result}")]
        );
    }
}

#[test]
fn a_trailer_on_another_site_asks_nobody() {
    let rig = a_film();
    answer_tmdb(&rig);
    rig.run(RUNS, "trailer").unwrap();
    rig.requests();

    pulled::run_with(&rig.work(), &GOOD).unwrap();

    assert_eq!(rig.requests(), [""; 0]);
    assert_eq!(rig.results("trailerfile"), [""; 0]);
}

#[test]
fn a_site_that_lost_the_file_is_an_error() {
    let rig = a_trailer();
    rig.answer_with("/v1-480.mp4", 410, b"gone");

    pulled::run_with(&rig.work(), &GOOD).unwrap();

    assert_eq!(files_in_trailers(&rig), [""; 0]);
    assert_eq!(rig.results("trailerfile"), ["movie:tmdb:1002 error"]);
}

#[test]
fn a_file_with_the_name_stays_as_it_is() {
    let rig = a_trailer();
    let path = format!("{TITLE}/trailers/Harbor Lights (1931) Trailer [480p].mp4");
    rig.write(&path, "the file of a person");

    pulled::run_with(&rig.work(), &GOOD).unwrap();

    assert_eq!(rig.read(&path), "the file of a person");
    assert_eq!(rig.requests(), ["/api/v1/videos/v1"]);
}
