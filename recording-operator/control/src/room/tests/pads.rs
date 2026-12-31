//! The pads in the help of the page and in the history of a session.

use std::collections::BTreeMap;

use recording::Recorder;
use serde_json::{Value, json};

use crate::room::pads::{PadWiring, PastInstrument, pad_words};

fn recorder(spec: Value) -> Recorder {
    serde_json::from_value(json!({"spec": spec})).expect("the Recorder parses")
}

fn with(keys: Value) -> Recorder {
    recorder(json!({"screen": {}, "pads": {"port": "keys", "channel": 10, "keys": keys}}))
}

#[test]
fn the_help_has_the_pads() {
    let usual = || with(json!([]));
    let pad = |note, key, label| json!({"note": note, "key": key, "label": label});
    let cases = [
        (usual(), "space", "pad 5"),
        (usual(), "← →", "pads 1, 2"),
        (usual(), "shift ← →", ""),
        (usual(), "↑ ↓", ""),
        (usual(), "1 – 4", ""),
        (usual(), "B G V", "B pad 3"),
        (with(json!([pad(40, "space", "")])), "space", "note 40"),
        (
            with(json!([pad(40, "left", ""), pad(41, "right", "")])),
            "← →",
            "notes 40, 41",
        ),
        (
            with(json!([pad(40, "left", "A1"), pad(41, "right", "")])),
            "← →",
            "← pad A1, → note 41",
        ),
        (
            with(json!([pad(40, "space", "5"), pad(56, "space", "13")])),
            "space",
            "pad 5 or 13",
        ),
        (
            with(json!([pad(40, "space", "5"), pad(56, "space", "")])),
            "space",
            "pad 5 or note 56",
        ),
        (with(json!([pad(37, "-", "")])), "− =", "− note 37"),
        (recorder(json!({"screen": {}})), "space", ""),
        (recorder(json!({"pads": {}})), "space", ""),
    ];
    for (of, shown, want) in cases {
        assert_eq!(pad_words(Some(&of), shown), want, "beside {shown}");
    }
    assert_eq!(pad_words(None, "space"), "");
}

#[test]
fn the_pads_are_no_music_in_the_history() {
    let wired = PadWiring {
        port: "keys".into(),
        channel: 10,
        plays: vec!["synth".into()],
        codes: BTreeMap::from([(40, 57)]),
    };
    let mut past: Vec<PastInstrument> = serde_json::from_value(json!([
        {"name": "synth", "channels": [
            {"channel": 10, "seconds": [[1, [[40, 20]]], [2, [[40, 20], [41, 30]]]]},
            {"channel": 1, "seconds": [[1, [[40, 20]]]]}]},
        {"name": "other", "channels": [{"channel": 10, "seconds": [[1, [[40, 20]]]]}]},
    ]))
    .expect("the history parses");
    past.iter_mut().for_each(|each| wired.take_past(each));
    let left = crate::encoding::as_sent(&past);
    let want = json!([
        {"name": "synth", "channels": [
            {"channel": 10, "seconds": [[2, [[41, 30]]]]},
            {"channel": 1, "seconds": [[1, [[40, 20]]]]}]},
        {"name": "other", "channels": [{"channel": 10, "seconds": [[1, [[40, 20]]]]}]},
    ]);
    assert_eq!(left, want);
}
