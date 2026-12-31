//! Which session the screen shows, and which ones that are over it reports on.

use recording::Recording;
use serde_json::{Value, json};

use crate::room::sight::{Objects, see};
use crate::time::{Span, Time};

type Change = Box<dyn Fn(&mut Value)>;

/// A moment that many hours after the start.
fn at(hours: i64) -> Value {
    let start: jiff::Timestamp = "2026-12-22T00:15:00Z".parse().unwrap();
    let moment = Time::from(start) + Span::minutes(60 * hours);
    json!(jiff::Timestamp::from(moment).to_string())
}

fn archived(status: &str, reason: &str) -> Value {
    json!([{"type": "Archived", "status": status, "reason": reason, "message": "",
        "lastTransitionTime": at(0)}])
}

/// A session that saves audio since the start, with some changes.
fn named(name: &str, changes: Vec<Change>) -> Recording {
    let mut session = json!({
        "metadata": {"name": name, "namespace": "music"},
        "spec": {"studio": "practice-room", "armed": true, "outbox": {}, "archive": {}},
        "status": {"startedAt": at(0), "recorderAddress": "music.recorder:8080",
            "snapshot": {"takenAt": at(0), "tracks": []}, "archive": {}},
    });
    for change in changes {
        change(&mut session);
    }
    serde_json::from_value(session).unwrap()
}

fn snapshot(hours: i64) -> Change {
    Box::new(move |session| {
        session["status"]["snapshot"] = json!({"takenAt": at(hours), "tracks": []});
    })
}

fn without_audio() -> Change {
    Box::new(|session| {
        session["status"]
            .as_object_mut()
            .unwrap()
            .remove("startedAt");
    })
}

fn stops() -> Change {
    Box::new(|session| session["status"]["endedAt"] = at(0))
}

/// It ended that many hours after the start, and is archived.
fn over(hours: i64) -> Change {
    Box::new(move |session| {
        session["status"]["endedAt"] = at(hours);
        session["status"]["recorderAddress"] = json!("");
        session["status"]["conditions"] = archived("True", "FilesVerified");
    })
}

fn unsaved(reason: &'static str) -> Change {
    Box::new(move |session| session["status"]["conditions"] = archived("False", reason))
}

/// The copy failed, and the operator tries it again or waits for a person.
fn fails(again: bool) -> Change {
    Box::new(move |session| {
        unsaved("CopyFailed")(session);
        let mut failure = json!({"command": "archive", "message": "The archive is full"});
        if again {
            failure["retryAt"] = at(9);
        }
        session["status"]["archive"]["failure"] = failure;
    })
}

fn empty() -> Change {
    Box::new(|session| session["status"]["conditions"] = archived("True", "NothingRecorded"))
}

/// It waited for the interface and never got it, so it has no snapshot and no end.
fn waited(hours: i64) -> Change {
    Box::new(move |session| {
        session["spec"]["armed"] = json!(false);
        session["status"] = json!({"conditions": archived("True", "NothingRecorded")});
        session["status"]["conditions"][0]["lastTransitionTime"] = at(hours);
    })
}

fn elsewhere() -> Change {
    Box::new(|session| session["spec"]["studio"] = json!("garage"))
}

fn marked() -> Change {
    Box::new(|session| session["status"]["archive"]["markers"] = json!("4f53cda1"))
}

/// The names of the session on the screen, of the last one that is over, and of an older one
/// whose audio isn't archived.
#[test]
fn which_sessions_the_screen_is_about() {
    let cases = [
        ("none", vec![], ["", "", ""]),
        (
            "another Studio's",
            vec![
                named("a", vec![elsewhere()]),
                named("b", vec![over(1), fails(false), elsewhere()]),
            ],
            ["", "", ""],
        ),
        (
            "one that waits, and one with audio",
            vec![
                named("a", vec![without_audio()]),
                named("b", vec![snapshot(1)]),
            ],
            ["b", "", ""],
        ),
        (
            "one that finishes, and a new one",
            vec![
                named("a", vec![stops()]),
                named("b", vec![without_audio(), snapshot(1)]),
            ],
            ["b", "", ""],
        ),
        (
            "one that finishes",
            vec![named("a", vec![stops()])],
            ["a", "", ""],
        ),
        (
            "two that are over",
            vec![named("a", vec![over(2)]), named("b", vec![over(1)])],
            ["", "a", ""],
        ),
        (
            "one that began earlier and ended later",
            vec![
                named("a", vec![over(1)]),
                named("b", vec![over(2), snapshot(-1)]),
            ],
            ["", "b", ""],
        ),
        (
            "one that recorded nothing",
            vec![
                named("a", vec![over(2), empty()]),
                named("b", vec![over(1)]),
            ],
            ["", "a", ""],
        ),
        (
            "one that never got the interface",
            vec![named("a", vec![waited(2)]), named("b", vec![over(1)])],
            ["", "a", ""],
        ),
        (
            "only the newest isn't saved",
            vec![
                named("a", vec![over(2), fails(false)]),
                named("b", vec![over(1)]),
            ],
            ["", "a", ""],
        ),
        (
            "an older one needs a person",
            vec![
                named("a", vec![over(1), fails(false)]),
                named("b", vec![over(2), fails(true)]),
                named("c", vec![over(3)]),
            ],
            ["", "c", "a"],
        ),
        (
            "an older one is tried again",
            vec![
                named("a", vec![over(1), fails(true)]),
                named("b", vec![over(2), empty()]),
                named("c", vec![over(3)]),
            ],
            ["", "c", "a"],
        ),
        (
            "an older one lost its outbox",
            vec![
                named("a", vec![over(1), unsaved("OutboxMissing")]),
                named("b", vec![over(2), fails(true)]),
                named("c", vec![over(3)]),
            ],
            ["", "c", "a"],
        ),
        (
            "the Job of an older one can't start",
            vec![
                named("a", vec![over(1), unsaved("ContainerWaiting")]),
                named("b", vec![over(2)]),
            ],
            ["", "b", "a"],
        ),
        (
            "an older one is being saved",
            vec![
                named("a", vec![over(1), unsaved("Copying")]),
                named("b", vec![over(2)]),
            ],
            ["", "b", ""],
        ),
        (
            "an older one has only old markers",
            vec![
                named("a", vec![over(1), fails(false), marked()]),
                named("b", vec![over(2)]),
            ],
            ["", "b", ""],
        ),
        (
            "both aren't saved",
            vec![
                named("a", vec![over(1), fails(false)]),
                named("b", vec![over(2), fails(true)]),
            ],
            ["", "b", "a"],
        ),
        (
            "the newest needs a person, and an older one is tried again",
            vec![
                named("a", vec![over(1), fails(true)]),
                named("b", vec![over(2), fails(false)]),
            ],
            ["", "b", "a"],
        ),
        (
            "two older ones are tried again",
            vec![
                named("a", vec![over(1), fails(true)]),
                named("b", vec![over(2), fails(true)]),
                named("c", vec![over(3)]),
            ],
            ["", "c", "b"],
        ),
        (
            "an older one during a session",
            vec![
                named("a", vec![over(-2), fails(false)]),
                named("b", vec![over(-1)]),
                named("c", vec![]),
            ],
            ["c", "b", "a"],
        ),
    ];
    let recorder = json!({"metadata": {"name": "practice", "namespace": "music"},
        "spec": {"studio": "practice-room"}});
    for (what, recordings, want) in cases {
        let objects = Objects {
            recorders: vec![serde_json::from_value(recorder.clone()).unwrap()],
            recordings,
            ..Objects::default()
        };
        let sight = see("music", "practice", &objects);
        let got = [&sight.shown, &sight.last, &sight.unsaved];
        let got = got.map(|each| each.as_ref().map_or("", |each| each.metadata.name.as_str()));
        assert_eq!(got, want, "{what}");
    }
}
