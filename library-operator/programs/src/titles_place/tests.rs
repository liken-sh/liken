use std::collections::BTreeMap;
use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;

use mqtt_client::fake_broker::FakeBroker;
use serde::Deserialize;
use serde_json::Value;
use sqlite_clienttest::Database;
use tempfile::TempDir;

use super::*;
use crate::clock::Clock;
use crate::ending::{EndNow, Ending};
use crate::environment::Environment;
use crate::log::Lines;

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");

/// What a run of the Go program left: its message, and the rows of the catalog.
#[derive(Debug, Deserialize, PartialEq)]
struct Left {
    published: Value,
    marks: Vec<String>,
    runs: Vec<String>,
}

fn file(name: &str) -> String {
    fs::read_to_string(format!("testdata/titles-place/{name}")).unwrap()
}

struct Bench {
    database: Database,
    broker: FakeBroker,
    /// The volume, and the directory of the tool and its list.
    root: TempDir,
    scratch: TempDir,
    program: Program,
    lines: Lines,
}

/// The library of the recorded runs. A, B, and E have a reading on the volume.
fn bench() -> (Bench, EndNow) {
    let (database, broker) = (Database::new(SCHEMA), FakeBroker::new());
    database
        .connect()
        .execute_batch(&file("catalog.sql"))
        .unwrap();
    let (root, scratch) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
    for reading in [
        "A/.liken/titles/a",
        "B/.liken/titles/b",
        "E/.liken/titles/e",
    ] {
        put(&root.path().join(format!("{reading}.mkv.jsonl")), "");
    }
    put(&root.path().join(".liken/titles/model.json"), "{}");
    let (ending, end) = Ending::by_hand().unwrap();
    let (log, lines) = Log::in_memory();
    let environment = Environment::from([
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_NAME", "films"),
        ("LIBRARY_KIND", "movies"),
        ("JOB_NAME", "movies-titles-place-1"),
        ("LIBRARY_BUS_ADDRESS", &broker.address()),
        ("LIBRARY_CATALOG_DATABASE", database.dir().to_str().unwrap()),
        ("LIBRARY_SUBTITLE_LANGUAGES", "en"),
        ("TITLES_MODEL_FITTED", "2026-11-14T12:00:00Z"),
    ]);
    let at = Time::parse("2000-01-01T00:00:00Z").unwrap();
    let program = Program {
        environment,
        log,
        ending,
        clock: Clock::by_hand(at.system()),
    };
    let bench = Bench {
        database,
        broker,
        root,
        scratch,
        program,
        lines,
    };
    (bench, end)
}

fn put(path: &Path, text: &str) {
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, text).unwrap();
}

fn place(program: &Program, root: &Path, tool: Tool) -> Result<(), String> {
    let mut placing = Placing::of(program, tool)?;
    placing.library.root = root.to_owned();
    placing.log = program.log.with_root(root.to_str().unwrap());
    placing.place()
}

impl Bench {
    /// A tool that keeps its arguments and its list, and then does what the script says.
    fn tool(&self, script: &str) -> Tool {
        let scratch = self.scratch.path();
        let answers = file("answers.jsonl").replace("ROOT", self.root.path().to_str().unwrap());
        put(&scratch.join("answers"), &answers);
        let binary = scratch.join("titles");
        let script = format!(
            "#!/bin/sh\ncd '{}'\necho \"$*\" > arguments\n{script}\n",
            scratch.display()
        );
        put(&binary, &script);
        fs::set_permissions(&binary, fs::Permissions::from_mode(0o755)).unwrap();
        Tool {
            binary,
            scratch: scratch.to_owned(),
        }
    }

    fn texts(&self, query: &str) -> Vec<String> {
        let connection = self.database.connect();
        let mut statement = connection.prepare(query).unwrap();
        let rows = statement.query_map([], |row| row.get(0)).unwrap();
        rows.collect::<Result<_, _>>().unwrap()
    }

    fn marks(&self) -> Vec<String> {
        self.texts(
            "SELECT path || ' ' || ordinal || ' ' || kind || ' ' || IFNULL(start_ms, '-') || ' ' ||
               IFNULL(end_ms, '-') || ' ' || source || ' ' || IFNULL(confidence, '-')
             FROM marks WHERE path != CAST(X'46E92E6D6B76' AS TEXT) ORDER BY path, ordinal",
        )
    }

    /// Runs to the end, and reads the message on the bus and the rows.
    fn left_by(&self, tool: Tool) -> Left {
        let (program, root) = (&self.program, self.root.path());
        let published = std::thread::scope(|scope| {
            let placed = scope.spawn(|| place(program, root, tool));
            let mut session = self.broker.accept();
            let client = "titles-place/house/movies-titles-place-1";
            assert_eq!(session.client_id(), client);
            let message = session.next_message().unwrap();
            assert!(session.next_message().is_none());
            placed.join().unwrap().unwrap();
            message
        });
        assert_eq!(
            published.topic,
            "liken/library/libraries/house/films/titles-place"
        );
        assert!(published.retained);
        Left {
            published: serde_json::from_slice(&published.payload).unwrap(),
            marks: self.marks(),
            runs: self.texts(
                "SELECT worker || ' ' || job || ' ' || started || ' ' || finished || ' ' || failure FROM runs",
            ),
        }
    }
}

#[test]
fn every_run_leaves_what_the_recorded_one_left() {
    let mut recorded: BTreeMap<String, Left> = serde_json::from_str(&file("results.json")).unwrap();
    for (name, script) in [
        ("placed", "cat answers"),
        ("no model", "cat answers"),
        ("no reading on the volume", "cat answers"),
        (
            "a tool that fails",
            "echo 'titles: a reading does not load' >&2; exit 1",
        ),
    ] {
        let (bench, _end) = bench();
        let root = bench.root.path();
        match name {
            "no model" => fs::remove_file(root.join(".liken/titles/model.json")).unwrap(),
            "no reading on the volume" => {
                for film in ["A", "B", "E"] {
                    fs::remove_dir_all(root.join(film)).unwrap();
                }
            }
            _ => {}
        }

        let left = bench.left_by(bench.tool(script));

        assert_eq!(left, recorded.remove(name).unwrap(), "{name}");
    }
    assert!(recorded.is_empty(), "{recorded:?}");
}

#[test]
fn the_tool_gets_every_video_with_a_reading_and_the_log_names_none() {
    let (bench, _end) = bench();

    bench.left_by(bench.tool("cat answers"));

    let (root, scratch) = (bench.root.path().display(), bench.scratch.path().display());
    let held = |name: &str| fs::read_to_string(bench.scratch.path().join(name)).unwrap();
    assert_eq!(
        held("titles-videos.txt"),
        format!("{root}/A/a.mkv\n{root}/B/b.mkv\n{root}/E/e.mkv\n")
    );
    assert_eq!(
        held("arguments"),
        format!(
            "place --videos {scratch}/titles-videos.txt --model {root}/.liken/titles/model.json --threads 4\n"
        )
    );
    let lines = bench.lines.take();
    let expected = [
        "placing the end titles of 3 readings with the model fitted at 2026-11-14T12:00:00Z",
        "placed the end titles of 3 readings: 2 placements, 1 of them sure, and 1 with no end titles; wrote 1 row and deleted 2",
    ];
    assert_eq!(lines.len(), 2, "{lines:?}");
    for (line, expected) in lines.iter().zip(expected) {
        assert!(line.ends_with(expected), "{line}");
    }
}

#[test]
fn a_second_run_with_the_same_answers_writes_no_mark() {
    let (bench, _end) = bench();
    bench.left_by(bench.tool("cat answers"));
    bench.lines.take();

    bench.left_by(bench.tool("cat answers"));

    let lines = bench.lines.take();
    assert!(
        lines[1].ends_with("; wrote 0 rows and deleted 0"),
        "{lines:?}"
    );
}

#[test]
fn an_answer_that_cannot_be_read_keeps_the_placements() {
    let (bench, _end) = bench();
    let before = bench.marks();

    let left = bench.left_by(bench.tool("echo '{\"video\": 1}'"));

    assert_eq!(left.marks, before);
    assert_eq!(left.published["result"], "failed");
    let reason = left.published["reason"].as_str().unwrap();
    assert!(
        reason.starts_with("could not read the answer of titles place: "),
        "{reason}"
    );
}

#[test]
fn a_reason_has_no_name_of_a_file() {
    let (bench, _end) = bench();
    let video = bench.root.path().join("A/a.mkv");

    let left = bench.left_by(bench.tool(&format!(
        "echo 'titles: {}: no such file' >&2; exit 1",
        video.display()
    )));

    let reason = left.published["reason"].as_str().unwrap();
    assert!(
        reason.starts_with("titles: path:") && !reason.contains("a.mkv"),
        "{reason}"
    );
    let lines = bench.lines.take();
    assert!(
        !lines.iter().any(|line| line.contains("a.mkv")),
        "{lines:?}"
    );
}

#[test]
fn a_run_that_is_stopped_says_nothing() {
    let (bench, end) = bench();
    let tool = bench.tool("touch started; exec sleep 600");
    let started = bench.scratch.path().join("started");
    let before = bench.marks();
    let (program, root) = (&bench.program, bench.root.path());
    std::thread::scope(|scope| {
        let placed = scope.spawn(|| place(program, root, tool));
        while !started.exists() {
            std::thread::yield_now();
        }
        drop(end);

        let error = placed.join().unwrap().unwrap_err();

        assert_eq!(error, "the container was told to stop");
    });
    let connection = bench.database.connect();
    let finished: i64 = connection
        .query_row("SELECT finished FROM runs", [], |row| row.get(0))
        .unwrap();
    assert_eq!(finished, 0);
    assert_eq!(bench.marks(), before);
}

// Another release can have written such a name into the catalog. The walk leaves the file out.
#[test]
fn a_video_with_a_name_that_is_not_utf_8_is_left_out() {
    let (bench, _end) = bench();
    bench
        .database
        .connect()
        .execute_batch(
            "INSERT INTO files (library, path, type, role, present) VALUES
               ('house/films', CAST(X'46E92E6D6B76' AS TEXT), 'video', 'primary', 1);
             INSERT INTO attempts (library, item, concern, at, result) VALUES
               ('house/films', CAST(X'46E92E6D6B76' AS TEXT), 'titles', 940000000, 'found');
             INSERT INTO marks (library, path, ordinal, kind, start_ms, source, confidence) VALUES
               ('house/films', CAST(X'46E92E6D6B76' AS TEXT), -3, 'credits-placement', 1, 'titles', 0.9);",
        )
        .unwrap();

    let left = bench.left_by(bench.tool("cat answers"));

    assert_eq!(left.published["result"], "placed");
    assert_eq!(left.published["readings"], 4);
    assert_eq!(left.published["placements"], 2);
}
