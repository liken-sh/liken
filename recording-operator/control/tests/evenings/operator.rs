//! The tests of the operator send what control writes in five evenings
//! (../testdata/evenings, evenings_test.go). The same five are among the evenings of this
//! crate, so neither side can change alone.

use std::fs::read_dir;

use serde_json::{Value, from_str};
use studio_control::time::{Span, Time};

use crate::tape::{self, Event};

/// `after` counts from here.
const BEGIN: &str = "2026-12-22T00:15:02Z";

/// Puts the words of the operator's file into a body: the name of an object for its uid, and
/// one word for each version.
fn in_words(body: &str, events: &[Event]) -> Value {
    let mut body = body.to_owned();
    for event in events.iter().filter(|event| event.kind == "object") {
        let meta = &event.object["metadata"];
        let (uid, name) = (
            meta["uid"].as_str().unwrap(),
            meta["name"].as_str().unwrap(),
        );
        body = body.replace(
            &format!("\"{uid}\""),
            &format!("\"<uid of {}/{name}>\"", event.resource),
        );
    }
    let mut body: Value = from_str(&body).unwrap();
    if let Some(version) = body.pointer_mut("/metadata/resourceVersion") {
        *version = "<now>".into();
    }
    without_ids(&mut body);
    body
}

/// The IDs of commands are random.
fn without_ids(value: &mut Value) {
    match value {
        Value::Object(fields) => {
            for (name, value) in fields {
                match value {
                    Value::String(id) if name == "id" && id.len() == 26 => *id = "ID".into(),
                    _ => without_ids(value),
                }
            }
        }
        Value::Array(values) => values.iter_mut().for_each(without_ids),
        _ => {}
    }
}

#[test]
fn the_operator_is_tested_with_what_control_writes() {
    let begin = Time::from(BEGIN.parse::<jiff::Timestamp>().unwrap());
    let evenings = super::evenings();
    let mut count = 0;
    for file in read_dir("../testdata/evenings").unwrap() {
        let path = file.unwrap().path();
        let name = path.file_stem().unwrap().to_string_lossy();
        let ours = format!("TestRecordEvenings__{name}-1");
        let (_, lines) = evenings.iter().find(|(each, _)| *each == ours).unwrap();
        let events = tape::read(lines);
        let writes = events.iter().filter(|event| event.kind == "write");
        let ours: Vec<Value> = writes
            .map(|event| {
                let after = Time::from_nanoseconds(event.at) - begin;
                let to = match &*event.query {
                    "" => event.path.clone(),
                    query => format!("{}?{query}", event.path),
                };
                serde_json::json!({
                    "after": after.as_nanoseconds(), "method": event.method, "to": to,
                    "body": in_words(&event.body, &events),
                })
            })
            .collect();
        let theirs = std::fs::read_to_string(&path).unwrap();
        let theirs: Vec<Value> = theirs
            .lines()
            .map(|line| {
                let mut line: Value = from_str(line).unwrap();
                let after = Span::read(line["after"].as_str().unwrap()).unwrap();
                line["after"] = after.as_nanoseconds().into();
                without_ids(&mut line);
                line
            })
            .collect();
        assert_eq!(ours, theirs, "{name}");
        count += 1;
    }
    assert_eq!(count, 5);
}
