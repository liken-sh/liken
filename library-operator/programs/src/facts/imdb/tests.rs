use std::io::Write;

use serde_json::json;
use volume::names::Kind;

use super::super::nfo;
use super::*;
use crate::cells;
use crate::facts::testing::Rig;
use crate::providers::imdb::{
    NAME_BASICS, TITLE_AKAS, TITLE_EPISODE, TITLE_PRINCIPALS, TITLE_RATINGS,
};

fn packed(rows: &[&str]) -> Vec<u8> {
    let mut file = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::default());
    for row in ["the heading"].iter().chain(rows) {
        writeln!(file, "{}", row.replace(' ', "\t").replace('_', " ")).unwrap();
    }
    file.finish().unwrap()
}

/// Gives the rig a dataset. The cells have a space between them, and `_` is a space.
fn publish(rig: &Rig, file: &str, rows: &[&str]) {
    rig.answer_with(&format!("/{file}.tsv.gz"), 200, &packed(rows));
}

fn rig(kind: Kind) -> Rig {
    Rig::new(kind)
        .with("LIBRARY_SOURCES", "imdb")
        .with("IMDB_ENDPOINT", "http://imdb.test")
        .with("IMDB_RATINGS_MODIFIED", "2026-11-30T00:00:00Z")
}

fn movie(rig: &Rig, title: &str, number: u32) {
    rig.write(
        &format!("{title} (1931)/movie.nfo"),
        &format!(
            "<movie>\n  <title>{title}</title>\n  <year>1931</year>\n  <uniqueid type=\"tmdb\">{number}</uniqueid>\n  \
             <uniqueid type=\"imdb\">tt{number}</uniqueid>\n</movie>\n"
        ),
    );
    rig.write(&format!("{title} (1931)/{title} (1931).mkv"), "");
}

fn episode(rig: &Rig, number: u32, imdb: &str) {
    rig.write(
        &format!("Long Survey/Season 01/Long Survey S01E0{number}.mkv"),
        "",
    );
    rig.write(
        &format!("Long Survey/Season 01/Long Survey S01E0{number}.nfo"),
        &format!(
            "<episodedetails>\n  <title>Part {number}</title>\n  <season>1</season>\n  \
                  <episode>{number}</episode>{imdb}\n</episodedetails>\n"
        ),
    );
}

#[test]
fn the_gap_has_the_episodes_where_a_dataset_rates_them() {
    let now = days::time_of("2026-12-01T12:00:00Z").unwrap();
    let scope = |modified: Option<&str>| {
        let environment = match modified {
            Some(modified) => Environment::from([(RATINGS_MODIFIED_VARIABLE, modified)]),
            None => Environment::from([("OTHER", "")]),
        };
        gap_scope(&environment, now)
    };
    assert_eq!(scope(None), cells![0, false]);
    let now = days::seconds(now);
    for (modified, reopen) in [
        ("", now),
        ("yesterday", now),
        ("2026-11-30T12:00:00Z", now - 86_400),
    ] {
        assert_eq!(scope(Some(modified)), cells![reopen, true]);
    }
}

/// Another provider answers the rating of this Library, and it has none for an episode.
#[test]
fn without_a_dataset_no_episode_is_in_the_gap() {
    let rig = Rig::new(Kind::Series);
    rig.write("Long Survey/tvshow.nfo", "<tvshow>\n  <title>Long Survey</title>\n  <uniqueid type=\"tvdb\">5</uniqueid>\n</tvshow>\n");
    episode(&rig, 1, "\n  <uniqueid type=\"imdb\">tt51</uniqueid>");
    rig.walk();
    assert_eq!(rig.work().gap(Fact::RatingImdb).unwrap(), ["series:tvdb:5"]);
}

#[test]
fn a_title_and_its_episodes_get_their_ratings_from_one_read() {
    let rig = rig(Kind::Series);
    rig.write(
        "Long Survey/tvshow.nfo",
        "<tvshow>\n  <title>Long Survey</title>\n  <uniqueid type=\"tvdb\">5</uniqueid>\n  \
         <uniqueid type=\"imdb\">tt5</uniqueid>\n</tvshow>\n",
    );
    episode(&rig, 1, "");
    episode(&rig, 2, "\n  <uniqueid type=\"imdb\">tt52</uniqueid>");
    episode(&rig, 3, "");
    rig.walk();
    publish(
        &rig,
        TITLE_EPISODE,
        &["tt51 tt5 1 1", "tt99 tt5 2 1", "tt98 tt6 1 3"],
    );
    publish(
        &rig,
        TITLE_RATINGS,
        &["tt4 1.0 9", "tt5 8.1 1200", "tt51 7.3 40", "tt52 6.0 \\N"],
    );
    let work = rig.work();
    start_reads(&work, &[Fact::RatingImdb]);
    rig.run_with(&work, nfo::RUNS, "rating.imdb").unwrap();
    assert_eq!(
        rig.requests(),
        ["/title.episode.tsv.gz", "/title.ratings.tsv.gz"]
    );
    assert!(
        rig.read("Long Survey/tvshow.nfo")
            .contains("<value>8.1</value>")
    );
    for (number, rating) in [(1, Some("7.3")), (2, Some("6")), (3, None)] {
        let file = rig.read(&format!(
            "Long Survey/Season 01/Long Survey S01E0{number}.nfo"
        ));
        match rating {
            Some(rating) => assert!(file.contains(&format!("<value>{rating}")), "{file}"),
            None => assert!(!file.contains("rating"), "{file}"),
        }
    }
    let lines = rig.lines();
    assert!(
        lines
            .iter()
            .any(|line| line.contains("and found the IMDb id of 1 episodes")),
        "{lines:?}"
    );
    assert!(
        lines
            .iter()
            .any(|line| line.contains("and kept 3 of the 3 ratings the gap asks for")),
        "{lines:?}"
    );
    // The next container has the id of the first episode from its ledger.
    rig.clock.pass(Duration::from_secs(60 * 60));
    let work = rig.work();
    start_reads(&work, &[Fact::RatingImdb]);
    rig.run_with(&work, nfo::RUNS, "rating.imdb").unwrap();
    assert_eq!(rig.requests(), Vec::<String>::new());
}

#[test]
fn a_title_that_comes_later_is_read_by_itself() {
    let rig = rig(Kind::Movies);
    movie(&rig, "Harbor Lights", 11);
    rig.walk();
    publish(&rig, TITLE_RATINGS, &["tt11 7.0 10", "tt12 5.5 10"]);
    let work = rig.work();
    start_reads(&work, &[Fact::RatingImdb]);
    rig.run_with(&work, nfo::RUNS, "rating.imdb").unwrap();
    movie(&rig, "Winter Harbour", 12);
    rig.walk();
    rig.run_with(&work, nfo::RUNS, "rating.imdb").unwrap();
    assert!(
        rig.read("Winter Harbour (1931)/movie.nfo")
            .contains("<value>5.5</value>")
    );
    assert_eq!(
        rig.requests(),
        ["/title.ratings.tsv.gz", "/title.ratings.tsv.gz"]
    );
    assert_eq!(
        rig.results("rating.imdb"),
        ["movie:tmdb:11 found", "movie:tmdb:12 found"]
    );
}

#[test]
fn a_read_that_fails_leaves_the_gap() {
    let rig = rig(Kind::Movies);
    movie(&rig, "Harbor Lights", 11);
    rig.walk();
    rig.answer_with("/title.ratings.tsv.gz", 503, b"");
    let work = rig.work();
    start_reads(&work, &[Fact::RatingImdb]);
    rig.run_with(&work, nfo::RUNS, "rating.imdb").unwrap();
    rig.run_with(&work, nfo::RUNS, "rating.imdb").unwrap();
    assert_eq!(rig.requests(), ["/title.ratings.tsv.gz"]);
    assert_eq!(rig.results("rating.imdb"), Vec::<String>::new());
    let lines = rig.lines();
    assert!(lines.iter().any(|line| line.contains(
        "could not read the IMDb datasets, so this run leaves the rating.imdb gap: reading title.ratings: \
         IMDb answered 503 for title.ratings"
    )));
    assert!(
        lines
            .iter()
            .any(|line| line.contains("left the rating.imdb of 1 titles for the next run"))
    );
}

#[test]
fn the_credits_name_everybody_from_an_entry_or_a_second_file() {
    let rig = rig(Kind::Movies);
    movie(&rig, "Harbor Lights", 11);
    rig.walk();
    publish(
        &rig,
        TITLE_PRINCIPALS,
        &[
            "tt11 2 nm2 actress \\N [\"Keeper\",\"Pilot\"]",
            "tt11 1 nm1 director \\N \\N",
            "tt11 3 nm3 producer \\N \\N",
            "tt12 1 nm1 actor \\N \\N",
        ],
    );
    publish(
        &rig,
        NAME_BASICS,
        &["nm1 Ilse_Marr", "nm2 Nora_Vance", "nm3 Tom_Reeve"],
    );
    let work = rig.work();
    start_reads(&work, &[Fact::Credits]);
    rig.run_with(&work, nfo::RUNS, "credits").unwrap();
    assert_eq!(
        rig.requests(),
        ["/title.principals.tsv.gz", "/name.basics.tsv.gz"]
    );
    let file = rig.read("Harbor Lights (1931)/movie.nfo");
    assert!(file.contains("<director>Ilse Marr</director>"), "{file}");
    assert!(file.contains("<role>Keeper / Pilot</role>"), "{file}");
    assert!(!file.contains("Tom Reeve"), "{file}");
    // Both people have an entry now.
    movie(&rig, "Winter Harbour", 12);
    rig.walk();
    rig.run_with(&work, nfo::RUNS, "credits").unwrap();
    assert_eq!(rig.requests(), ["/title.principals.tsv.gz"]);
    assert!(
        rig.read("Winter Harbour (1931)/movie.nfo")
            .contains("<name>Ilse Marr</name>")
    );
}

#[test]
fn a_title_gets_its_other_names() {
    let rig = rig(Kind::Movies);
    movie(&rig, "Harbor Lights", 11);
    movie(&rig, "Winter Harbour", 12);
    rig.walk();
    publish(
        &rig,
        TITLE_AKAS,
        &[
            "tt11 1 Hafenlichter DE de \\N \\N 0",
            "tt11 2 Lights_of_the_Harbor US \\N \\N \\N 0",
            "tt11 3 Harbor_Lights \\N \\N \\N \\N 1",
        ],
    );
    rig.run(RUNS, "alternate-titles").unwrap();
    assert_eq!(
        rig.results("alternate-titles"),
        ["movie:tmdb:11 found", "movie:tmdb:12 nothing"]
    );
    let ledger =
        volume::read_ledger(&rig.root().join("Harbor Lights (1931)"), "alternate-titles").unwrap();
    let names: Vec<_> = ledger
        .alternate_titles
        .iter()
        .map(|name| name.title.as_str())
        .collect();
    assert_eq!(names, ["Lights of the Harbor"]);
    let lines = rig.lines();
    assert!(
        lines
            .last()
            .unwrap()
            .ends_with("wrote the alternate-titles of 1 of the 2 titles that lacked them")
    );
}

#[test]
fn names_that_cannot_be_read_end_the_fact_for_the_container() {
    let rig = rig(Kind::Movies);
    movie(&rig, "Harbor Lights", 11);
    rig.walk();
    rig.answer("/title.akas.tsv.gz", &json!("not a file"));
    let work = rig.work();
    rig.run_with(&work, RUNS, "alternate-titles").unwrap();
    rig.run_with(&work, RUNS, "alternate-titles").unwrap();
    assert_eq!(rig.requests(), ["/title.akas.tsv.gz"]);
    assert_eq!(rig.results("alternate-titles"), Vec::<String>::new());
}
