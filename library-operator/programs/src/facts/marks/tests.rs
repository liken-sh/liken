use serde_json::json;
use volume::{Kind, read_ledger};

use super::*;
use crate::catalog::table::Statement;
use crate::facts::testing::Rig;

const SEASON: &str = "A Show/Season 01";
const FIRST: &str = "A Show/Season 01/A Show - S01E01.mkv";
const SECOND: &str = "A Show/Season 01/A Show - S01E02.mkv";

/// A series with two episodes, on both providers.
fn series() -> Rig {
    let rig = Rig::new(Kind::Series).with("LIBRARY_SOURCES", "theintrodb,introdb");
    for path in [FIRST, SECOND] {
        rig.write(path, "an episode");
    }
    change(
        &rig,
        "INSERT INTO series (library, id, path) VALUES ('house/films', 'series:tvdb:7', 'A Show');
         INSERT INTO aliases (library, alias, item) VALUES
           ('house/films', 'series:tvdb:7', 'series:tvdb:7'), ('house/films', 'series:imdb:tt7', 'series:tvdb:7'),
           ('house/films', 'series:path:A Show', 'series:tvdb:7');
         INSERT INTO episodes (library, id, path, series, season, episode) VALUES
           ('house/films', 'e1', 'A Show/Season 01/A Show - S01E01.mkv', 'series:tvdb:7', 1, 1),
           ('house/films', 'e2', 'A Show/Season 01/A Show - S01E02.mkv', 'series:tvdb:7', 1, 2);
         INSERT INTO files (library, path, type, role, present, duration_ms) VALUES
           ('house/films', 'A Show/Season 01/A Show - S01E01.mkv', 'video', 'primary', 1, 3000000),
           ('house/films', 'A Show/Season 01/A Show - S01E02.mkv', 'video', 'primary', 1, 3000000);
         INSERT INTO file_items (library, path, item) VALUES
           ('house/films', 'A Show/Season 01/A Show - S01E01.mkv', 'e1'),
           ('house/films', 'A Show/Season 01/A Show - S01E02.mkv', 'e2')",
    );
    rig
}

fn change(rig: &Rig, statements: &str) {
    let statements: Vec<Statement> = statements
        .split(';')
        .map(|statement| Statement::new(statement.to_owned(), Vec::new()))
        .collect();
    rig.work().catalog.apply(&statements).unwrap();
}

/// The marks of the season's ledger, as `entry kind start end source`.
fn marks(rig: &Rig) -> Vec<String> {
    let edge = |edge: Option<i64>| edge.map_or("-".to_owned(), |edge| edge.to_string());
    let text = |mark: Mark| {
        format!(
            "{} {} {} {} {}",
            mark.path,
            mark.kind,
            edge(mark.start),
            edge(mark.end),
            mark.source
        )
    };
    read_ledger(&rig.root().join(SEASON), NAME)
        .unwrap()
        .marks
        .into_iter()
        .map(text)
        .collect()
}

fn attempts(rig: &Rig) -> Vec<(String, Vec<String>)> {
    let attempts = read_ledger(&rig.root().join(SEASON), NAME)
        .unwrap()
        .attempts;
    attempts
        .into_iter()
        .map(|attempt| (attempt.result, attempt.provider.0))
        .collect()
}

fn run(rig: &Rig) {
    rig.run(RUNS, NAME).unwrap();
}

#[test]
fn the_marks_of_both_providers_are_in_the_ledger() {
    let rig = series();
    rig.answer(
        "/v4/media?duration_ms=3000000&episode=1&season=1&tvdb_id=7",
        &json!({"intro": [{"start_ms": null, "end_ms": 9}, {"start_ms": 1, "end_ms": 8}], "credits": [{"start_ms": 5, "end_ms": null}], "recap": null}),
    );
    rig.answer(
        "/segments?episode=1&imdb_id=tt7&season=1",
        &json!({"outro": {"start_ms": 6, "end_ms": 7}, "post_credits": null}),
    );

    run(&rig);

    assert_eq!(
        marks(&rig),
        [
            "A Show - S01E01.mkv intro - 9 theintrodb",
            "A Show - S01E01.mkv intro 1 8 theintrodb",
            "A Show - S01E01.mkv credits 5 - theintrodb",
            "A Show - S01E01.mkv credits 6 7 introdb",
        ]
    );
    let both = vec!["theintrodb".to_owned(), "introdb".to_owned()];
    assert_eq!(
        attempts(&rig),
        [("found".to_owned(), both), ("nothing".to_owned(), vec![])]
    );
    assert_eq!(
        rig.requests(),
        [
            "/v4/media?duration_ms=3000000&episode=1&season=1&tvdb_id=7",
            "/segments?episode=1&imdb_id=tt7&season=1",
            "/v4/media?duration_ms=3000000&episode=2&season=1&tvdb_id=7",
            "/segments?episode=2&imdb_id=tt7&season=1",
        ]
    );
}

#[test]
fn a_season_with_another_show_is_asked_about_under_that_one() {
    let rig = series();
    rig.write(
        &format!("{SEASON}/season.nfo"),
        "<season><showid type=\"tvdb\" season=\"3\">88</showid></season>",
    );

    run(&rig);

    assert_eq!(
        rig.requests()[..2],
        [
            "/v4/media?duration_ms=3000000&episode=1&season=3&tvdb_id=88",
            "/segments?episode=1&imdb_id=tt7&season=1"
        ]
    );
    assert_eq!(
        read_ledger(&rig.root().join(SEASON), NAME)
            .unwrap()
            .attempts[0]
            .show,
        "tvdb:88:3"
    );
}

#[test]
fn a_movie_is_asked_about_by_its_id_alone() {
    let question = Question {
        is_movie: true,
        ids: [("tvdb", "5"), ("tmdb", "42"), ("imdb", "tt9")]
            .map(|(provider, id)| (provider.to_owned(), id.to_owned()))
            .into(),
        ..Question::default()
    };
    let rig = series();

    let mut providers = Providers::of(&rig.work()).unwrap();
    assert_eq!(providers.ask(&question).result(), "nothing");

    assert_eq!(
        rig.requests(),
        [
            "/v4/media?tmdb_id=42",
            "/segments?imdb_id=tt9&is_movie=true"
        ]
    );
}

#[test]
fn nobody_is_asked_about_a_file_with_two_episodes() {
    let rig = series();
    change(
        &rig,
        "UPDATE file_items SET path = 'A Show/Season 01/A Show - S01E01.mkv'",
    );

    run(&rig);

    assert_eq!(attempts(&rig), [("nothing".to_owned(), vec![])]);
    assert!(rig.requests().is_empty());
}

#[test]
fn a_provider_whose_allowance_is_used_up_is_not_asked_again() {
    let rig = series();
    rig.answer_with("/v4/media", 429, b"spent");

    run(&rig);

    let asked = rig.requests();
    assert!(
        !asked
            .iter()
            .any(|path| path.starts_with("/v4/media") && path.contains("episode=2")),
        "{asked:?}"
    );
    assert!(asked.contains(&"/segments?episode=2&imdb_id=tt7&season=1".to_owned()));
    assert_eq!(
        attempts(&rig),
        [
            ("partial".to_owned(), vec![]),
            ("partial".to_owned(), vec![])
        ]
    );

    let alone = series().with("LIBRARY_SOURCES", "theintrodb");
    alone.answer_with("/v4/media", 429, b"spent");
    run(&alone);
    assert_eq!(attempts(&alone), [("error".to_owned(), vec![])]);
    assert!(
        alone
            .lines()
            .iter()
            .any(|line| line.contains("1 files wait for a later run"))
    );
}

#[test]
fn a_container_without_a_provider_is_an_error() {
    let rig = Rig::new(Kind::Series).with("LIBRARY_SOURCES", "tmdb");

    assert!(
        rig.run(RUNS, NAME)
            .unwrap_err()
            .starts_with("no provider reached this container")
    );
}

/// What the probe writes about the first episode, as it is on the volume now. `replaced` is when it
/// took the place of another file.
fn probe(rig: &Rig, replaced: &str) {
    let found = std::fs::metadata(rig.root().join(FIRST)).unwrap();
    let probe = format!(
        "probes:\n  - {{path: A Show - S01E01.mkv, at: 2026-12-01T00:00:00Z, size: {}, modified: {}, duration: 3000, {replaced} \
         streams: [{{kind: video, codec: h264}}]}}\n",
        found.len(),
        std::os::unix::fs::MetadataExt::mtime(&found),
    );
    rig.write(&format!("{SEASON}/.liken/probe.yaml"), &probe);
}

fn rows(rig: &Rig) -> Vec<String> {
    rig.column("SELECT kind || ' ' || start_ms || ' ' || source FROM marks ORDER BY ordinal")
}

/// A player would skip to the credits of the cut that was there before.
#[test]
fn the_marks_of_an_episode_that_another_cut_replaced_go() {
    let rig = Rig::new(Kind::Series).with("LIBRARY_SOURCES", "theintrodb,introdb");
    rig.write(
        "A Show/tvshow.nfo",
        "<tvshow><title>A Show</title><uniqueid type=\"tvdb\">7</uniqueid><uniqueid type=\"imdb\">tt7</uniqueid></tvshow>",
    );
    rig.write(FIRST, "an episode");
    probe(&rig, "");
    rig.walk_everything();
    let intro = |end: i64| json!({"intro": [{"start_ms": 1, "end_ms": end}]});
    rig.answer("/v4/media", &intro(8));
    let credits = json!({"outro": {"start_ms": 6, "end_ms": 7}});
    rig.answer("/segments", &credits);
    run(&rig);
    let held = ["intro 1 theintrodb", "credits 6 introdb"];
    assert_eq!(rows(&rig), held);
    rig.walk_everything();
    assert_eq!(rows(&rig), held);

    rig.write(FIRST, "a longer cut of the episode");
    rig.walk_everything();
    assert_eq!(rows(&rig), [""; 0]);

    rig.clock
        .pass(std::time::Duration::from_secs(2 * 24 * 60 * 60));
    probe(&rig, "replaced: 2026-12-02T00:00:00Z,");
    rig.walk_everything();
    rig.answer("/v4/media", &intro(9));
    rig.answer_with("/segments", 503, b"busy");
    run(&rig);

    assert_eq!(marks(&rig), ["A Show - S01E01.mkv intro 1 9 theintrodb"]);
}

fn mark(path: &str, kind: &str, source: &str) -> Mark {
    Mark {
        path: path.to_owned(),
        kind: kind.to_owned(),
        source: source.to_owned(),
        ..Mark::default()
    }
}

#[test]
fn the_marks_of_a_provider_take_the_place_of_those_before() {
    let held = || {
        vec![
            mark("a", "intro", "introdb"),
            mark("a", "recap", "theintrodb"),
            mark("a", "credits", "introdb"),
            mark("b", "intro", "introdb"),
        ]
    };
    let after = |entry: &str, answered: &[&'static str], new: &[&str]| {
        let answers = Answers {
            marks: new.iter().map(|kind| mark("", kind, "introdb")).collect(),
            answered: answered.to_vec(),
            ..Answers::default()
        };
        let mut marks = held();
        replace(&mut marks, entry, &answers);
        marks
            .iter()
            .map(|mark| format!("{} {} {}", mark.path, mark.kind, mark.source))
            .collect::<Vec<_>>()
    };

    assert_eq!(
        after("a", &["introdb"], &["new"]),
        ["a new introdb", "a recap theintrodb", "b intro introdb"]
    );
    assert_eq!(
        after("a", &["introdb"], &[]),
        ["a recap theintrodb", "b intro introdb"]
    );
    assert_eq!(after("a", &[], &[]).len(), 4);
    assert_eq!(after("c", &["introdb"], &["new"])[4], "c new introdb");
}

#[test]
fn the_marks_of_an_earlier_file_or_another_show_go() {
    let mut ledger = Ledger::default();
    ledger.note_attempt(Attempt {
        path: "a".to_owned(),
        at: volume::Time::from_unix(100),
        ..Attempt::default()
    });

    assert!(!is_about_another(&ledger, "a", 0, ""));
    assert!(!is_about_another(&ledger, "a", 100, ""));
    assert!(is_about_another(&ledger, "a", 101, ""));
    assert!(is_about_another(&ledger, "a", 0, "tvdb:88:3"));
    assert!(!is_about_another(&ledger, "b", 0, "tvdb:88:3"));
}
