// Each case of testdata/runs.json is one run: the environment of the container, what
// mpv and the broker send and when, and what the sidecar must answer. Times are in
// milliseconds from the start.

use std::collections::{BTreeMap, HashMap};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use mqtt_client::Message;
use serde::Deserialize;
use serde_json::{Value, json};

use super::super::decode::Decode;
use super::super::settings::Settings;
use super::super::versions::Versions;
use super::{Effect, Now, Playback};

const RUNS: &str = include_str!("../../../testdata/runs.json");
const STARTED: u64 = 1_800_000_000_000;

#[derive(Deserialize)]
struct Run {
    name: String,
    environment: HashMap<String, String>,
    /// When mpv's socket opens.
    #[serde(default)]
    opens: u64,
    steps: Vec<Step>,
    #[serde(rename = "toMpv")]
    to_mpv: Option<Vec<Line>>,
    published: Vec<Published>,
    log: Vec<Line>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Step {
    at: u64,
    /// A line from mpv.
    mpv: String,
    topic: String,
    payload: String,
    retained: bool,
    /// mpv closes its socket.
    closes: bool,
    /// The container gets a SIGTERM.
    stops: bool,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
struct Line {
    at: u64,
    line: String,
}

/// A message to the broker. Each version is `version <n>`, in the order of their first
/// use.
#[derive(Debug, Clone, PartialEq, Deserialize)]
struct Published {
    at: u64,
    topic: String,
    #[serde(default)]
    retained: bool,
    #[serde(default)]
    payload: String,
    #[serde(default)]
    json: Value,
}

#[derive(Default)]
struct Answers {
    to_mpv: Vec<(u64, Value)>,
    published: Vec<Published>,
    log: Vec<Line>,
    versions: BTreeMap<String, String>,
    /// When the container exits.
    done: Option<u64>,
}

impl Answers {
    fn take(&mut self, at: u64, playback: &mut Playback) {
        for effect in playback.effects() {
            assert!(self.done.is_none(), "{effect:?} after the end");
            match effect {
                Effect::Mpv(line) => self.to_mpv.push((at, serde_json::from_str(&line).unwrap())),
                Effect::Log(line) => self.log.push(Line { at, line }),
                Effect::Event { topic, payload } => self.publish(at, topic, &payload, false),
                Effect::State { topic, payload } | Effect::Record { topic, payload } => {
                    self.publish(at, topic, &payload, true);
                }
                Effect::Done => self.done = Some(at),
            }
        }
    }

    fn publish(&mut self, at: u64, topic: String, payload: &[u8], retained: bool) {
        let mut json: Value = serde_json::from_slice(payload).unwrap_or_default();
        for field in ["positionVersion", "clock"] {
            if let Some(version) = json.get_mut(field) {
                let next = format!("version {}", self.versions.len() + 1);
                let name = self.versions.entry(version.as_str().unwrap().into());
                *version = json!(name.or_insert(next));
            }
        }
        let payload = match json {
            Value::Null => String::from_utf8(payload.to_vec()).unwrap(),
            _ => String::new(),
        };
        self.published.push(Published {
            at,
            topic,
            retained,
            payload,
            json,
        });
    }
}

fn play(run: &Run) -> Answers {
    let directory = tempfile::tempdir().unwrap();
    let variable = |name: &str| run.environment.get(name).cloned();
    let settings = Settings::read(variable, STARTED).unwrap();
    let versions = Versions::open(directory.path(), None, STARTED).unwrap();
    let decode = Arc::new(Mutex::new(Decode::default()));
    let mut playback = Playback::start(settings, versions, decode);
    let mut answers = Answers::default();
    answers.take(0, &mut playback);
    let now = |at: u64| Now {
        elapsed: Duration::from_millis(at),
        unix: STARTED + at,
    };

    let opens = Step {
        at: run.opens,
        ..Step::default()
    };
    let end = run.steps.last().unwrap().at + 60_000;
    let mut steps: Vec<&Step> = run.steps.iter().chain([&opens]).collect();
    steps.sort_by_key(|step| step.at);
    for step in steps {
        while let Some(at) = playback.deadline().map(|at| at.as_millis() as u64)
            && at <= step.at
        {
            playback.tick(now(at));
            answers.take(at, &mut playback);
        }
        if answers.done.is_some() {
            return answers;
        }
        let now = now(step.at);
        match step {
            Step { stops: true, .. } => playback.stop(now),
            Step { closes: true, .. } => playback.closed(now),
            Step { mpv, .. } if !mpv.is_empty() => playback.line(now, mpv),
            Step { topic, .. } if topic.is_empty() => playback.opened(now),
            step => playback.message(
                now,
                &Message {
                    topic: step.topic.clone(),
                    payload: step.payload.clone().into(),
                    retained: step.retained,
                },
            ),
        }
        answers.take(step.at, &mut playback);
    }
    while let Some(at) = playback.deadline().map(|at| at.as_millis() as u64) {
        assert!(at < end);
        playback.tick(now(at));
        answers.take(at, &mut playback);
    }
    answers
}

#[test]
fn each_run_gets_its_answers() {
    let runs: Vec<Run> = serde_json::from_str(RUNS).unwrap();
    for run in runs {
        let answers = play(&run);
        let want: Vec<(u64, Value)> = (run.to_mpv.unwrap_or_default().iter())
            .map(|line| (line.at, serde_json::from_str(&line.line).unwrap()))
            .collect();
        assert_eq!(answers.to_mpv, want, "to mpv: {}", run.name);
        assert_eq!(answers.published, run.published, "published: {}", run.name);
        assert_eq!(answers.log, run.log, "log: {}", run.name);
        // The container stays for the time in which mpv ends.
        let last = run.published.last().unwrap();
        assert_eq!(answers.done, Some(last.at + 500), "the exit: {}", run.name);
    }
}
