// The counting thread over a real file, with a real agent's part played by
// a second connection in WAL mode. Each case waits on the waker with a
// timeout, so a thread that never counts fails the case and does not hang.

use std::sync::mpsc::{Receiver, RecvTimeoutError, channel};

use tempfile::TempDir;

use super::*;

// The longest a case waits for one count, and how long a case watches for
// a count that must not come.
const PATIENCE: Duration = Duration::from_secs(20);
const QUIET: Duration = Duration::from_millis(200);

// A pace that a test can wait out, with a last step it never reaches.
const QUICK: Pace = Pace {
    filling: Duration::from_millis(5),
    whole: Duration::from_millis(5),
    longest: Duration::from_secs(3_600),
    settle: PATIENCE,
};

fn rows(tables: &[(&str, u64)]) -> Rows {
    tables
        .iter()
        .map(|(table, rows)| ((*table).to_string(), *rows))
        .collect()
}

// The agent's connection to a store of two tables.
fn agent(path: &Path) -> Connection {
    let agent = Connection::open(path).unwrap();
    agent
        .execute_batch(
            "PRAGMA journal_mode = WAL; \
             CREATE TABLE films (id INTEGER PRIMARY KEY); \
             CREATE TABLE people (id INTEGER PRIMARY KEY);",
        )
        .unwrap();
    agent
}

fn add(agent: &Connection, table: &str, rows: u64) {
    for _ in 0..rows {
        agent
            .execute(&format!("INSERT INTO {table} DEFAULT VALUES"), [])
            .unwrap();
    }
}

struct Counting {
    counter: Counter,
    woken: Receiver<()>,
}

fn counting(path: &Path, pace: Pace) -> Counting {
    let (sender, woken) = channel();
    let sender = Mutex::new(sender);
    let wake: Waker = Arc::new(move || {
        let _ = sender.lock().unwrap().send(());
    });
    let counter = Counter::start(Store::Catalog, path.to_path_buf(), pace, wake).unwrap();
    Counting { counter, woken }
}

impl Counting {
    // Wait for a count that finds this many rows missing.
    fn missing(&self, rows: u64) -> Compared {
        let deadline = Instant::now() + PATIENCE;
        loop {
            self.woken
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("a count lands within the patience");
            if let Some(counted) = self
                .counter
                .counted()
                .filter(|counted| counted.missing() == rows)
            {
                return counted;
            }
        }
    }

    fn silent(&self) -> bool {
        self.woken.recv_timeout(QUIET) == Err(RecvTimeoutError::Timeout)
    }
}

#[test]
fn a_store_with_no_totals_is_not_counted() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("state.db");
    let agent = agent(&path);
    let counting = counting(&path, QUICK);

    add(&agent, "films", 1);

    assert!(counting.silent());
}

#[test]
fn the_count_follows_the_agents_writes_until_no_row_is_missing() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("state.db");
    let agent = agent(&path);
    add(&agent, "films", 1);
    let counting = counting(&path, QUICK);

    counting
        .counter
        .expect(Some(rows(&[("films", 2), ("people", 2), ("later", 9)])));
    let first = counting.missing(3);
    assert_eq!(first.share(), Some(0.25));
    assert_eq!(first.0.len(), 2, "a table this file lacks is not compared");

    add(&agent, "people", 2);
    counting.missing(1);
    add(&agent, "films", 1);
    counting.missing(0);

    // A copy that lacks nothing is not watched.
    while !counting.silent() {}
    add(&agent, "films", 1);
    assert!(counting.silent());

    // New totals start a count.
    counting.counter.expect(Some(rows(&[("films", 5)])));
    counting.missing(2);
}

#[test]
fn a_file_that_arrives_later_is_counted_when_it_does() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("state.db");
    let counting = counting(&path, QUICK);
    counting.counter.expect(Some(rows(&[("films", 4)])));
    assert!(counting.silent());

    let agent = agent(&path);
    add(&agent, "films", 1);

    counting.missing(3);
}

// The agent writes its log, waits for the disk, and only then shows the rows
// to a reader, and no event says when. A write through a link in another
// directory makes no event here either, so it plays that last step.
#[test]
fn rows_that_show_after_their_write_was_heard_are_counted() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("state.db");
    let elsewhere = TempDir::new_in(dir.path()).unwrap();
    let link = elsewhere.path().join("state.db");
    std::fs::write(&path, "").unwrap();
    std::fs::hard_link(&path, &link).unwrap();
    let agent = Connection::open(&link).unwrap();
    agent
        .execute_batch("CREATE TABLE films (id INTEGER PRIMARY KEY)")
        .unwrap();
    let counting = counting(&path, QUICK);
    counting.counter.expect(Some(rows(&[("films", 2)])));
    counting.missing(2);

    add(&agent, "films", 1);

    counting.missing(1);
}

// A directory that is not there yet cannot be watched, so no write starts
// the next count.
#[test]
fn a_file_that_cannot_be_watched_is_counted_by_the_time() {
    let dir = TempDir::new().unwrap();
    let later = dir.path().join("later");
    let path = later.join("state.db");
    let counting = counting(&path, QUICK);
    counting.counter.expect(Some(rows(&[("films", 4)])));
    assert!(counting.silent());

    std::fs::create_dir(&later).unwrap();
    let agent = agent(&path);
    add(&agent, "films", 1);

    counting.missing(3);
}

#[test]
fn a_name_that_is_no_table_reaches_no_statement() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("state.db");
    let agent = agent(&path);
    add(&agent, "films", 1);
    let counting = counting(&path, QUICK);

    counting.counter.expect(Some(rows(&[
        ("films", 1),
        ("films\"; DROP TABLE films", 1),
    ])));

    assert_eq!(counting.missing(0).0.len(), 1);
}

// While a film runs, a copy that fills is not counted at its own pace. The
// count that was due runs once the film ends.
#[test]
fn a_film_holds_the_next_count_until_it_ends() {
    let dir = TempDir::new().unwrap();
    let path = dir.path().join("state.db");
    let agent = agent(&path);
    let counting = counting(&path, QUICK);
    counting.counter.expect(Some(rows(&[("films", 3)])));
    counting.missing(3);

    counting.counter.busy(true);
    while !counting.silent() {}
    add(&agent, "films", 1);
    assert!(counting.silent());

    counting.counter.busy(false);
    counting.missing(2);
}

#[test]
fn the_wait_grows_only_while_a_copy_stands_still() {
    let compared =
        |held: u64| Compared::new(&rows(&[("films", held)]), &rows(&[("films", 10_000)]));
    let seconds = Duration::from_secs;
    // The wait before, the rows of the count before and of this one, and
    // the wait after.
    let cases = [
        ("the first count", 0, None, 4_000, 2),
        ("a copy that fills", 64, Some(3_000), 4_000, 2),
        ("a copy that stands still", 2, Some(4_000), 4_000, 4),
        (
            "one that stood still for long",
            400,
            Some(4_000),
            4_000,
            600,
        ),
        ("a copy that lacks a few rows", 2, Some(9_000), 9_995, 60),
        ("and still lacks them", 60, Some(9_995), 9_995, 120),
        ("a whole copy", 120, Some(9_995), 10_000, 60),
        ("a copy that stays whole", 60, Some(10_000), 10_000, 60),
    ];
    let none = Compared::default();
    assert_eq!(PACE.after(seconds(0), None, &none), seconds(2));
    assert_eq!(PACE.after(seconds(2), Some(&none), &none), seconds(4));
    for (name, wait, before, now, after) in cases {
        let before = before.map(compared);
        assert_eq!(
            PACE.after(seconds(wait), before.as_ref(), &compared(now)),
            seconds(after),
            "{name}"
        );
    }
}

// The cost of a count over a real copy, for a person to run by hand:
// `COUNTED=/path/to/a/copy.db cargo test --release -- --ignored --nocapture
// the_cost_of_a_count`.
#[test]
#[ignore = "it needs a copy of a real catalog"]
fn the_cost_of_a_count() {
    let path = PathBuf::from(std::env::var("COUNTED").expect("COUNTED names a copy"));
    let connection = Connection::open(&path).unwrap();
    let names: Vec<String> = connection
        .prepare("SELECT name FROM sqlite_schema WHERE type = 'table'")
        .unwrap()
        .query_map([], |row| row.get(0))
        .unwrap()
        .map(Result::unwrap)
        .filter(|name: &String| !name.starts_with("liken_"))
        .collect();
    let totals: Rows = names.into_iter().map(|name| (name, 1)).collect();
    for _ in 0..5 {
        let started = Instant::now();
        let held = count(&path, &totals).unwrap();
        eprintln!(
            "{} rows of {} tables in {:?}",
            held.values().sum::<u64>(),
            held.len(),
            started.elapsed()
        );
    }
}
