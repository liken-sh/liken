//! How a program opens a SQLite file.

use std::path::Path;
use std::time::Duration;

use rusqlite::config::DbConfig;
use rusqlite::{Connection, OpenFlags};

// The agent and the other pods of the node write the same file. SQLite lets in
// one writer at a time, and this is how long a write waits for its turn.
const TURN: Duration = Duration::from_secs(30);

// SQLite compiles the triggers of a table together with each statement that
// writes it, which takes about ten times as long as the write. So a connection
// keeps its statements. A catalog of films needs about 60. Some have as many
// placeholders as they have values, and each number of them is another text.
const KEPT_STATEMENTS: usize = 200;

/// Opens a file that is there. It never makes one: SQLite would make an empty
/// file at a wrong path, and the program would write where no agent looks.
pub(crate) fn open(path: &Path, pragmas: &[(&str, &str)]) -> rusqlite::Result<Connection> {
    let connection = Connection::open_with_flags(
        path,
        OpenFlags::SQLITE_OPEN_READ_WRITE | OpenFlags::SQLITE_OPEN_NO_MUTEX,
    )?;
    connection.busy_timeout(TURN)?;
    // The last connection that closes a file moves the log into it and deletes
    // the log. Nobody but the agent may do that to the log of a copy.
    connection.set_db_config(DbConfig::SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE, true)?;
    connection.set_prepared_statement_cache_capacity(KEPT_STATEMENTS);
    // An insert into a table with the triggers of sqlite-operator can need a
    // temporary file, and an image that is built from scratch has no /tmp.
    connection.pragma_update(None, "temp_store", "MEMORY")?;
    for (name, value) in pragmas {
        connection.pragma_update(None, name, value)?;
    }
    Ok(connection)
}
