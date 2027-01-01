//! The examples of everything that passes between `follow-clock` and the conductor
//! (`recorder/CONDUCTOR.md`). The tests of the conductor read the same files.

use recording::Recorder;
use serde_json::{Value, json};
use studio_control::follow_clock::Follower;

const RUN: &str = "2026-12-29T20:14:07Z";

fn examples(name: &str) -> Vec<String> {
    let file = std::fs::read_to_string(format!("../recorder/testdata/{name}")).unwrap();
    file.lines().map(str::to_string).collect()
}

/// A `follow-clock` at the time of the examples.
#[derive(Default)]
struct Pod(Follower);

impl Pod {
    fn wants(&mut self, clock: Value) {
        let recorder: Recorder = serde_json::from_value(
            json!({"metadata": {"name": "practice"}, "spec": {"clock": clock}}),
        )
        .unwrap();
        self.0.hear_recorder(Some(&recorder), RUN.parse().unwrap());
    }

    fn hears(&mut self, line: &str) {
        self.0
            .hear_conductor(line.as_bytes(), RUN.parse().unwrap())
            .unwrap();
    }
}

#[test]
fn it_can_send_every_command_of_the_examples() {
    let clock = |more: Value| {
        let mut clock = json!({"name": "band", "playback": "computer", "beatsPerMinute": 96});
        clock
            .as_object_mut()
            .unwrap()
            .extend(more.as_object().unwrap().clone());
        clock
    };
    let running = json!({"state": "running", "run": RUN, "beatsPerMinute": 96, "beats": 4, "unit": 4, "loop": true});
    let mut pod = Pod::default();
    pod.hears(r#"{"state":"stopped","loop":true}"#);
    pod.wants(clock(json!({"startAt": RUN})));
    pod.hears(&running.to_string());
    for wish in [
        json!({"startAt": RUN, "beatsPerMinute": 180, "beats": 6, "unit": 8}),
        json!({"startAt": RUN, "loop": {"bars": ["Am", "F", "C G", ""], "begins": {"startAt": RUN, "bar": 7}}}),
        json!({"startAt": RUN, "loop": {"bars": ["Am"], "learn": {"startAt": RUN, "bar": 15, "length": 4, "heard": ["A5"]}}}),
        json!({}),
        json!({"stopImmediately": true}),
    ] {
        pod.wants(clock(wish));
    }
    let mut sent = pod.0.commands();
    let mut pod = Pod::default();
    pod.hears(r#"{"state":"stopped"}"#);
    for listen in [
        json!({"startAt": RUN}),
        json!({"startAt": RUN, "enterAt": 42}),
    ] {
        pod.wants(clock(json!({"startAt": RUN, "loop": {"listen": listen}})));
        let mut listening = running.clone();
        listening["listening"] = json!({"beat": 17});
        pod.hears(&listening.to_string());
    }
    sent.extend(pod.0.commands());
    for example in examples("conduct-commands.jsonl") {
        assert!(sent.contains(&example), "{example} isn't in {sent:#?}");
    }
}

/// The operator reads the conductor's state as `follow-clock` passes it on.
#[test]
fn it_passes_on_every_state_of_the_examples() {
    let mut states = 0;
    for example in examples("conduct-state.jsonl") {
        let mut pod = Pod::default();
        pod.0.hear_recorder(None, RUN.parse().unwrap());
        pod.hears(&example);
        let want: Value = serde_json::from_str(&example).unwrap();
        if let Some(why) = want["refused"].as_str() {
            let want = format!("The conductor refused a command: {why}");
            assert_eq!(pod.0.log()[0], want);
            continue;
        }
        states += 1;
        let got: Value = serde_json::from_str(&pod.0.line()).unwrap();
        assert_eq!(comparable(got), comparable(want));
    }
    assert!(states > 0);
}

/// A number is the same with and without its `.0`, and a field that is zero is the same as
/// one that isn't there, as the operator reads them.
fn comparable(value: Value) -> Value {
    match value {
        Value::Number(number) => number.as_f64().into(),
        Value::Array(list) => list.into_iter().map(comparable).collect(),
        Value::Object(fields) => {
            let fields = fields
                .into_iter()
                .map(|(name, value)| (name, comparable(value)));
            fields.filter(|(_, value)| *value != 0.0).collect()
        }
        other => other,
    }
}
