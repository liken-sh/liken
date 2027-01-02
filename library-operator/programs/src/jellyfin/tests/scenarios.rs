//! The scenarios of `testdata/jellyfin`. Each is a list of steps, such as a message of the bus or
//! a post of Jellyfin, with the requests, the messages, and the lines of the log that come of it.

use serde_json::{Value, json};
use std::time::Duration;

use super::super::history::{History, Left, Whose};
use super::super::limit::Limit;
use super::super::reconcile;
use super::super::webhook::Answer;
use super::{ORIGIN, Rig, topics};
use crate::ending::Ending;

/// What a log line has after these is the text of a library.
const UNREADABLE: [&str; 4] = [
    "reads as no report",
    "reads as no audience",
    "reads as no status",
    "reads as no event",
];

/// The server of a step has only what differs from the first one of its scenario.
fn changed(server: &Value, step: &Value) -> Value {
    let mut server = server.clone();
    for (name, value) in step.as_object().expect("a server") {
        server[name] = value.clone();
    }
    server
}

/// Plays one scenario, and returns its steps with what the role did.
fn played(server: &Value, steps: &[Value]) -> Vec<Value> {
    let rig = Rig::new(server.clone());
    let (ending, _end) = Ending::by_hand().unwrap();
    let limit = Limit::until_the_end(&rig.clock, &ending);
    let mut done = Vec::new();
    for step in steps {
        let text = |name: &str| step[name].as_str().unwrap_or_default();
        let mut came = json!({ "do": step["do"] });
        for name in ["topic", "payload", "seconds", "server"] {
            if !step[name].is_null() {
                came[name] = step[name].clone();
            }
        }
        match text("do") {
            "prime" => rig.role.out.index.prime(&limit),
            "message" => rig.role.receive(text("topic"), text("payload").as_bytes()),
            "pass" => rig.role.pass(&limit),
            "wait" => rig
                .clock
                .pass(Duration::from_secs(step["seconds"].as_u64().unwrap())),
            "post" => {
                let status = match rig.role.webhook.receive(text("payload").as_bytes()) {
                    Answer::Taken => 204,
                    Answer::Dropped => 200,
                    Answer::Unreadable => 400,
                    Answer::Busy => 503,
                };
                came["status"] = status.into();
            }
            "connect" => rig.role.marks.connected(),
            "reconcile" => {
                drop(reconcile::once(
                    &rig.role.history,
                    &rig.log,
                    &Whose::Everybody,
                    &limit,
                    &|_| (),
                ));
            }
            "backfill" => {
                let history = History::new(rig.outbound(), rig.messages.clone(), topics());
                let Left {
                    counts,
                    unread,
                    errors,
                } = history.send(&Whose::Everybody, &limit, &|_| ());
                let refused = match unread {
                    Some(Whose::These(users)) => users.len(),
                    _ => 0,
                };
                came["counts"] = json!([counts.users, counts.published, counts.skipped, refused]);
                if !errors.is_empty() {
                    came["failed"] = true.into();
                }
            }
            "server" => rig.jellyfin.replace(changed(server, &step["server"])),
            other => panic!("there is no step {other}"),
        }
        add_what_came(&rig, &mut came);
        done.push(came);
    }
    done
}

fn add_what_came(rig: &Rig, came: &mut Value) {
    let requests = rig.jellyfin.take().into_iter().map(|asked| {
        let mut request = json!({ "method": asked.method, "uri": asked.uri });
        if !asked.body.is_null() {
            request["body"] = asked.body;
        }
        request
    });
    let origin = format!("{ORIGIN:032x}");
    let messages = rig.messages.take().into_iter().map(|message| {
        let text = String::from_utf8(message.payload)
            .unwrap()
            .replace(&origin, &"-".repeat(32));
        let mut sent = json!({ "topic": message.topic, "retained": message.retained });
        if !text.is_empty() {
            sent["payload"] = serde_json::from_str(&text).unwrap();
        }
        sent
    });
    let log = rig.lines.take().into_iter().flat_map(|line| {
        line.split('\n')
            .map(|line| Value::from(without_the_cause(line)))
            .collect::<Vec<_>>()
    });
    for (name, list) in [
        ("requests", requests.collect::<Vec<_>>()),
        ("messages", messages.collect()),
        ("log", log.collect()),
    ] {
        if !list.is_empty() {
            came[name] = list.into();
        }
    }
}

fn without_the_cause(line: &str) -> &str {
    let end = UNREADABLE
        .iter()
        .find_map(|text| line.find(text).map(|at| at + text.len()));
    &line[..end.unwrap_or(line.len())]
}

fn check(text: &str) -> usize {
    let mut lines = text
        .lines()
        .map(|line| serde_json::from_str::<Value>(line).expect("a line of JSON"));
    let house = lines.next().expect("the server of most scenarios");
    let mut count = 0;
    for scenario in lines {
        let server = if scenario["server"].is_null() {
            &house
        } else {
            &scenario["server"]
        };
        let steps = scenario["steps"].as_array().expect("steps");
        for (at, (got, want)) in played(server, steps).iter().zip(steps).enumerate() {
            let pretty = |value| serde_json::to_string_pretty(value).unwrap();
            assert!(
                got == want,
                "{}, step {at}\n got: {}\nwant: {}",
                scenario["name"],
                pretty(got),
                pretty(want)
            );
        }
        count += 1;
    }
    count
}

#[test]
fn each_written_scenario_ends_as_it_should() {
    assert!(check(include_str!("../../../testdata/jellyfin/written.jsonl")) > 50);
}

#[test]
fn each_random_scenario_ends_as_it_should() {
    assert!(check(include_str!("../../../testdata/jellyfin/random.jsonl")) > 10);
}

/// More scenarios from a file, which is too large for the repository.
#[test]
fn the_scenarios_of_a_file_end_as_they_should() {
    if let Ok(path) = std::env::var("JELLYFIN_SCENARIOS") {
        println!(
            "{} scenarios",
            check(&std::fs::read_to_string(path).unwrap())
        );
    }
}
