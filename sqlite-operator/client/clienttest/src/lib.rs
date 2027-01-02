//! A `Database` of sqlite-operator for the tests of a program: the file, as the
//! operator's own store makes it, and a fake of the agent on its socket.
//!
//! The SQL for the file is recorded. In Go, the package `store/storedump` of
//! sqlite-operator writes it from a schema, and a test beside the schema keeps
//! the recorded file current.

mod agent;
mod lines;

use std::path::Path;

use rusqlite::Connection;
use tempfile::TempDir;

pub use agent::Agent;

/// The volume of a `Database`, in a directory that goes away with this value.
#[derive(Debug)]
pub struct Database {
    // The agent ends first, while its socket is still there.
    agent: Agent,
    dir: TempDir,
}

impl Database {
    /// Makes the file from its SQL, and starts the fake. A mistake in the SQL
    /// ends the test.
    pub fn new(sql: &str) -> Self {
        let dir = tempfile::tempdir().expect("the test needs a directory");
        let file = dir.path().join("database.sqlite");
        let connection = Connection::open(&file).expect("the test needs a file");
        // Each statement is a transaction, and to wait for the disk after each
        // one takes seconds on a busy machine. This holds for this connection
        // alone.
        connection
            .pragma_update(None, "synchronous", "off")
            .expect("the connection takes the setting");
        connection
            .execute_batch(sql)
            .expect("the SQL of a copy makes a copy");
        connection.close().expect("the copy closes");
        let agent = Agent::of_file(&dir.path().join("notify.sock"), &file);
        Self { agent, dir }
    }

    /// The directory that a pod has the volume at.
    pub fn dir(&self) -> &Path {
        self.dir.path()
    }

    pub fn agent(&self) -> &Agent {
        &self.agent
    }

    /// A connection of somebody else, such as another pod of the node.
    pub fn connect(&self) -> Connection {
        Connection::open(self.dir.path().join("database.sqlite")).expect("the copy opens")
    }
}
