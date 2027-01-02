use std::time::Duration;

use serde_json::{Value, json};
use volume::names::Kind;

use super::*;
use crate::facts::testing::Rig;

const DAY: Duration = Duration::from_secs(24 * 60 * 60);
/// A little more than the time until a title is asked about again.
const WINDOW: Duration = Duration::from_secs(31 * 24 * 60 * 60);

const NFO: &str = "Winter Harbour (1931)/movie.nfo";
const LEDGER: &str = "Winter Harbour (1931)/.liken/keywords.yaml";
const TMDB_ID: &str = "  <uniqueid type=\"tmdb\">4242</uniqueid>\n";
const ANSWER: &str = "/3/movie/4242/keywords";

fn document(tags: &[&str]) -> String {
    let tags: String = tags
        .iter()
        .map(|tag| format!("  <tag>{tag}</tag>\n"))
        .collect();
    format!(
        "<movie>\n  <title>Winter Harbour</title>\n  <uniqueid type=\"imdb\">tt9000001</uniqueid>\n{TMDB_ID}{tags}</movie>\n"
    )
}

/// A library with one film that a person has tagged, and both sources.
fn rig(sources: &str) -> Rig {
    let rig = Rig::new(Kind::Movies)
        .with(SOURCES_VARIABLE, sources)
        .with("TMDB_TOKEN", "k");
    rig.write("Winter Harbour (1931)/Winter Harbour (1931).mkv", "video");
    rig.write(NFO, &document(&["Favorite"]));
    rig.walk();
    rig
}

fn gives(rig: &Rig, names: &[&str]) {
    let keywords: Vec<Value> = names.iter().map(|name| json!({"name": name})).collect();
    rig.answer(ANSWER, &json!({"keywords": keywords}));
}

/// Every class with one film, and ours among the first classes.
fn classes(ours: usize, classes: usize) -> Value {
    let row = |(at, (id, _)): (usize, &(&str, &str))| {
        let ours = if at < ours {
            " nm0000001 tt9000001"
        } else {
            ""
        };
        json!({
            "class": {"value": format!("http://www.wikidata.org/entity/{id}")},
            "ids": {"value": format!("tt80000{at:02}{ours}")},
        })
    };
    let rows: Vec<Value> = wikidata::CLASSES
        .iter()
        .enumerate()
        .take(classes)
        .map(row)
        .collect();
    json!({"results": {"bindings": rows}})
}

fn ask(rig: &Rig) {
    rig.run(RUNS, "keywords").unwrap();
}

fn tags(rig: &Rig) -> Vec<String> {
    nfo::tags(rig.read(NFO).as_bytes()).unwrap()
}

fn held(rig: &Rig) -> volume::Ledger {
    read_ledger(&rig.root().join("Winter Harbour (1931)"), "keywords").unwrap()
}

/// The names of the ledger, with the mark of each.
fn entries(rig: &Rig) -> Vec<String> {
    let entry = |keyword: Keyword| {
        let marks = [
            (keyword.existing, "existing"),
            (keyword.removed, "removed"),
            (keyword.pending, "pending"),
        ];
        let marks = marks.iter().filter(|(set, _)| *set).map(|(_, mark)| *mark);
        let words: Vec<&str> = [keyword.name.as_str()].into_iter().chain(marks).collect();
        format!("{}: {}", words.join(" "), keyword.provider.join(","))
    };
    held(rig).keywords.into_iter().map(entry).collect()
}

fn result_of(rig: &Rig) -> Option<String> {
    held(rig)
        .attempt_at(SELF)
        .map(|attempt| attempt.result.clone())
}

#[test]
fn the_keywords_are_those_of_every_source() {
    let rig = rig("tmdb,wikidata");
    gives(&rig, &["Neo-Noir", "favorite", "harbor"]);
    rig.answer("/sparql", &classes(1, wikidata::CLASSES.len()));
    ask(&rig);
    assert_eq!(
        tags(&rig),
        ["Favorite", "Neo-Noir", "harbor", "christmas film"]
    );
    assert_eq!(
        entries(&rig),
        [
            "Neo-Noir: tmdb",
            "favorite existing: tmdb",
            "harbor: tmdb",
            "christmas film: wikidata"
        ]
    );
    assert_eq!(result_of(&rig).as_deref(), Some(result::FOUND));
    let attempt = held(&rig).attempt_at(SELF).unwrap().provider.join(",");
    assert_eq!(attempt, "tmdb,wikidata");
    let themes = rig.column("SELECT theme FROM themes ORDER BY theme");
    assert!(themes.contains(&"christmas".to_owned()), "{themes:?}");
}

#[test]
fn a_source_that_fails_leaves_the_title_to_ask_again() {
    for (sources, tmdb, want, tags_after) in [
        (
            "tmdb,wikidata",
            200,
            Some(result::PARTIAL),
            vec!["Favorite", "harbor"],
        ),
        ("tmdb", 500, Some(result::ERROR), vec!["Favorite"]),
        ("wikidata", 200, None, vec!["Favorite"]),
    ] {
        let rig = rig(sources);
        gives(&rig, &["harbor"]);
        if tmdb != 200 {
            rig.answer_with(ANSWER, tmdb, b"down");
        }
        rig.answer_with("/sparql", 503, b"down");
        ask(&rig);
        assert_eq!(result_of(&rig).as_deref(), want, "{sources}");
        assert_eq!(tags(&rig), tags_after, "{sources}");
        rig.clock.pass(2 * DAY);
        assert_eq!(rig.work().gap(FACT).unwrap().len(), 1, "{sources}");
    }
}

#[test]
fn a_found_title_is_asked_about_again_after_a_month() {
    let rig = rig("tmdb");
    gives(&rig, &["harbor"]);
    ask(&rig);
    let written = rig.read(NFO);
    rig.clock.pass(29 * DAY);
    assert!(rig.work().gap(FACT).unwrap().is_empty());
    rig.clock.pass(2 * DAY);
    assert_eq!(rig.work().gap(FACT).unwrap().len(), 1);
    ask(&rig);
    assert_eq!(rig.read(NFO), written);
}

#[test]
fn a_container_without_a_source_fails() {
    for sources in ["", "omdb"] {
        let failure = rig(sources).run(RUNS, "keywords").unwrap_err();
        assert!(failure.contains("spec.sources"), "{failure}");
    }
}

#[test]
fn a_ledger_that_cannot_be_read_leaves_the_file() {
    let rig = rig("tmdb");
    gives(&rig, &["harbor"]);
    rig.write(LEDGER, "keywords: [oh: {: no\n");
    ask(&rig);
    let lines = rig.lines();
    assert!(
        lines
            .iter()
            .any(|line| line.contains("could not write the keywords of")),
        "{lines:?}"
    );
    assert_eq!(tags(&rig), ["Favorite"]);
}

#[test]
fn a_source_that_was_not_asked_keeps_its_tags() {
    let without_the_id = |rig: &Rig| {
        rig.write(NFO, &rig.read(NFO).replace(TMDB_ID, ""));
    };
    let nothing = |_: &Rig| {};
    type Change<'a> = &'a dyn Fn(&Rig);
    let cases: [(&str, Change); 2] = [("tmdb,wikidata", &without_the_id), ("wikidata", &nothing)];
    for (later, change) in cases {
        let rig = rig("tmdb,wikidata");
        gives(&rig, &["harbor", "heist"]);
        rig.answer("/sparql", &classes(1, wikidata::CLASSES.len()));
        ask(&rig);
        let before = entries(&rig);
        change(&rig);
        rig.clock.pass(WINDOW);
        let rig = rig.with(SOURCES_VARIABLE, later);
        ask(&rig);
        assert_eq!(
            tags(&rig),
            ["Favorite", "harbor", "heist", "christmas film"],
            "{later}"
        );
        assert_eq!(entries(&rig).len(), before.len(), "{later}");
    }
}

#[test]
fn a_title_without_an_id_of_a_source_is_a_miss() {
    let rig = rig("tmdb,wikidata");
    rig.write(
        NFO,
        "<movie><title>Winter Harbour</title><uniqueid type=\"tvdb\">7</uniqueid></movie>",
    );
    ask(&rig);
    assert_eq!(result_of(&rig).as_deref(), Some(result::NOTHING));
    assert!(rig.requests().is_empty());
}

#[test]
fn a_file_that_takes_no_edit_asks_no_source() {
    for content in ["", "<movie><title>Winter Harbour</movie>"] {
        let rig = rig("tmdb");
        rig.write(NFO, content);
        ask(&rig);
        assert!(rig.requests().is_empty());
        assert_eq!(result_of(&rig).as_deref(), Some(result::ERROR));
        assert_eq!(rig.read(NFO), content);
    }
}

/// The ledger names a tag before the file has it, so a run that ended between the two writes is
/// finished by the next one.
#[test]
fn a_run_that_ended_between_its_writes_is_finished_by_the_next() {
    let ledger = "keywords:\n- name: harbor\n  provider: tmdb\n- name: heist\n  provider: tmdb\n  pending: true\n";
    for tags_then in [&["harbor"][..], &["harbor", "heist"]] {
        let rig = rig("tmdb");
        gives(&rig, &["harbor", "heist"]);
        rig.write(NFO, &document(tags_then));
        rig.write(LEDGER, ledger);
        ask(&rig);
        assert_eq!(tags(&rig), ["harbor", "heist"]);
        assert_eq!(entries(&rig), ["harbor: tmdb", "heist: tmdb"]);
    }
}

#[test]
fn a_tag_that_a_person_took_out_stays_out() {
    let rig = rig("tmdb");
    gives(&rig, &["heist", "harbor"]);
    ask(&rig);
    rig.write(NFO, &rig.read(NFO).replace("  <tag>heist</tag>\n", ""));
    for names in [&["heist", "harbor"][..], &["harbor"], &["heist", "harbor"]] {
        rig.clock.pass(WINDOW);
        gives(&rig, names);
        ask(&rig);
    }
    assert_eq!(tags(&rig), ["Favorite", "harbor"]);
}

#[test]
fn a_keyword_that_xml_cannot_hold_is_written_once() {
    let rig = rig("tmdb");
    gives(&rig, &["small\u{1} \n town"]);
    for _ in 0..3 {
        ask(&rig);
        rig.clock.pass(WINDOW);
    }
    assert_eq!(tags(&rig), ["Favorite", "small town"]);
}

// --- The classes of Wikidata.

fn with_cache() -> Rig {
    let rig = rig("wikidata");
    let cache = rig.beside("cache").to_str().unwrap().to_owned();
    rig.answer("/sparql", &classes(1, wikidata::CLASSES.len()));
    rig.with("WIKIDATA_CACHE", &cache)
}

/// The tags of a film in a container of its own.
fn tags_of(rig: &Rig, imdb: &str) -> Result<Vec<String>, String> {
    let work = rig.work();
    let account = work
        .accounts(&["wikidata".to_owned()], &[&wikidata::BLOCK])
        .remove(0);
    Classes::new(&work, &account).tags_of(&work, imdb)
}

#[test]
fn a_copy_of_the_classes_answers_for_a_week() {
    let all = wikidata::CLASSES.len();
    for (days, answer, requests, line) in [
        (1, Some(classes(1, all)), 1, ""),
        (8, Some(classes(1, all)), 2, ""),
        (8, None, 2, "so this run uses the copy of 2026-12-01"),
        (
            8,
            Some(classes(1, 3)),
            2,
            "the answer has members for 3 of 22 classes",
        ),
        (8, Some(classes(1, all / 2)), 2, "has no member for"),
    ] {
        let rig = with_cache();
        assert_eq!(tags_of(&rig, "tt9000001").unwrap(), ["christmas film"]);
        rig.clock.pass(days * DAY);
        match &answer {
            Some(answer) => rig.answer("/sparql", answer),
            None => rig.answer_with("/sparql", 502, b"down"),
        }
        let last = format!("tt80000{:02}", all - 1);
        assert_eq!(tags_of(&rig, "tt9000001").unwrap(), ["christmas film"]);
        let lines = rig.lines().join("\n");
        assert!(lines.contains(line), "{lines}");
        assert_eq!(tags_of(&rig, &last).unwrap(), ["swashbuckler film"]);
        let asked = rig.requests();
        let again = usize::from(line.contains("copy of") || line.contains("the answer has"));
        assert_eq!(asked.len(), requests + again, "{line}");
        assert!(
            asked.iter().all(|request| !request.contains("tt9")),
            "{asked:?}"
        );
    }
}

#[test]
fn a_copy_from_the_future_is_old() {
    let rig = with_cache();
    tags_of(&rig, "tt9000001").unwrap();
    let copy = rig.beside("cache").join("classes.json");
    let later = std::fs::read_to_string(&copy)
        .unwrap()
        .replace("\"asked\":\"2026-", "\"asked\":\"2036-");
    std::fs::write(&copy, later).unwrap();
    tags_of(&rig, "tt9000001").unwrap();
    assert_eq!(rig.requests().len(), 2);
}

#[test]
fn a_service_that_is_down_is_asked_once() {
    let rig = rig("wikidata");
    rig.answer_with("/sparql", 503, b"down");
    let work = rig.work();
    rig.run_with(&work, RUNS, "keywords").unwrap();
    rig.run_with(&work, RUNS, "keywords").unwrap();
    assert_eq!(rig.requests().len(), 1);
    let lines = rig.lines();
    let said = lines
        .iter()
        .filter(|line| line.contains("could not read the classes of Wikidata"));
    assert_eq!(said.count(), 1, "{lines:?}");
}

#[test]
fn a_cache_that_takes_no_write_is_logged() {
    let rig = rig("wikidata").with("WIKIDATA_CACHE", "/does/not/exist");
    rig.answer("/sparql", &classes(1, wikidata::CLASSES.len()));
    assert_eq!(tags_of(&rig, "tt9000001").unwrap(), ["christmas film"]);
    let lines = rig.lines().join("\n");
    assert!(
        lines.contains("could not keep a copy of the classes of Wikidata"),
        "{lines}"
    );
}

/// A person picks keywords from the classes that the guide lists, because no other place names them.
#[test]
fn the_guide_lists_each_class() {
    let guide = include_str!("../../../../docs/content/docs/guides/seasons-and-subgenres.md");
    let page = guide.split_whitespace().collect::<Vec<_>>().join(" ");
    let count = format!(
        "It asks for these {} and no others",
        wikidata::CLASSES.len()
    );
    assert!(page.contains(&count), "the guide does not say: {count}");
    let missing: Vec<&str> = wikidata::CLASSES
        .iter()
        .map(|(_, tag)| *tag)
        .filter(|tag| !page.contains(&format!("`{tag}`")))
        .collect();
    assert!(missing.is_empty(), "not in the guide: {missing:?}");
}

/// Two classes belong to a season, and each other one puts its titles in a strip of the example.
#[test]
fn the_example_has_a_strip_for_each_class() {
    let keywords: Vec<&str> = include_str!("../../../../examples/subgenres.yaml")
        .lines()
        .filter_map(|line| line.trim().strip_prefix("keywords: [")?.strip_suffix(']'))
        .flat_map(|list| list.split(','))
        .map(str::trim)
        .collect();
    let missing: Vec<&str> = wikidata::CLASSES
        .iter()
        .map(|(_, tag)| *tag)
        .filter(|tag| !keywords.contains(tag))
        .collect();
    assert_eq!(missing, ["christmas film", "halloween film"]);
}
