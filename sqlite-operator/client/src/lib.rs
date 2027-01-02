//! The client of a `Database` of sqlite-operator.
//!
//! The volume of a `Database` has the file `database.sqlite` and the socket
//! `notify.sock`. A program writes the file itself, and the triggers in it
//! record each edit. The agent of the node brings the edits to the other
//! nodes, and says on the socket when they are safe there.
//!
//! [`Store`] is the whole of it: [`Store::write`] and [`Store::read`] are the
//! transactions, [`Store::until_durable`] waits until other nodes have a write
//! and writes it again where that is needed, and [`Store::changes`] says when
//! somebody else wrote. [`Agent`] is the socket alone.
//!
//! Every call that can wait takes an [`Until`], which has a deadline and ends
//! when the program is told to stop. Nothing here is async.
//!
//! ```no_run
//! use std::{path::Path, time::Duration};
//! use sqlite_client::{Error, Options, Stop, Store, Written};
//!
//! fn save(store: &Store, id: &str, position: i64) -> Result<Written, Error> {
//!     let written = store.write(|c| {
//!         c.prepare_cached(
//!             "INSERT INTO plays (id, position) VALUES (?1, ?2)
//!              ON CONFLICT (id) DO UPDATE SET position = excluded.position
//!              WHERE excluded.position > position",
//!         )?
//!         .execute((id, position))?;
//!         Ok(())
//!     })?;
//!     Ok(written.1)
//! }
//!
//! # fn main() -> Result<(), Box<dyn std::error::Error>> {
//! let store = Store::open("the progress store", Path::new("/data"), Options::default())?;
//! let (stop, id) = (Stop::new()?, "film-1");
//! let written = save(&store, id, 90)?;
//! store.until_durable(
//!     &written,
//!     &|row| row.table == "plays" && row.key == [id],
//!     |_| save(&store, id, 90),
//!     &stop.within(Duration::from_secs(10)),
//! )?;
//! # Ok(())
//! # }
//! ```

mod agent;
mod changes;
mod connection;
mod durable;
mod edits;
mod error;
mod paced;
mod readers;
mod stop;
mod store;
mod writer;

pub use agent::{Agent, Doubts, Follow};
pub use changes::{Changes, News};
pub use durable::WriteAgain;
pub use edits::{Cursor, Row, Written};
pub use error::{Cause, Ended, Error};
pub use paced::Paced;
pub use rusqlite;
pub use stop::{Stop, Until};
pub use store::{FILE, Options, SOCKET, Store};
pub use writer::Writer;
