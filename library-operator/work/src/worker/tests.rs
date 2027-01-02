use std::cell::RefCell;
use std::fs;
use std::rc::Rc;
use std::time::SystemTime;

use container::ending::EndNow;
use container::log::Lines;
use mqtt_client::fake_broker::FakeBroker;
use tempfile::TempDir;
use volume::names::Kind;

use super::*;
use crate::job::Library;

const SIZE: i64 = 9;
const SINCE: i64 = 1_700_005_000;
const LEDGER: &str = "Paper Lanterns (1961)/.liken/trickplay.yaml";

/// A library with one video, and a worker on it.
struct Bench {
    library: TempDir,
    worker: Worker,
    log: Lines,
    asked: Rc<RefCell<Vec<String>>>,
    end_now: Option<EndNow>,
}

impl Bench {
    fn new() -> Self {
        Self::with(false, Ok)
    }

    fn with(last_try: bool, answer: fn(()) -> Result<(), Failed>) -> Self {
        let library = tempfile::tempdir().unwrap();
        let folder = library.path().join("Paper Lanterns (1961)");
        fs::create_dir_all(folder.join(".liken")).unwrap();
        fs::write(folder.join("Paper Lanterns (1961).mkv"), "the video").unwrap();
        let pod = Pod {
            library: Library {
                namespace: "house".into(),
                name: "movies".into(),
                kind: Kind::Movies,
                root: library.path().into(),
                job: "movies-trickplay-1".into(),
                broker: String::new(),
                topics: "liken/library".into(),
            },
            fact: "trickplay",
            list: "movies-walk-1".into(),
            index: 0,
            webhook: "http://operator".into(),
            since: SINCE,
            last_try,
        };
        let (ending, end_now) = Ending::by_hand().unwrap();
        let (log, lines) = Log::in_memory();
        let asked = Rc::new(RefCell::new(Vec::new()));
        let rescans = Rc::clone(&asked);
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH + Duration::from_secs(1_798_900_000));
        let worker = Worker::new(pod, &log, &ending, &clock, "a1", move |folder| {
            rescans.borrow_mut().push(folder.into());
            answer(())
        });
        Bench {
            library,
            worker,
            log: lines,
            asked,
            end_now: Some(end_now),
        }
    }

    fn with_ledger(self, text: &str) -> Self {
        fs::write(self.library.path().join(LEDGER), text).unwrap();
        self
    }

    fn ledger(&self) -> String {
        fs::read_to_string(self.library.path().join(LEDGER)).unwrap_or_default()
    }

    /// Gives the worker its video, and returns whether it worked on it.
    fn visit(&self, size: i64, work: impl FnOnce(&Worker, &Video)) -> bool {
        let item = Item {
            path: "Paper Lanterns (1961)/Paper Lanterns (1961).mkv".into(),
            size,
            duration_ms: 1000,
        };
        let worked = Cell::new(false);
        self.worker.visit(Some(item), |worker, video| {
            worked.set(true);
            work(worker, video);
        });
        worked.get()
    }

    fn asked(&self) -> Vec<String> {
        self.asked.take()
    }
}

fn find(worker: &Worker, video: &Video) {
    worker.record(video, Outcome::Found, "", |_, _| {});
}

#[test]
fn a_video_gets_its_attempt_and_its_rescan() {
    let bench = Bench::new();
    assert!(bench.visit(SIZE, find));
    assert!(bench.ledger().contains("result: found"));
    assert_eq!(bench.asked(), ["Paper Lanterns (1961)"]);
}

#[test]
fn an_index_without_a_video_is_no_work() {
    let bench = Bench::new();
    bench.worker.visit(None, |_, _| panic!("there is no video"));
    assert!(bench.asked().is_empty());
    assert!(bench.log.take()[0].contains("no video at index 0"));
}

#[test]
fn a_video_of_another_size_waits_for_the_next_list() {
    let bench = Bench::new();
    assert!(!bench.visit(SIZE + 1, find));
    assert_eq!(bench.ledger(), "");
    assert_eq!(bench.asked(), ["Paper Lanterns (1961)"]);
}

#[test]
fn an_attempt_since_the_list_stands() {
    let held = "attempts:\n    - path: Paper Lanterns (1961).mkv\n      at: 2026-12-30T00:00:00Z\n      result: nothing\n";
    let bench = Bench::new().with_ledger(held);
    assert!(!bench.visit(SIZE, find));
    assert_eq!(bench.ledger(), held);
}

#[test]
fn an_attempt_before_the_list_is_tried_again() {
    let held = "attempts:\n    - path: Paper Lanterns (1961).mkv\n      at: 2020-01-01T00:00:00Z\n      result: nothing\n";
    let bench = Bench::new().with_ledger(held);
    assert!(bench.visit(SIZE, find));
    assert!(bench.ledger().contains("result: found"));
}

#[test]
fn the_last_try_records_an_error_before_it_works() {
    let bench = Bench::with(true, Ok);
    bench.visit(SIZE, |_, _| {
        assert!(bench.ledger().contains("result: error"));
        assert_eq!(bench.asked().len(), 1);
    });
    assert!(bench.ledger().contains("result: error"));
}

#[test]
fn a_ledger_that_refuses_the_attempt_gets_no_rescan() {
    let held = "fieldOfALaterVersion: 1\n";
    let bench = Bench::new().with_ledger(held);
    assert!(bench.visit(SIZE, find));
    assert_eq!(bench.ledger(), held);
    assert!(bench.asked().is_empty());
    let log = bench.log.take();
    assert!(log[0].contains("could not record the trickplay attempt at"));
    assert!(log[1].contains("asked for no rescan of"));
}

#[test]
fn a_rescan_that_fails_is_one_line() {
    let refused = Bench::with(false, |()| Err(Failed::Refused("404 Not Found".into())));
    refused.visit(SIZE, find);
    assert!(refused.log.take()[0].contains("the operator refused the rescan of"));

    let unanswered = Bench::with(false, |()| Err(Failed::Unanswered("no route".into())));
    unanswered.visit(SIZE, find);
    assert!(unanswered.log.take()[0].contains("could not ask for a rescan of"));
}

#[test]
fn a_stop_removes_the_partial_files_of_this_pod_alone() {
    let mut bench = Bench::new();
    let records = bench.library.path().join("Paper Lanterns (1961)/.liken");
    let (own, other) = (
        records.join("film.jsonl.partial-a1-7"),
        records.join("film.jsonl.partial-b2-7"),
    );
    fs::write(&own, "").unwrap();
    fs::write(&other, "").unwrap();
    drop(bench.end_now.take());

    bench.visit(SIZE, |worker, video| worker.leave(video, Some(&records)));

    assert!(!own.exists() && other.exists());
    assert!(bench.asked().is_empty());
}

#[test]
fn no_log_line_names_the_title() {
    let bench = Bench::with(true, Ok);
    bench.visit(SIZE, |worker, video| worker.leave(video, None));
    let log = bench.log.take().join("\n");
    assert!(!log.contains("Lanterns"), "{log}");
}

#[test]
fn a_pod_passes_over_a_video_that_left_the_volume() {
    let broker = FakeBroker::new();
    let environment = Environment::from([
        ("LIBRARY_FACT", "trickplay"),
        ("LIBRARY_KIND", "movies"),
        ("LIBRARY_ROOT", "no-such-library"),
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_NAME", "movies"),
        ("LIBRARY_WORK_LIST", "movies-walk-1"),
        ("LIBRARY_BUS_ADDRESS", &broker.address()),
        ("JOB_COMPLETION_INDEX", "3"),
        ("JOB_NAME", "movies-trickplay-1"),
    ]);
    let runs = std::thread::spawn(move || {
        let (log, lines) = Log::in_memory();
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
        let never = |_: &Worker, _: &Video| panic!("there is no video");
        run(&environment, &log, &ending, &clock, "trickplay", never).unwrap();
        lines.take()
    });

    let mut session = broker.accept();
    session.publish(
        "liken/library/libraries/house/movies/missing/trickplay/movies-walk-1/3",
        r#"{"path":"Night Ferry (1958)/Night Ferry (1958).mkv","size":5}"#,
        true,
    );
    while session.sent().is_some() {}

    let lines = runs.join().unwrap();
    let last = lines.last().unwrap();
    assert!(last.contains("passed over") && last.ends_with("because it is not on the volume"));
}
