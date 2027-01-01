//! The songs that people record in layers: the list of them, and the one that is open.

mod click;
mod deleted;
mod edits;
mod from_session;
mod help;
mod keys;
mod list;
mod name_field;
mod opened;
mod picture;
mod places;
mod rows;
mod sound;
pub mod take_chords;
mod typed;
pub mod writer;
mod writing;

pub use edits::SongEdit;
pub(crate) use list::songs_word;
pub use list::{SongChoice, open_sessions};
pub use name_field::NameField;
pub use opened::OpenedSong;

pub(crate) use edits::{
    last_number, layer_ids, layer_name, layers_of_takes, named_after, new_id, take_ids, takes_of,
};
pub(crate) use opened::{LIT_CLICK, LIT_NEW};
