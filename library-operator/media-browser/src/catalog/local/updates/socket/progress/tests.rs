use std::fs;
use std::io::Write;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::PathBuf;
use std::sync::{Arc, mpsc};
use std::time::Duration;

use rusqlite::Connection;
use tempfile::TempDir;

use super::{File, Row, TABLES};
use crate::catalog::local::LocalCatalog;
use crate::catalog::{Change, Source};

const DEADLINE: Duration = Duration::from_secs(10);

const SCHEMA: &str = concat!(
    env!("CARGO_MANIFEST_DIR"),
    "/../corrosion/progress-schema/progress.sql"
);

// The volume of a Database with the progress store. Its triggers note each edit
// as those of the agent do, with the key that the schema gives each table.
struct Volume {
    dir: TempDir,
    writer: Connection,
    agent: UnixListener,
}

impl Volume {
    fn new() -> Self {
        let dir = TempDir::new().unwrap();
        let writer = Connection::open(dir.path().join("database.sqlite")).unwrap();
        writer
            .execute_batch(&fs::read_to_string(SCHEMA).unwrap())
            .unwrap();
        writer
            .execute_batch(
                "PRAGMA journal_mode = WAL;
                 CREATE TABLE liken_state (site INTEGER NOT NULL, seq INTEGER NOT NULL);
                 INSERT INTO liken_state VALUES (7, 0);",
            )
            .unwrap();
        for (table, _) in TABLES {
            let key = key_of(&writer, table);
            let columns = key.join(", ");
            let mut triggers = String::new();
            for (event, row, dead) in [
                ("INSERT", "new", 0),
                ("UPDATE", "new", 0),
                ("DELETE", "old", 1),
            ] {
                let values: Vec<String> = key.iter().map(|name| format!("{row}.{name}")).collect();
                triggers += &format!(
                    "CREATE TRIGGER {table}_{event} AFTER {event} ON {table} BEGIN
                       UPDATE liken_state SET seq = seq + 1;
                       INSERT OR REPLACE INTO liken_sync_{table}
                         SELECT {}, seq, {dead} FROM liken_state;
                     END;",
                    values.join(", ")
                );
            }
            writer
                .execute_batch(&format!(
                    "CREATE TABLE liken_sync_{table} ({columns}, liken_seq INTEGER NOT NULL,
                       liken_dead INTEGER NOT NULL, PRIMARY KEY ({columns}));
                     {triggers}"
                ))
                .unwrap();
        }
        let agent = UnixListener::bind(dir.path().join("notify.sock")).unwrap();
        Self { dir, writer, agent }
    }

    fn database(&self) -> PathBuf {
        self.dir.path().join("database.sqlite")
    }

    fn edit(&self, statements: &str) {
        self.writer.execute_batch(statements).unwrap();
    }

    fn accept(&self) -> UnixStream {
        let (mut stream, _) = self.agent.accept().unwrap();
        say(&mut stream);
        stream
    }
}

fn key_of(writer: &Connection, table: &str) -> Vec<String> {
    writer
        .prepare("SELECT name FROM pragma_table_info(?1) WHERE pk > 0 ORDER BY pk")
        .unwrap()
        .query_map([table], |row| row.get(0))
        .unwrap()
        .collect::<rusqlite::Result<_>>()
        .unwrap()
}

fn say(stream: &mut UnixStream) {
    stream
        .write_all(b"{\"changed\": 1, \"site\": \"7\"}\n")
        .unwrap();
}

fn play(name: &str, removed: Option<&str>) -> Row {
    Row::Play {
        play: name.into(),
        removed: removed.map(Into::into),
    }
}

#[test]
fn the_file_names_the_plays_and_the_presses_that_changed() {
    let volume = Volume::new();
    volume.edit("INSERT INTO plays (play) VALUES ('before')");
    let mut file = File::new(volume.database());
    assert_eq!(file.rows(), None, "the first read knows no earlier state");
    assert_eq!(file.rows(), Some(vec![]));

    volume.edit(
        "INSERT INTO plays (play) VALUES ('one');
         INSERT INTO play_people VALUES ('one', 'person-a'), ('two', 'person-b');
         DELETE FROM play_people WHERE play = 'two';
         INSERT INTO play_aliases (play, provider, id) VALUES ('three', 'tmdb', '7001');
         INSERT INTO recommendations (recommendation) VALUES ('press');
         INSERT INTO recommendation_people (recommendation, recommender, recipient)
           VALUES ('press', 'person-a', 'person-b');",
    );

    assert_eq!(
        file.rows(),
        Some(vec![
            play("one", None),
            play("one", None),
            play("two", Some("person-b")),
            play("three", None),
            Row::Press {
                press: "press".into(),
                people: vec![]
            },
            Row::Press {
                press: "press".into(),
                people: vec!["person-a".into(), "person-b".into()]
            },
        ])
    );
    assert_eq!(file.rows(), Some(vec![]));

    volume.edit(
        "UPDATE plays SET position = 7 WHERE play = 'before'; DELETE FROM plays WHERE play = 'one'",
    );
    assert_eq!(
        file.rows(),
        Some(vec![play("before", None), play("one", None)])
    );
}

// Another copy counts its changes in another way.
#[test]
fn another_copy_and_a_file_that_cannot_be_read_name_nothing() {
    let volume = Volume::new();
    let mut file = File::new(volume.database());
    file.rows();

    volume.edit("UPDATE liken_state SET site = 8");
    assert_eq!(file.rows(), None);
    assert_eq!(file.rows(), Some(vec![]));

    volume.edit("ALTER TABLE liken_state RENAME TO away");
    assert_eq!(file.rows(), None);
    volume.edit("ALTER TABLE away RENAME TO liken_state");
    assert_eq!(file.rows(), None);
    volume.edit("INSERT INTO plays (play) VALUES ('one')");
    assert_eq!(file.rows(), Some(vec![play("one", None)]));
}

// The source over an empty catalog and the volume, with a waker that a test can
// wait for.
fn source(volume: &Volume) -> (LocalCatalog, mpsc::Receiver<()>) {
    let mut source = LocalCatalog::new(volume.dir.path().join("catalog.db"), "http://127.0.0.1:1")
        .with_progress_beside(volume.database(), volume.dir.path().join("notify.sock"));
    let (sender, receiver) = mpsc::channel();
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    (source, receiver)
}

#[test]
fn an_edit_names_its_play_and_wakes_the_loop() {
    let volume = Volume::new();
    let (mut source, woken) = source(&volume);
    let mut agent = volume.accept();

    volume.edit("INSERT INTO play_people VALUES ('one', 'person-a')");
    say(&mut agent);
    woken.recv_timeout(DEADLINE).unwrap();

    let named = source.shared.take_touched();
    assert_eq!(named.keys().collect::<Vec<_>>(), ["one"]);
    assert_eq!(source.changed(), Change::None);
}

#[test]
fn a_new_copy_marks_all_progress_and_no_catalog() {
    let volume = Volume::new();
    let (mut source, woken) = source(&volume);
    let mut agent = volume.accept();

    volume.edit("UPDATE liken_state SET site = 8");
    say(&mut agent);
    woken.recv_timeout(DEADLINE).unwrap();

    assert_eq!(source.changed(), Change::Progress);
}

// The agent restarts with its pod, and the file still says what was edited in
// between.
#[test]
fn an_edit_while_the_agent_is_away_is_named_when_it_is_back() {
    let volume = Volume::new();
    let (source, woken) = source(&volume);
    drop(volume.accept());

    volume.edit("INSERT INTO recommendations (recommendation) VALUES ('press')");
    let _agent = volume.accept();
    woken.recv_timeout(DEADLINE).unwrap();

    let named = source.shared.take_recommended();
    assert_eq!(named.keys().collect::<Vec<_>>(), ["press"]);
}
