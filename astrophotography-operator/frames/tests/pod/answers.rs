//! Sends each request of `testdata/answers.json` to a pod, and compares the
//! question to plate-solver, the answer, the log, and the files that are left.
//! The tests of the operator read the same files.

use std::path::Path;

use crate::{PlateSolver, Pod, matches, message};
use serde_json::{Value, json};

/// A number of JSON has one form here, because 2 and 2.0 are the same.
fn plain(value: &Value) -> Value {
    match value {
        Value::Number(number) => json!(number.as_f64().unwrap()),
        Value::Array(values) => values.iter().map(plain).collect(),
        Value::Object(fields) => {
            let fields = fields
                .iter()
                .map(|(name, field)| (name.clone(), plain(field)));
            Value::Object(fields.collect())
        }
        other => other.clone(),
    }
}

fn body(of: &Value) -> String {
    match (&of["json"], &of["text"], &of["spaces"]) {
        (Value::Null, Value::String(text), _) => text.clone(),
        (Value::Null, _, Value::Number(count)) => " ".repeat(count.as_u64().unwrap() as usize),
        (Value::Null, _, _) => String::new(),
        (json, _, _) => json.to_string(),
    }
}

fn text<'a>(of: &'a Value, field: &str) -> &'a str {
    of[field].as_str().unwrap()
}

fn plate_solver(case: &Value) -> PlateSolver {
    let given = &case["plateSolver"];
    if given.is_null() {
        return PlateSolver::Away;
    }
    let status = format!("HTTP/1.1 {} Status", given["status"]);
    PlateSolver::Responds(message(&status, &body(given)))
}

fn files(directory: &Path, path: &str, found: &mut Vec<String>) {
    for entry in std::fs::read_dir(directory).unwrap() {
        let entry = entry.unwrap();
        let below = format!("{path}{}", entry.file_name().to_str().unwrap());
        match entry.file_type().unwrap().is_dir() {
            true => files(&entry.path(), &format!("{below}/"), found),
            false => found.push(below),
        }
    }
}

async fn check(mut pod: Pod, case: &Value) {
    let name = text(case, "name");
    let outbox = pod.directory().join("outbox");
    for file in case["files"].as_array().into_iter().flatten() {
        match file.as_str().unwrap() {
            "none" => std::fs::remove_dir(&outbox).unwrap(),
            path => pod.write(path),
        }
    }
    let request = &case["request"];
    let first = format!(
        "{} {} HTTP/1.1",
        text(request, "method"),
        text(request, "path")
    );
    let answer = pod.ask(&message(&first, &body(request))).await;

    let question = pod.question();
    let question = question.map(|asked| {
        let mut words = asked.first.split(' ');
        let (method, path) = (words.next(), words.next());
        plain(&json!({"method": method, "path": path, "json": asked.json()}))
    });
    let mut want = case.get("question").map(plain);
    if let Some(want) = want.as_mut().and_then(Value::as_object_mut) {
        want.entry("json").or_insert(Value::Null);
    }
    assert_eq!(question, want, "the question of {name}");

    let want = &case["answer"];
    let status = answer.first.split(' ').nth(1).unwrap();
    assert_eq!(status, want["status"].to_string(), "{name}: {answer:?}");
    let kind = answer.headers.get("content-type").map(String::as_str);
    assert_eq!(kind, want["type"].as_str(), "{name}");
    let refused = kind.is_some_and(|kind| kind.starts_with("text/plain"));
    let nosniff = answer.headers.contains_key("x-content-type-options");
    assert_eq!(nosniff, refused, "{name}");
    assert!(answer.body.is_empty() || answer.body.ends_with('\n'));
    if !want["json"].is_null() {
        let mut got = answer.json();
        if let Some(free) = got.get_mut("freeBytes") {
            assert!(free.as_i64().unwrap() > 0, "{name}");
            *free = json!(1);
        }
        assert_eq!(plain(&got), plain(&want["json"]), "{name}");
    }
    if let Some(text) = want["text"].as_str() {
        assert_eq!(answer.body, text, "{name}");
    }
    if let Some(starts) = want["textStarts"].as_str() {
        let starts = starts.replace("DIR", pod.directory().to_str().unwrap());
        assert!(answer.body.starts_with(&starts), "{name}: {}", answer.body);
    }

    let log = pod.log();
    let line = case["log"].as_str().or(case["logStarts"].as_str());
    assert_eq!(log.len(), line.iter().count(), "{name}: {log:?}");
    if let Some(line) = line {
        let whole = case["log"].is_string();
        assert!(
            matches(&log[0], line, whole),
            "{name}: {log:?}, want {line}"
        );
    }

    if let Some(left) = case["left"].as_array() {
        let mut found = Vec::new();
        files(&outbox, "", &mut found);
        found.sort();
        let mut left: Vec<_> = left.iter().map(|path| path.as_str().unwrap()).collect();
        left.sort_unstable();
        assert_eq!(found, left, "the files after {name}");
    }
}

#[tokio::test]
async fn a_solver_pod_gives_the_recorded_answers() {
    let cases = include_str!("../../../solver/testdata/answers.json");
    for case in serde_json::from_str::<Vec<Value>>(cases).unwrap() {
        check(Pod::solver(plate_solver(&case)).await, &case).await;
    }
}

#[tokio::test]
async fn an_outbox_pod_gives_the_recorded_answers() {
    let cases = include_str!("../../../outbox/testdata/answers.json");
    for case in serde_json::from_str::<Vec<Value>>(cases).unwrap() {
        check(Pod::outbox(plate_solver(&case)).await, &case).await;
    }
}
