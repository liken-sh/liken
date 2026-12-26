use std::io::Write;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::PathBuf;
use std::sync::atomic::Ordering;
use std::sync::{Arc, mpsc};
use std::time::Duration;

use rusqlite::Connection;
use tempfile::TempDir;

use super::{Changes, File, PAGE_TABLES, State, follow, says_changed};
use crate::catalog::local::clock::Manual;
use crate::catalog::local::updates::Shared;
use crate::catalog::local::{Dialogue, LocalCatalog};
use crate::catalog::{Change, Source};

const DEADLINE: Duration = Duration::from_secs(10);

// The volume of a Database: the file with the tables that the thread reads, and
// a listener in place of the agent.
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
            .execute_batch(
                "PRAGMA journal_mode = WAL;
                 CREATE TABLE liken_state (site INTEGER NOT NULL, seq INTEGER NOT NULL);
                 INSERT INTO liken_state VALUES (7, 0);",
            )
            .unwrap();
        for table in PAGE_TABLES.iter().chain(&["dialogue"]) {
            writer
                .execute_batch(&format!(
                    "CREATE TABLE liken_sync_{table} (liken_seq INTEGER NOT NULL);"
                ))
                .unwrap();
        }
        let agent = UnixListener::bind(dir.path().join("notify.sock")).unwrap();
        Self { dir, writer, agent }
    }

    fn database(&self) -> PathBuf {
        self.dir.path().join("database.sqlite")
    }

    fn socket(&self) -> PathBuf {
        self.dir.path().join("notify.sock")
    }

    // An edit of one row, as the triggers of the file note it.
    fn edit(&self, table: &str) {
        self.writer
            .execute_batch(&format!(
                "BEGIN; UPDATE liken_state SET seq = seq + 1;
                 INSERT INTO liken_sync_{table} SELECT seq FROM liken_state; COMMIT;"
            ))
            .unwrap();
    }

    fn file(&self) -> File {
        File {
            database: self.database(),
            connection: None,
            seen: None,
        }
    }

    fn accept(&self) -> UnixStream {
        let (mut stream, _) = self.agent.accept().unwrap();
        say(&mut stream);
        stream
    }
}

fn say(stream: &mut UnixStream) {
    stream
        .write_all(b"{\"changed\": 1, \"site\": \"7\"}\n")
        .unwrap();
}

// A source with a waker that a test can wait for.
fn woken(source: &mut LocalCatalog) -> mpsc::Receiver<()> {
    let (sender, receiver) = mpsc::channel();
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    receiver
}

fn everything() -> Changes {
    Changes {
        pages: PAGE_TABLES.to_vec(),
        dialogue: true,
    }
}

#[test]
fn the_file_says_which_tables_changed() {
    let volume = Volume::new();
    let mut file = volume.file();
    assert_eq!(file.changes(), everything());

    volume.edit("series");
    volume.edit("dialogue");
    volume.edit("series");

    assert_eq!(
        file.changes(),
        Changes {
            pages: vec!["series"],
            dialogue: true
        }
    );
    assert_eq!(
        file.changes(),
        Changes {
            pages: Vec::new(),
            dialogue: false
        }
    );
}

#[test]
fn another_copy_can_differ_in_every_table() {
    let volume = Volume::new();
    let mut file = volume.file();
    file.changes();

    volume
        .writer
        .execute("UPDATE liken_state SET site = 8", [])
        .unwrap();

    assert_eq!(file.changes(), everything());
    assert_eq!(file.seen, Some(State { site: 8, seq: 0 }));
}

#[test]
fn a_file_that_cannot_be_read_can_have_any_change() {
    let volume = Volume::new();
    let mut file = volume.file();
    file.changes();
    volume
        .writer
        .execute("ALTER TABLE liken_state RENAME TO away", [])
        .unwrap();

    assert_eq!(file.changes(), everything());

    volume
        .writer
        .execute("ALTER TABLE away RENAME TO liken_state", [])
        .unwrap();
    assert_eq!(file.changes(), everything());
    volume.edit("movies");
    assert_eq!(file.changes().pages, ["movies"]);
}

#[test]
fn only_the_changed_line_says_that_the_file_changed() {
    for (line, want) in [
        ("{\"changed\": 4, \"site\": \"7\"}\n", true),
        ("{\"error\": {\"reason\": \"TooManyClients\"}}\n", false),
        ("not json\n", false),
    ] {
        assert_eq!(says_changed(line), want, "{line}");
    }
}

#[test]
fn an_edit_marks_the_catalog_and_wakes_the_loop() {
    let volume = Volume::new();
    let mut source = LocalCatalog::beside(volume.database(), volume.socket());
    let receiver = woken(&mut source);
    let mut agent = volume.accept();

    volume.edit("movies");
    say(&mut agent);
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(source.changed(), Change::Catalog);
    assert_eq!(source.changed(), Change::None);
    assert_eq!(*source.shared.revision.lock().unwrap(), 1);
}

// The title index has nothing of a theme.
#[test]
fn an_edit_of_a_theme_leaves_the_title_index_alone() {
    let volume = Volume::new();
    let mut source = LocalCatalog::beside(volume.database(), volume.socket());
    let receiver = woken(&mut source);
    let mut agent = volume.accept();

    volume.edit("themes");
    say(&mut agent);
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(source.changed(), Change::Catalog);
    assert_eq!(*source.shared.revision.lock().unwrap(), 0);
}

// An operator that reads the text out of a library's videos writes a row
// every few seconds for hours. The rows change nothing that a page draws and
// nothing that the title index has, so they reach the dialogue index alone.
#[test]
fn an_edit_of_the_dialogue_marks_the_dialogue_alone() {
    let volume = Volume::new();
    let mut source =
        LocalCatalog::beside(volume.database(), volume.socket()).with_dialogue(Dialogue {
            index: volume.dir.path().join("dialogue.db"),
            roots: Vec::new(),
            languages: Vec::new(),
            reserve: 0,
        });
    let dialogue = source.dialogue_changes();
    let (sender, receiver) = mpsc::channel();
    *dialogue.wake.lock().unwrap() = Some(Arc::new(move || {
        let _ = sender.send(());
    }));
    let mut agent = volume.accept();

    volume.edit("dialogue");
    say(&mut agent);
    receiver.recv_timeout(DEADLINE).unwrap();

    assert_eq!(*dialogue.revision.lock().unwrap(), 1);
    assert_eq!(source.changed(), Change::None);
    assert_eq!(*source.shared.revision.lock().unwrap(), 0);
}

// The agent restarts with its pod. The next connection starts with `changed`,
// and the file still says what was edited in between.
#[test]
fn an_edit_while_the_agent_is_away_marks_the_catalog_when_it_is_back() {
    let volume = Volume::new();
    let shared = Arc::new(Shared::default());
    let (sender, receiver) = mpsc::channel();
    *shared.wake.lock().unwrap() = Some(Arc::new(move || {
        let _ = sender.send(());
    }));
    let _feed = follow(
        shared.clone(),
        volume.database(),
        volume.socket(),
        Manual::new(),
    );
    drop(volume.accept());

    volume.edit("episodes");
    let _agent = volume.accept();

    receiver.recv_timeout(DEADLINE).unwrap();
    assert!(shared.changed.load(Ordering::Acquire));
    shared.halt();
}
