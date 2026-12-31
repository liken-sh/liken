//! What the Go program did with the same Recorders and the same lines.
//!
//! Each case is a random sequence, with the seed that made it. `testdata/answers.jsonl` has
//! some of the 20,000 that were compared when the program moved to Rust.

use recording::Recorder;
use serde::Deserialize;
use serde_json::Value;
use studio_control::follow_clock::Follower;

#[derive(Deserialize)]
struct Case {
    seed: u64,
    steps: Vec<Step>,
}

/// What happened, and what the program said to it.
#[derive(Deserialize)]
struct Step {
    at: jiff::Timestamp,
    /// `null` when the Recorder went away, and missing when the step is something else.
    #[serde(default, deserialize_with = "present")]
    recorder: Option<Value>,
    line: Option<String>,
    #[serde(default)]
    lost: bool,

    /// The line ended the connection.
    #[serde(default)]
    failed: bool,
    log: Vec<String>,
    state: String,
}

fn present<'de, D: serde::Deserializer<'de>>(deserializer: D) -> Result<Option<Value>, D::Error> {
    Value::deserialize(deserializer).map(Some)
}

#[test]
fn it_answers_as_the_go_program_did() {
    let file = std::env::var("ANSWERS").unwrap_or_else(|_| "testdata/answers.jsonl".into());
    let cases = std::fs::read_to_string(&file).unwrap();
    let mut commands = 0;
    for case in cases.lines() {
        let case: Case = serde_json::from_str(case).unwrap();
        let mut follower = Follower::default();
        for (index, step) in case.steps.iter().enumerate() {
            let name = format!("seed {}, step {index}", case.seed);
            let mut failed = false;
            if let Some(recorder) = &step.recorder {
                let recorder: Option<Recorder> = serde_json::from_value(recorder.clone()).unwrap();
                follower.hear_recorder(recorder.as_ref(), step.at);
            }
            if let Some(line) = &step.line {
                failed = follower.hear_conductor(line.as_bytes(), step.at).is_err();
            }
            if step.lost || failed {
                follower.lose_conductor();
            }
            assert_eq!(failed, step.failed, "{name}");
            assert_eq!(follower.log(), step.log, "{name}");
            assert_eq!(follower.line(), step.state, "{name}");
            commands += follower.commands().len();
        }
    }
    assert!(commands > 100, "the cases have {commands} commands");
}
