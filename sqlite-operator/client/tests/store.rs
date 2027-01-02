//! A program and a copy that sqlite-operator's own store made, with its
//! triggers, and a fake agent.

use std::path::Path;
use std::sync::Arc;
use std::thread;
use std::time::Duration;

use sqlite_client::rusqlite::{self, Connection, params};
use sqlite_client::{
    Cursor, Ended, Error, FILE, Options, Row, Stop, Store, Until, Writer, Written,
};
use sqlite_clienttest::Database;

const SCHEMA: &str = include_str!("../testdata/example.sql");

fn database() -> Database {
    Database::new(SCHEMA)
}

fn open(database: &Database) -> Store {
    Store::open("the progress store", database.dir(), Options::default()).unwrap()
}

// A deadline that no test reaches unless it fails.
fn soon() -> Until {
    Stop::new().unwrap().within(Duration::from_secs(20))
}

fn save(c: &Connection, film: &str, position: i64) -> Result<(), Error> {
    c.prepare_cached(
        "INSERT INTO plays (id, position) VALUES (?1, ?2) ON CONFLICT (id) DO UPDATE
         SET position = excluded.position WHERE position IS NOT excluded.position",
    )?
    .execute(params![film, position])?;
    Ok(())
}

fn saved(store: &Store, film: &str, position: i64) -> Written {
    store.write(|c| save(c, film, position)).unwrap().1
}

fn films(store: &Store) -> Vec<(String, i64)> {
    let read = |c: &Connection| {
        let mut query = c.prepare_cached("SELECT id, position FROM plays ORDER BY id")?;
        let rows = query.query_map([], |row| Ok((row.get(0)?, row.get(1)?)))?;
        Ok(rows.collect::<rusqlite::Result<_>>()?)
    };
    store.read(read).unwrap().0
}

fn film(id: &str, position: i64) -> (String, i64) {
    (id.into(), position)
}

fn all(_: &Row) -> bool {
    true
}

#[test]
fn a_write_has_the_name_of_its_edits() {
    let (database, held) = (database(), Options::default());
    let store = Store::open("the progress store", database.dir(), held).unwrap();

    let ((), first) = store
        .write(|c| save(c, "film-1", 1).and_then(|()| save(c, "film-2", 1)))
        .unwrap();
    let same = saved(&store, "film-1", 1);
    let later = saved(&store, "film-1", 2);

    assert_eq!((first.from, first.through), (0, 2));
    assert_eq!((same.from, same.through), (2, 2));
    assert_eq!((later.from, later.through), (2, 3));
    assert_eq!(first.site, later.site);
    let integrity: String = database
        .connect()
        .query_row("PRAGMA integrity_check", [], |row| row.get(0))
        .unwrap();
    assert_eq!(integrity, "ok");
}

#[test]
fn a_write_that_fails_leaves_nothing() {
    let database = database();
    let store = open(&database);

    let failed = store
        .write(|c| {
            save(c, "film-1", 1)?;
            c.execute(
                "INSERT INTO plays (id, position) VALUES ('a secret', NULL)",
                [],
            )?;
            Ok(())
        })
        .unwrap_err();
    let refused = store
        .write(|c| {
            save(c, "film-2", 1)?;
            Err::<(), _>(Error::other("the film is not in the catalog"))
        })
        .unwrap_err();
    saved(&store, "film-3", 1);

    let text = failed.to_string();
    assert!(
        text.starts_with("writing to the progress store: "),
        "{text}"
    );
    assert!(!text.contains("secret"), "{text}");
    assert_eq!(
        refused.to_string(),
        "writing to the progress store: the film is not in the catalog"
    );
    assert_eq!(films(&store), [film("film-3", 1)]);
}

#[test]
fn a_panic_in_a_write_or_a_read_does_no_harm() {
    let database = database();
    let store = open(&database);
    let (writing, reading) = (store.clone(), store.clone());

    let ends = [
        thread::spawn(move || {
            let _ = writing.write(|c| {
                save(c, "film-1", 1)?;
                panic!("a bug");
                #[expect(unreachable_code, reason = "it names the type of the answer")]
                Ok(())
            });
        })
        .join(),
        thread::spawn(move || {
            let _ = reading.read(|_| -> Result<(), Error> { panic!("a bug") });
        })
        .join(),
    ];

    assert!(ends.iter().all(Result::is_err));
    saved(&store, "film-2", 1);
    assert_eq!(films(&store), [film("film-2", 1)]);
}

#[test]
fn two_programs_write_one_file() {
    let database = database();
    let stores = [open(&database), open(&database)];

    thread::scope(|scope| {
        for (program, store) in stores.iter().enumerate() {
            scope.spawn(move || {
                for n in 0..25 {
                    saved(store, &format!("film-{program}-{n}"), n);
                }
            });
        }
    });

    assert_eq!(films(&stores[0]).len(), 50);
}

#[test]
fn a_program_makes_no_file() {
    let database = database();
    let wrong = database.dir().join("wrong");
    std::fs::create_dir(&wrong).unwrap();
    let attached = database.dir().join("marks.sqlite");

    let opened = Store::open("the progress store", &wrong, Options::default());
    let own = Writer::open(&attached, &[]);
    let with_attached = Store::open(
        "the progress store",
        database.dir(),
        Options {
            attach: Some(attached.clone()),
            ..Options::default()
        },
    );

    let text = opened.unwrap_err().to_string();
    assert!(text.starts_with("opening the progress store: "), "{text}");
    assert!(own.is_err() && with_attached.is_err());
    assert!(!wrong.join(FILE).exists() && !attached.exists());
}

fn log_size(dir: &Path) -> u64 {
    std::fs::metadata(dir.join(format!("{FILE}-wal"))).map_or(0, |log| log.len())
}

// The agent reads the log, and the last connection of a program must not take it
// away. In this test nobody else has the file open at the end.
#[test]
fn the_end_of_a_program_leaves_the_log() {
    let dir = tempfile::tempdir().unwrap();
    rusqlite::Connection::open(dir.path().join(FILE))
        .unwrap()
        .execute_batch(SCHEMA)
        .unwrap();
    let store = Store::open("the progress store", dir.path(), Options::default()).unwrap();
    saved(&store, "film-1", 1);
    films(&store);

    drop(store);

    assert!(log_size(dir.path()) > 0);
}

#[test]
fn a_read_can_join_another_file_and_cannot_write() {
    let database = database();
    let path = database.dir().join("marks.sqlite");
    std::fs::write(&path, "").unwrap();
    let marks = Writer::open(&path, &[("journal_mode", "WAL"), ("synchronous", "OFF")]).unwrap();
    marks
        .write(|c| {
            c.execute_batch(
                "CREATE TABLE seen (id TEXT PRIMARY KEY); INSERT INTO seen VALUES ('film-2')",
            )?;
            Ok(())
        })
        .unwrap();
    let options = Options {
        attach: Some(path),
        ..Options::default()
    };
    let store = Store::open("the progress store", database.dir(), options).unwrap();
    saved(&store, "film-1", 1);
    saved(&store, "film-2", 1);

    let (unseen, _) = store
        .read(|c| {
            let query = "SELECT id FROM plays WHERE id NOT IN (SELECT id FROM attached.seen)";
            Ok(c.query_row(query, [], |row| row.get::<_, String>(0))?)
        })
        .unwrap();
    let refused = store.read(|c| save(c, "film-3", 1)).unwrap_err();

    assert_eq!(unseen, "film-1");
    assert!(
        refused
            .to_string()
            .starts_with("reading the progress store: ")
    );
}

#[test]
fn a_read_waits_for_a_free_connection() {
    let database = database();
    let store = Arc::new(open(&database));
    let (began, wait) = std::sync::mpsc::channel();

    let second = thread::scope(|scope| {
        let first = Arc::clone(&store);
        scope.spawn(move || {
            first
                .read(|_| {
                    began.send(()).unwrap();
                    thread::sleep(Duration::from_millis(50));
                    Ok(())
                })
                .unwrap();
        });
        wait.recv().unwrap();
        films(&store)
    });

    assert!(second.is_empty());
}

#[test]
fn a_wait_ends_when_other_nodes_have_the_write() {
    let database = database();
    let store = open(&database);
    database.agent().hold();
    let written = saved(&store, "film-1", 1);

    thread::scope(|scope| {
        let waiting = scope.spawn(|| store.wait_durable(&written, &all, &soon()));
        let nothing = scope.spawn(|| store.wait_durable(&Written::default(), &all, &soon()));
        database.agent().until_open(2);
        database.agent().release();
        waiting.join().unwrap().unwrap();
        nothing.join().unwrap().unwrap();
    });
}

#[test]
fn a_wait_gives_up() {
    let database = database();
    let store = open(&database);
    database.agent().hold();
    let written = saved(&store, "film-1", 1);
    let stop = Stop::new().unwrap();

    let late = store.wait_durable(&written, &all, &stop.within(Duration::from_millis(20)));
    let stopped = thread::scope(|scope| {
        let waiting = scope.spawn(|| store.wait_durable(&written, &all, &stop.only()));
        database.agent().until_open(1);
        stop.stop();
        waiting.join().unwrap()
    });

    assert_eq!(late.unwrap_err().ended(), Some(Ended::Deadline));
    assert_eq!(stopped.unwrap_err().ended(), Some(Ended::Stopped));
    assert_eq!(films(&store), [film("film-1", 1)]);
}

#[test]
fn a_lost_row_is_written_again() {
    let database = database();
    let store = open(&database);
    let written = saved(&store, "film-1", 1);
    database
        .agent()
        .overwrite(written.through, "plays", &["film-1"]);
    let mut named = Vec::new();

    store
        .until_durable(
            &written,
            &|row| row.table == "plays",
            |rows| {
                named.extend_from_slice(rows);
                Ok(saved(&store, "film-1", 2))
            },
            &soon(),
        )
        .unwrap();

    assert_eq!(
        named,
        [Row {
            table: "plays".into(),
            key: vec!["film-1".into()]
        }]
    );
    assert_eq!(films(&store), [film("film-1", 2)]);
}

#[test]
fn another_copy_makes_the_program_write_again() {
    let database = database();
    let store = open(&database);
    let written = saved(&store, "film-1", 1);
    database.agent().change_site();
    let mut repeats = 0;

    let asked = store.wait_durable(&written, &all, &soon()).unwrap_err();
    let again = |_: &[Row]| {
        repeats += 1;
        Ok(saved(&store, "film-1", 1))
    };
    store.until_durable(&written, &all, again, &soon()).unwrap();

    assert!(
        asked
            .write_again()
            .is_some_and(sqlite_client::WriteAgain::another_copy)
    );
    assert_eq!(repeats, 1);
}

#[test]
fn a_damaged_row_of_another_program_is_no_reason_to_write_again() {
    let database = database();
    let store = open(&database);
    database.agent().doubt("plays", &["film-9"]);
    let written = saved(&store, "film-1", 1);

    store
        .wait_durable(&written.unchanged(), &|row| row.key == ["film-1"], &soon())
        .unwrap();
    let asked = store.wait_durable(&written.unchanged(), &all, &soon());

    assert_eq!(asked.unwrap_err().write_again().unwrap().rows.len(), 1);
}

#[test]
fn catching_up_says_which_copy_it_was() {
    let database = database();
    let store = open(&database);
    database.agent().hold();
    let site = saved(&store, "film-1", 1).site;

    let caught_up = thread::scope(|scope| {
        let waiting = scope.spawn(|| store.catch_up(&soon()));
        database.agent().until_open(1);
        // The copy becomes another one, so the program has to ask again.
        database.agent().change_site();
        database.agent().release();
        waiting.join().unwrap().unwrap()
    });

    assert_eq!(
        caught_up,
        Cursor {
            site: site + 1,
            seq: 1
        }
    );
}

#[test]
fn a_program_hears_of_changes_in_its_tables() {
    let database = database();
    let store = open(&database);
    saved(&store, "film-1", 1);
    let (_, seen) = store.read(|_| Ok(())).unwrap();
    let mut changes = store.changes(&["plays", "play_people"], seen);

    let first = changes.next(&soon()).unwrap();
    // Another pod writes, and this program hears of both writes at once.
    let other = open(&database);
    saved(&other, "film-2", 1);
    saved(&other, "film-3", 1);
    database.agent().changed();
    let second = changes.next(&soon()).unwrap();
    database.agent().changed();
    let silent = changes.next(&soon().within(Duration::from_millis(50)));

    assert!(first.first && first.tables.is_empty());
    assert_eq!(
        (second.first, second.tables, second.cursor.seq),
        (false, vec!["plays".to_owned()], 3)
    );
    assert_eq!(silent.unwrap_err().ended(), Some(Ended::Deadline));
}

// The agent says each change once, so a read that failed has to come again
// without another one.
#[test]
fn a_change_is_not_lost_when_its_read_fails() {
    let database = database();
    let store = open(&database);
    let mut changes = store.changes(&["plays"], Cursor::default());
    let rename = |from: &str, to: &str| {
        let sql = format!("ALTER TABLE {from} RENAME TO {to}");
        database.connect().execute_batch(&sql).unwrap();
    };

    rename("liken_sync_plays", "away");
    changes.next(&soon()).unwrap_err();
    rename("away", "liken_sync_plays");
    let first = changes
        .next(&soon().within(Duration::from_secs(2)))
        .unwrap();

    saved(&store, "film-1", 1);
    rename("liken_sync_plays", "away");
    database.agent().changed();
    changes.next(&soon()).unwrap_err();
    rename("away", "liken_sync_plays");
    let second = changes
        .next(&soon().within(Duration::from_secs(2)))
        .unwrap();

    assert!(first.first && first.tables.is_empty());
    assert_eq!(second.tables, ["plays"]);
}

#[test]
fn a_follower_of_no_table_hears_of_every_change() {
    let database = database();
    let store = open(&database);
    let mut changes = store.changes(&[], Cursor::default());

    let first = changes.next(&soon()).unwrap();
    saved(&store, "film-1", 1);
    database.agent().changed();
    let second = changes.next(&soon()).unwrap();

    assert!(first.first && !second.first);
    assert_eq!(second.cursor.seq, 1);
}

#[test]
fn every_row_of_another_copy_is_a_change() {
    let database = database();
    let store = open(&database);
    saved(&store, "film-1", 1);
    let (_, seen) = store.read(|_| Ok(())).unwrap();
    let mut changes = store.changes(&["plays", "play_people"], seen);
    changes.next(&soon()).unwrap();

    database.agent().change_site();
    let news = changes.next(&soon()).unwrap();

    assert_eq!(news.tables, ["plays"]);
}

#[test]
fn a_follower_survives_a_restart_of_the_agent() {
    let database = database();
    let store = open(&database);
    let mut changes = store.changes(&["plays"], Cursor::default());
    changes.next(&soon()).unwrap();

    database.agent().stop();
    saved(&store, "film-1", 1);
    database.agent().start();

    assert_eq!(changes.next(&soon()).unwrap().tables, ["plays"]);
}
