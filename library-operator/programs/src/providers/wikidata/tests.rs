use serde_json::{Value, json};
use volume::names::Kind;

use super::*;
use crate::facts::testing::Rig;

fn asked(answer: &Value) -> (Rig, Wikidata) {
    let rig = Rig::new(Kind::Movies);
    rig.answer("/sparql", answer);
    let wikidata = Wikidata::new(&rig.work().access, &BLOCK.account());
    (rig, wikidata)
}

fn bindings(rows: &[Value]) -> Value {
    json!({"head": {"vars": []}, "results": {"bindings": rows}})
}

#[test]
fn one_request_has_every_class_and_no_title() {
    let class = |(id, _): &(&str, &str)| json!({"class": {"value": format!("http://www.wikidata.org/entity/{id}")}, "ids": {"value": "tt8000001 nm1  tt8000002"}});
    let (rig, wikidata) = asked(&bindings(&CLASSES.iter().map(class).collect::<Vec<_>>()));
    let members = wikidata.classes().unwrap();
    assert_eq!(members.len(), CLASSES.len());
    assert_eq!(members["Q496523"], ["tt8000001", "tt8000002"]);
    let requests = rig.requests();
    assert_eq!(requests.len(), 1);
    assert!(
        requests[0].starts_with("/sparql?format=json&query=SELECT"),
        "{requests:?}"
    );
}

#[test]
fn an_answer_without_most_classes_is_no_answer() {
    let (_rig, wikidata) = asked(&bindings(&[
        json!({"class": {"value": "Q1"}, "ids": {"value": "tt1"}}),
    ]));
    let error = wikidata.classes().unwrap_err().to_string();
    assert!(
        error.contains("the answer has members for 1 of 22 classes"),
        "{error}"
    );
}

#[test]
fn a_person_with_two_dates_has_the_later_one() {
    let row = |died: &str, scheme: &str, id: &str| json!({"died": {"value": died}, scheme: {"value": id}});
    let (rig, wikidata) = asked(&bindings(&[
        row("2026-11-20T00:00:00Z", "imdb", "nm1"),
        row("2026-11-22T00:00:00Z", "imdb", "nm1"),
        row("2026-11-21T00:00:00Z", "imdb", "nm1"),
        row("2026-11-21T00:00:00Z", "tmdb", "7"),
        row("t1234", "tmdb", "8"),
    ]));
    let dead = wikidata.dead("2026-11-01", "2026-12-02").unwrap();
    assert_eq!(dead["imdb"]["nm1"], "2026-11-22");
    assert_eq!(dead["tmdb"].keys().collect::<Vec<_>>(), ["7"]);
    let request = rig.requests().remove(0);
    assert!(
        request.contains("2026-11-01T00") && request.contains("2026-12-02T00"),
        "{request}"
    );
}

#[test]
fn an_answer_with_nobody_is_no_answer() {
    let (_rig, wikidata) = asked(&bindings(&[]));
    assert!(
        wikidata
            .dead("2026-11-01", "2026-12-02")
            .unwrap_err()
            .to_string()
            .contains("names nobody")
    );
}
