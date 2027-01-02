use std::collections::BTreeMap;
use std::io::Cursor;
use std::path::PathBuf;

use std::time::UNIX_EPOCH;

use mqtt_client::fake_broker::{FakeBroker, Sent};
use serde::Deserialize;
use sqlite_clienttest::Database;

use super::webhooks::tests::{Asked, receiver_of};
use super::*;
use crate::catalog::DATABASE_VARIABLE;
use crate::clock::Clock;
use crate::ending::{EndNow, Ending};
use crate::http::{Request, Response};
use crate::log::Lines;

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");
/// When each recorded run happened: the first second of 2000.
pub(super) const THEN: u64 = 946_684_800;

/// A run of the Go program, as `record_close_test.go` wrote it.
#[derive(Deserialize)]
pub(super) struct Recorded {
    pub environment: BTreeMap<String, String>,
    rows: Option<Vec<String>>,
    notes: BTreeMap<String, String>,
    pub receivers: Option<BTreeMap<String, Vec<String>>>,
    pub after: BTreeMap<String, Vec<String>>,
    pub requests: BTreeMap<String, Vec<String>>,
    body: String,
    messages: BTreeMap<String, String>,
    log: Vec<String>,
}

/// A program with a catalog and a phases volume of its own.
pub(super) struct Opened {
    pub program: Program,
    pub database: Database,
    pub phases: tempfile::TempDir,
    pub lines: Lines,
    _end: EndNow,
}

pub(super) fn opened(environment: &[(&str, &str)], rows: &str) -> Opened {
    let (database, phases) = (Database::new(SCHEMA), tempfile::tempdir().unwrap());
    database.connect().execute_batch(rows).unwrap();
    let (ending, end) = Ending::by_hand().unwrap();
    let (log, lines) = Log::in_memory();
    let mut all = BTreeMap::from([
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_NAME", "films"),
        ("LIBRARY_KIND", "movies"),
        ("LIBRARY_WORKER", "enrich"),
        ("LIBRARY_CONTAINER", "close"),
        ("JOB_NAME", "films-walk-1"),
        (DATABASE_VARIABLE, database.dir().to_str().unwrap()),
        (PHASES_VARIABLE, phases.path().to_str().unwrap()),
    ]);
    all.extend(environment.iter().copied());
    let owned = all
        .into_iter()
        .map(|(name, value)| (name.to_owned(), value.to_owned()));
    let program = Program {
        environment: owned.collect(),
        log,
        ending,
        clock: Clock::by_hand(UNIX_EPOCH + Duration::from_secs(THEN)),
    };
    Opened {
        program,
        database,
        phases,
        lines,
        _end: end,
    }
}

impl Recorded {
    fn opened(&self, bus: &str) -> Opened {
        let mut environment = self.environment.clone();
        environment.insert("LIBRARY_BUS_ADDRESS".to_owned(), bus.to_owned());
        // A list that was not recorded finds no broker, and must not wait for long.
        environment.insert(HANDOFF_VARIABLE.to_owned(), "10s".to_owned());
        let environment: Vec<_> = environment
            .iter()
            .map(|(name, value)| (name.as_str(), value.as_str()))
            .collect();
        let rows = self.rows.iter().flatten().map(|row| format!("{row};\n"));
        let rows = format!("BEGIN;\n{}COMMIT;", rows.collect::<String>());
        let opened = opened(&environment, &rows);
        for (name, note) in &self.notes {
            std::fs::write(opened.phases.path().join(name), note).unwrap();
        }
        opened
    }
}

/// The repository's runs, or those in the folder that `RECORDED_FROM` names.
fn recorded() -> Vec<(PathBuf, Recorded)> {
    let held = concat!(env!("CARGO_MANIFEST_DIR"), "/testdata/close");
    let from = std::env::var_os("RECORDED_FROM").map_or_else(|| PathBuf::from(held), PathBuf::from);
    let files = std::fs::read_dir(from).unwrap();
    let read = |path: PathBuf| {
        let run = serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
        (path, run)
    };
    files.map(|file| read(file.unwrap().path())).collect()
}

/// Every row of a table as the recorded ones are.
fn rows(database: &Database, table: &str) -> Vec<String> {
    let connection = database.connect();
    let texts = |sql: &str| -> Vec<String> {
        let mut statement = connection.prepare(sql).unwrap();
        let rows = statement.query_map([], |row| row.get(0)).unwrap();
        rows.collect::<Result<_, _>>().unwrap()
    };
    let columns = texts(&format!(
        "SELECT 'quote(' || name || ')' FROM pragma_table_info('{table}') ORDER BY cid"
    ));
    let keys = texts(&format!(
        "SELECT name FROM pragma_table_info('{table}') WHERE pk > 0 ORDER BY cid"
    ));
    texts(&format!(
        "SELECT {} FROM {table} ORDER BY {}",
        columns.join(" || ',' || "),
        keys.join(", ")
    ))
}

/// The run of the webhooks without when it ended and without the reasons of the client, which has
/// other words for them.
pub(super) fn without_reasons(row: &str) -> String {
    let parts = row
        .split("; ")
        .map(|part| match part.split_once("sending the request: ") {
            Some((before, _)) => before.to_owned(),
            None => part.to_owned(),
        });
    parts.collect::<Vec<_>>().join("; ")
}

/// Takes the messages of some lists, each in a connection of its own.
fn messages_of(broker: &FakeBroker, lists: usize) -> BTreeMap<String, String> {
    let mut messages = BTreeMap::new();
    for _ in 0..lists {
        let mut session = broker.accept();
        loop {
            let message = session.next_message().unwrap();
            let is_last = message.topic.ends_with("/count");
            let payload = String::from_utf8(message.payload).unwrap();
            messages.insert(message.topic, payload);
            if is_last {
                break;
            }
        }
        // A broker closes the connection when the client says that it goes.
        assert!(matches!(session.sent(), Some(Sent::Disconnect)));
    }
    messages
}

#[test]
fn a_run_leaves_what_was_recorded() {
    for (path, run) in recorded() {
        let name = path.display();
        let broker = FakeBroker::new();
        let opened = run.opened(&broker.address());
        let asked = Asked::default();
        let has_many = run
            .receivers
            .as_ref()
            .is_some_and(|receivers| receivers.len() > 1);
        let lists = run
            .messages
            .keys()
            .filter(|topic| topic.ends_with("/count"))
            .count();
        let messages = std::thread::scope(|threads| {
            let messages = threads.spawn(move || messages_of(&broker, lists));
            let receivers = run.receivers.clone().unwrap_or_default();
            super::run(&opened.program, &receiver_of(&asked, &receivers)).unwrap();
            messages.join().unwrap()
        });
        assert_eq!(messages, run.messages, "{name}");
        let document = std::fs::read_to_string(opened.phases.path().join("webhook-body.json"));
        assert!(
            document.unwrap_or_default() == run.body,
            "{name}: the document differs"
        );

        // Receivers that share the clock of a test take each other's time.
        let is_told = |row: &String| !row.contains("'webhooks'");
        for (table, recorded) in &run.after {
            let mut held = rows(&opened.database, table);
            let mut recorded = recorded.clone();
            if has_many {
                held.retain(is_told);
                recorded.retain(is_told);
            }
            let plain = |rows: Vec<String>| {
                rows.iter()
                    .map(|row| without_reasons(row))
                    .collect::<Vec<_>>()
            };
            assert_eq!(plain(held), plain(recorded), "{name}: {table}");
        }
        let lines = opened.lines.take();
        if !has_many {
            assert_eq!(lines.join("\n"), run.log.join("\n"), "{name}");
            assert_eq!(
                asked.requests(),
                super::webhooks::tests::plain(&run.requests),
                "{name}"
            );
        }
    }
}

fn nobody(_: &Request) -> Result<Response, String> {
    Err("nobody is there".to_owned())
}

#[test]
fn the_failures_of_the_phases_are_in_the_run() {
    let opened = opened(
        &[
            ("LIBRARY_PHASE_NEEDS", "scan,probe"),
            ("LIBRARY_WORK_LISTS", "titles,nonsense"),
        ],
        "INSERT INTO tallies (library, worker, job, started) VALUES ('house/films', 'enrich', 'old', 1);",
    );
    let why = "reading \"/library/Film (1982)/a.mkv\" failed";
    std::fs::write(opened.phases.path().join("scan.failed"), why).unwrap();
    std::fs::write(opened.phases.path().join("probe.done"), "").unwrap();
    super::run(&opened.program, &nobody).unwrap();
    let runs = rows(&opened.database, "runs");
    assert!(
        runs.len() == 1
            && runs[0].contains("path:")
            && !runs[0].contains("Film")
            && runs[0].contains("the nonsense work list: there is no fact nonsense"),
        "{runs:?}"
    );
    assert!(rows(&opened.database, "tallies").is_empty());
}

#[test]
fn a_run_that_is_told_to_stop_is_not_finished() {
    let Opened {
        program,
        database,
        phases,
        lines,
        _end,
    } = opened(&[("LIBRARY_PHASE_NEEDS", "scan")], "");
    drop(_end);
    let error = super::run(&program, &nobody).unwrap_err();
    assert!(error.starts_with("the library job failed: "), "{error}");
    assert!(
        rows(&database, "runs")
            .iter()
            .all(|run| run.contains(",0,0,0,"))
    );
    drop((phases, lines));
}

#[test]
fn a_step_that_fails_is_told_and_the_others_go_on() {
    let opened = opened(
        &[("LIBRARY_PHASES", "")],
        "DROP TABLE genres; DROP TABLE tallies; ALTER TABLE movies RENAME COLUMN set_id TO other;",
    );
    super::run(&opened.program, &nobody).unwrap();
    let lines = opened.lines.take();
    let told = [
        "sweep the tallies",
        "derive the sets",
        "derive the mark estimates",
    ];
    for (line, what) in lines.iter().zip(told) {
        assert!(
            line.contains(&format!("could not {what} of house/films: ")),
            "{line}"
        );
    }
    let runs = rows(&opened.database, "runs");
    assert!(
        runs[0].contains("the sets: ") && runs[0].contains("; the mark estimates: "),
        "{runs:?}"
    );
}

#[test]
fn a_name_that_is_not_utf_8_costs_its_own_row_alone() {
    let (good, bad) = ("'Kestrel/a.mkv'", "CAST(x'4B6573742F62E92E6D6B76' AS TEXT)");
    let rows_of = |path: &str| {
        format!(
            "INSERT INTO files (library, path, type, role, size_bytes, duration_ms, \
             credits_chapter_ms, video_codec, present) \
             VALUES ('house/films', {path}, 'video', 'primary', 5, 6000000, 5900000, 'hevc', 1); \
             INSERT INTO file_items (library, path, item) \
             VALUES ('house/films', {path}, 'movie:tmdb:1');"
        )
    };
    let film = "INSERT INTO movies (library, id, path, title) \
         VALUES ('house/films', 'movie:tmdb:1', 'Kestrel', 'Kestrel');";
    let environment = [("LIBRARY_WEBHOOKS", r#"["http://one.test/"]"#)];
    let opened = opened(
        &environment,
        &[film, &rows_of(good), &rows_of(bad)].concat(),
    );
    std::fs::write(opened.phases.path().join("videos-before.json"), "{}").unwrap();
    super::run(&opened.program, &|_: &Request| Ok(answer(204, None))).unwrap();

    assert_eq!(rows(&opened.database, "marks").len(), 1);
    let document = std::fs::read(opened.phases.path().join("webhook-body.json")).unwrap();
    let document: serde_json::Value = serde_json::from_slice(&document).unwrap();
    assert_eq!(document["titles"][0]["files"].as_array().unwrap().len(), 1);
    let lines = opened.lines.take().join("\n");
    assert!(
        lines.contains("they have names that are not UTF-8"),
        "{lines}"
    );
    assert!(
        lines.contains("posted 1 title to 1 webhook, and 0 refused it"),
        "{lines}"
    );
}

#[test]
fn a_container_without_a_catalog_fails() {
    let program = opened(&[(DATABASE_VARIABLE, "")], "").program;
    assert!(
        (MODE.run)(&program)
            .unwrap_err()
            .contains(DATABASE_VARIABLE)
    );
}

#[test]
fn the_root_is_below_the_volume() {
    for (root, folder) in [
        ("", "/library"),
        ("/", "/library"),
        ("/films", "/library/films"),
        ("films/./new/", "/library/films/new"),
        ("films/../..", "/library"),
    ] {
        assert_eq!(root_of(root), Path::new(folder), "{root}");
    }
}

/// An answer without a text.
pub(super) fn answer(status: u16, location: Option<&str>) -> Response {
    Response {
        status,
        headers: location
            .map(|to| ("location".to_owned(), to.to_owned()))
            .into_iter()
            .collect(),
        body: Box::new(Cursor::new("")),
    }
}
