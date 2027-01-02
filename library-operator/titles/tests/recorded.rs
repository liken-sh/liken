// The worker and the fit on the libraries of recorded runs, with a shell
// script that loads no model in the place of the program, and a trainer that
// fits none.

use std::fs;
use std::time::{Duration, SystemTime};

use container::clock::Clock;
use container::ending::Ending;
use container::log::Log;
use serde::Deserialize;
use serde_json::Value;
use titles::fit::fit;
use titles::model::{END_TITLES, FORMAT, Model, Score, Trained};
use titles::signals;
use titles::train::Label;
use titles::trees::Forest;
use titles::worker::{self, FACT};
use volume::names::Kind;
use work::job::Library;
use work::pass::Pass;
use work::recorded::{File, Place, runs};
use work::tool::Tool;

// The recorded fits started the trainer as another program, whose end is in
// the log.
fn as_now(line: &str) -> String {
    line.replace("titles train: exit status 1: titles: ", "")
}

#[test]
fn each_recorded_run_gives_the_same_files_calls_and_lines() {
    for run in runs(include_str!("../testdata/worker.json")) {
        run.replay(FACT, str::to_string, |work, video, place| {
            let calls = place.scratch.join("calls");
            let words = place.scratch.join("words");
            fs::write(&words, &run.tool).unwrap();
            // It notes its call, and fails where the recorded tool left words.
            let script = format!(
                "echo \"$*\" >> '{}'\ncat '{words}' >&2\n[ ! -s '{words}' ]",
                calls.display(),
                words = words.display(),
            );
            let tool = Tool::at(FACT, place.script("titles", &script));

            worker::work(work, video, &tool, &place.devices);

            let called = fs::read_to_string(&calls).unwrap_or_default();
            let called: Vec<_> = called.lines().map(|line| place.hide(line)).collect();
            assert_eq!(called, run.calls, "{}: the calls", run.name);
        });
    }
}

#[derive(Deserialize)]
struct Fit {
    name: String,
    kind: String,
    before: Vec<File>,
    after: Vec<File>,
    // The model that the stand-in of the trainer wrote, and nothing for one
    // that failed.
    model: String,
    labels: String,
    published: Value,
    log: Vec<String>,
}

// A model with the counts of a recorded one.
fn model(recorded: &str) -> Model {
    #[derive(Deserialize)]
    struct Counts {
        trained: Trained,
        held_out: Score,
    }
    let Counts { trained, held_out } = serde_json::from_str(recorded).unwrap();
    Model {
        format: FORMAT.into(),
        kind: END_TITLES.into(),
        trained,
        held_out,
        temperature: 1.0,
        lag: 0.0,
        columns: signals::columns(),
        forest: Forest {
            base: 0.0,
            trees: vec![],
        },
    }
}

// The numbers of a message as a reader of JSON takes them: 0 is 0.0.
fn numbers(mut message: Value) -> Value {
    for value in message.as_object_mut().unwrap().values_mut() {
        if let Some(number) = value.as_f64() {
            *value = number.into();
        }
    }
    message
}

#[test]
fn each_recorded_fit_gives_the_same_files_labels_message_and_lines() {
    let fits: Vec<Fit> = serde_json::from_str(include_str!("../testdata/fit.json")).unwrap();
    for recorded in fits {
        let name = &recorded.name;
        let place = Place::new(&recorded.before);
        let library = Library {
            namespace: "house".into(),
            name: "movies".into(),
            kind: Kind::named(&recorded.kind).unwrap(),
            root: place.root.clone(),
            job: "movies-titles-fit-1".into(),
            broker: String::new(),
            topics: "liken/library".into(),
        };
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let (log, lines) = Log::in_memory();
        let now = SystemTime::UNIX_EPOCH + Duration::new(1_794_657_600, 500);
        let mut labels = String::new();
        let train = |given: &[Label], _: &Pass| {
            for label in given {
                labels += &format!(
                    "{}\t{:.3}\t{}\n",
                    label.video.display(),
                    label.start,
                    label.group
                );
            }
            match recorded.model.is_empty() {
                true => Err("too few videos have a reading".into()),
                false => Ok(model(&recorded.model)),
            }
        };

        let fitted = fit(&library, &log, &ending, &Clock::by_hand(now), train).unwrap();

        assert_eq!(place.hide(&labels), recorded.labels, "{name}: the labels");
        let message = serde_json::to_value(&fitted).unwrap();
        assert_eq!(
            numbers(message),
            numbers(recorded.published),
            "{name}: the message"
        );
        let said: Vec<_> = lines.take().iter().map(|line| place.hide(line)).collect();
        let expected: Vec<_> = recorded.log.iter().map(|line| as_now(line)).collect();
        assert_eq!(said, expected, "{name}: the log");
        // The stand-in of the recorded trainer wrote only the counts.
        let mut expected = work::recorded::files(&place, &recorded.after);
        if let Some(text) = expected.get_mut(".liken/titles/model.json")
            && *text == recorded.model
        {
            *text = serde_json::to_string(&model(text)).unwrap();
        }
        assert_eq!(place.files(), expected, "{name}: the files");
    }
}

#[test]
fn a_stopped_fit_publishes_nothing_and_keeps_the_model() {
    let place = Place::new(&[]);
    let library = Library {
        namespace: "house".into(),
        name: "movies".into(),
        kind: Kind::Movies,
        root: place.root.clone(),
        job: "movies-titles-fit-1".into(),
        broker: String::new(),
        topics: "liken/library".into(),
    };
    let (ending, end_now) = Ending::by_hand().unwrap();
    drop(end_now);
    let (log, _) = Log::in_memory();
    let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);

    let fitted = fit(&library, &log, &ending, &clock, |_, pass| {
        pass.limit.check()?;
        Ok(model(
            r#"{"trained":{"videos":3,"groups":1,"seconds":9,"left_out":0},"held_out":{"videos":4,"within_3":1,"within_10":1,"within_30":1,"median":1}}"#,
        ))
    });

    assert!(fitted.is_err());
    assert!(!place.root.join(".liken/titles/model.json").exists());
}
