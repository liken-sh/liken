//! The recorded sequences: what happens, and what the recorder publishes, logs, and writes then.
//!
//! `testdata/progress/` has them, one in each line. `PROGRESS_SEQUENCES` names one more file, for a
//! long comparison by hand.

use std::fs;
use std::path::Path;
use std::time::{Duration, SystemTime};

use progress::{PlaybackTopics, Topics};
use serde::Deserialize;
use serde_json::Value;
use sqlite_client::rusqlite::Connection;
use sqlite_client::rusqlite::types::ValueRef;
use sqlite_client::{Options, Stop, Store};
use sqlite_clienttest::Database;

use super::attempts::Attempts;
use super::history::{History, TABLES};
use super::recorder::{Answer, LIMIT, Recorder};
use crate::clock::Clock;
use crate::log::{Lines, Log};

/// Nothing reads the file of a test after a power cut, so making it does not wait for the disk.
pub const DATABASE: &str = concat!(
    "PRAGMA synchronous = OFF;\n",
    include_str!("../../../testdata/databases/progress.sql")
);

#[derive(Deserialize)]
struct Sequence {
    name: String,
    steps: Vec<Step>,
}

#[derive(Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct Step {
    topic: String,
    payload: String,
    /// What others do while the recorder waits for its rows, and then the agent answers. With
    /// `silent`, it never does.
    during: Vec<Action>,
    silent: bool,
    /// What others do with no message.
    others: Vec<Action>,
    /// Seconds that pass.
    pass: u64,
    /// The recorder starts again with the same store.
    restart: bool,

    waited: bool,
    published: Vec<Published>,
    log: Vec<String>,
    /// Every row, where they differ from those after the last step.
    rows: Vec<String>,
    /// The change counter of the copy, so a statement that changes nothing is a difference.
    seq: i64,
}

#[derive(Deserialize)]
struct Published {
    topic: String,
    payload: String,
}

/// A change of the rows, another site, an edit that lost, a damaged row, or the repair of all damaged
/// rows.
#[derive(Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct Action {
    sql: String,
    r#do: String,
    table: String,
    key: Vec<String>,
}

struct Replay {
    database: Database,
    others: Connection,
    clock: Clock,
    recorder: Option<Recorder>,
    lines: Lines,
    rows: Vec<String>,
}

fn recorder(database: &Database, clock: &Clock) -> (Recorder, Lines) {
    let (log, lines) = Log::in_memory();
    let store = Store::open("the progress store", database.dir(), Options::default()).unwrap();
    let recorder = Recorder {
        namespace: "house".into(),
        topics: Topics::new("liken/library", "house"),
        playback: PlaybackTopics::new("liken/media", "house"),
        history: History { store },
        log,
        clock: clock.clone(),
        stop: Stop::new().unwrap(),
        limit: LIMIT,
        attempts: Attempts::default(),
        clears: Default::default(),
    };
    (recorder, lines)
}

/// What a step did, in a form that compares with what is recorded.
#[derive(Debug, PartialEq)]
struct Done {
    waited: bool,
    published: Vec<(String, Value)>,
    log: Vec<String>,
    rows: Vec<String>,
    seq: i64,
}

impl Replay {
    fn new() -> Self {
        let database = Database::new(DATABASE);
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH + Duration::from_secs(946_684_800));
        let (recorder, lines) = recorder(&database, &clock);
        let others = database.connect();
        others.execute_batch("PRAGMA synchronous = OFF").unwrap();
        Self {
            others,
            database,
            clock,
            recorder: Some(recorder),
            lines,
            rows: Vec::new(),
        }
    }

    fn act(&self, action: &Action) {
        let agent = self.database.agent();
        let key: Vec<&str> = action.key.iter().map(String::as_str).collect();
        match action.r#do.as_str() {
            "" => {
                self.others.execute_batch(&action.sql).unwrap();
                agent.changed();
            }
            "site" => agent.change_site(),
            "lose" => agent.overwrite(self.seq(), &action.table, &key),
            "damage" => agent.doubt(&action.table, &key),
            "repair" => agent.settle(),
            other => panic!("no action {other}"),
        }
    }

    fn seq(&self) -> i64 {
        self.others
            .query_row("SELECT seq FROM liken_state", [], |row| row.get(0))
            .unwrap()
    }

    fn play(&mut self, step: &Step) -> Done {
        for each in &step.others {
            self.act(each);
        }
        if step.restart {
            let (recorder, lines) = recorder(&self.database, &self.clock);
            (self.recorder, self.lines) = (Some(recorder), lines);
        }
        self.clock.pass(Duration::from_secs(step.pass));
        let mut recorder = self.recorder.take().unwrap();
        let mut answers = Vec::new();
        if !step.topic.is_empty() {
            answers.extend(self.receive(step, &mut recorder));
        }
        answers.extend(recorder.clear_marks());
        self.recorder = Some(recorder);
        let rows = every_row(&self.others);
        let changed = rows != self.rows;
        self.rows = rows;
        Done {
            waited: step.waited,
            published: in_order(step, answers.iter().map(published).collect()),
            log: self
                .lines
                .take()
                .iter()
                .map(|line| compared(line))
                .collect(),
            rows: match (changed, self.rows.is_empty()) {
                (false, _) => Vec::new(),
                (true, true) => vec!["none".into()],
                (true, false) => self.rows.clone(),
            },
            seq: self.seq(),
        }
    }

    // Whether the recorder waits is only known from the recording. A recorder that has to wait and
    // does not fails the test, because the agent then never has an open request.
    fn receive(&self, step: &Step, recorder: &mut Recorder) -> Option<Answer> {
        let agent = self.database.agent();
        let act = || step.during.iter().for_each(|each| self.act(each));
        if !step.waited {
            let answer = recorder.receive(&step.topic, step.payload.as_bytes());
            act();
            if step.silent {
                self.clock.pass(LIMIT);
            }
            return answer;
        }
        agent.hold();
        if step.silent {
            recorder.limit = Duration::from_millis(60);
        }
        let answer = std::thread::scope(|scope| {
            let receiving = scope.spawn(|| recorder.receive(&step.topic, step.payload.as_bytes()));
            agent.until_open(1);
            act();
            if !step.silent {
                agent.release();
            }
            receiving.join().unwrap()
        });
        if step.silent {
            self.clock.pass(LIMIT);
            recorder.limit = LIMIT;
            agent.release();
        }
        answer
    }
}

/// Several marks can be due at once, in any order. The Go recorder cleared one twice that came twice.
fn in_order(step: &Step, mut published: Vec<(String, Value)>) -> Vec<(String, Value)> {
    if step.pass > 0 || step.silent {
        published.sort_by(|one, other| one.0.cmp(&other.0));
        published.dedup();
    }
    published
}

fn published(answer: &Answer) -> (String, Value) {
    (answer.topic.clone(), payload(&answer.payload))
}

fn payload(text: &[u8]) -> Value {
    if text.is_empty() {
        return "cleared".into();
    }
    serde_json::from_slice(text).unwrap()
}

/// A line without the words of an error, which are not the recorder's.
fn compared(line: &str) -> String {
    let said = line.strip_prefix("library.liken.sh: ").unwrap();
    if said.starts_with("recorded ") {
        return said.to_owned();
    }
    for form in [" reads as no mark", " names \""] {
        if let (true, Some(at)) = (said.starts_with("the mark "), said.find(form)) {
            return format!("{} is no mark", &said[..at]);
        }
    }
    said.split_once(": ")
        .map_or(said, |(before, _)| before)
        .replace("the role cleared it", "the recorder cleared it")
        .replace("another machine", "another node")
}

fn every_row(connection: &Connection) -> Vec<String> {
    let mut rows = Vec::new();
    for (table, key) in TABLES {
        let mut read = connection
            .prepare(&format!(
                "SELECT * FROM {table} ORDER BY {}",
                key.join(", ")
            ))
            .unwrap();
        let columns = read.column_count();
        let mut found = read.query([]).unwrap();
        while let Some(row) = found.next().unwrap() {
            let cells = (0..columns).map(|at| match row.get_ref(at).unwrap() {
                ValueRef::Integer(number) => number.to_string(),
                ValueRef::Text(text) => String::from_utf8_lossy(text).into_owned(),
                other => panic!("no cell has {other:?}"),
            });
            rows.push(
                std::iter::once(table.to_owned())
                    .chain(cells)
                    .collect::<Vec<_>>()
                    .join("|"),
            );
        }
    }
    rows
}

fn expected(step: &Step) -> Done {
    Done {
        waited: step.waited,
        published: in_order(
            step,
            step.published
                .iter()
                .map(|each| (each.topic.clone(), payload(each.payload.as_bytes())))
                .collect(),
        ),
        log: step.log.iter().map(|line| compared(line)).collect(),
        rows: step.rows.clone(),
        seq: step.seq,
    }
}

fn replay(path: &Path) -> usize {
    let text = fs::read_to_string(path).unwrap();
    let mut played = 0;
    for line in text.lines() {
        let sequence: Sequence = serde_json::from_str(line).unwrap();
        let mut replay = Replay::new();
        for (at, step) in sequence.steps.iter().enumerate() {
            let done = replay.play(step);
            assert_eq!(
                done,
                expected(step),
                "{}, step {at}: {} {}",
                sequence.name,
                step.topic,
                step.payload
            );
        }
        played += 1;
    }
    played
}

#[test]
fn each_recorded_sequence_ends_in_the_same_rows_and_messages() {
    let directory = Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata/progress");
    for name in ["cases.jsonl", "random.jsonl"] {
        assert!(replay(&directory.join(name)) > 0, "{name}");
    }
}

#[test]
#[ignore = "takes minutes: set PROGRESS_SEQUENCES to a file of sequences"]
fn a_long_comparison() {
    let path = std::env::var("PROGRESS_SEQUENCES").unwrap();
    println!("{} sequences", replay(Path::new(&path)));
}
