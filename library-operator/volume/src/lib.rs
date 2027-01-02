//! The door to a media volume of library-operator.
//!
//! A volume holds films and series that nobody can replace, and other programs
//! write to it too. So every change goes through this crate, and each of its
//! functions refuses everything but the one thing that it is for:
//!
//! - [`Volume`] writes a file through a temporary one and a rename, and gives
//!   everything that it makes the owner of the folder around it.
//! - Each remove takes one kind of name only, and no function removes a path
//!   that the caller picked.
//! - [`Volume::update`] is for a file that is read, changed, and written again,
//!   while another writer can do the same.
//! - [`ledger`] and [`contributor`] have the files in `.liken/` and
//!   `.contributors/`. A file with a field that this version does not know is
//!   never written again, because the write would lose the field.
//!
//! [`franchise`] reads the file that a franchise has in its repository.
//!
//! The text of an error can have a path, and a path has a title. A program hides
//! it before it logs the error.

pub mod contributor;
mod error;
pub mod franchise;
pub mod identity;
pub mod ledger;
pub mod names;
pub mod orphans;
pub mod partials;
mod time;
mod write;
mod yaml;

pub use contributor::{BilledPerson, Billing, Contributor, content_hash, read_contributor};
pub use error::Error;
pub use identity::{change_time, earlier_file_at, identity_of, lazy_change_time, made_before};
pub use ledger::{Ids, Ledger, Names, read_ledger};
pub use names::{
    Kind, MOVIE_GROUPING_DEPTH, is_movie_title_folder, liken_folder_for, title_folder_of,
};
pub use orphans::{Orphan, OrphanKind, Sweep};
pub use time::Time;
pub use write::{NfoLock, Volume};
