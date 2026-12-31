//! What a key can ask for. The pages only decide, so each effect is plain data, and another
//! part of `control` carries it out in the order of the list.
//!
//! The player forgets the load and the mix when it starts again, so whoever sends them keeps
//! the last ones for a new connection. A command is sent once.

use recording::Song;
use serde_json::{Map, Value};

use crate::player::{Command, Load, Mix};
use crate::songs::SongEdit;
use crate::time::{Span, Time};

/// Fields of a spec. `null` takes a field away.
pub type Fields = Map<String, Value>;

#[derive(Clone, Debug, PartialEq)]
pub enum Effect {
    /// The space bar on the live view, which starts or ends a session.
    PressRoom,
    /// Takes a part out of the song that somebody plays along to, or brings it back.
    FlipPart {
        name: String,
    },
    /// A command to one Mixer. `inputs` are the keys of `status.commands.mute`, and `muted`
    /// is the state that somebody wants.
    MuteInputs {
        mixer: String,
        inputs: Vec<String>,
        muted: bool,
    },
    /// Changes fields of the Recorder's `spec.clock`, when nothing else changed the clock for
    /// the time of `quiet`.
    WriteClock {
        fields: Fields,
        quiet: Span,
    },
    /// Changes fields of the spec of a Sequencer.
    WriteSequencer {
        name: String,
        uid: String,
        fields: Fields,
    },
    /// Asks for a Recording that saves the room for a Song. It counts only until `until`,
    /// because nobody expects it later. [`crate::pages::Pages::recording_failed`] takes a
    /// failure.
    StartRecording {
        name: String,
        song: String,
        until: Time,
    },
    /// Ends a Recording. The uid keeps it from ending another one with the same name.
    StopRecording {
        name: String,
        uid: String,
    },
    /// Closes the song in the player, because somebody left it.
    UnloadPlayer,
    WriteSong(WriteSong),
    Load(Load),
    Mix(Mix),
    Command(Command),
}

/// Changes a Song, or creates it. Only one is under way at a time. The next one comes after
/// [`crate::pages::Pages::answer`].
#[derive(Clone, Debug, PartialEq)]
pub struct WriteSong {
    pub id: i64,
    pub change: SongChange,
    /// When the change is of no use any more. A take has no such time, and is sent until it
    /// lands.
    pub until: Option<Time>,
}

#[derive(Clone, Debug, PartialEq)]
pub enum SongChange {
    /// The whole Song, which doesn't exist yet.
    Create(Box<Song>),
    /// The edits can be made again on a newer version of the Song, after a write that had a
    /// conflict. The uid keeps them from another Song with the same name.
    Edit {
        name: String,
        uid: String,
        edits: Vec<SongEdit>,
    },
}

/// What became of a [`WriteSong`].
#[derive(Clone, Debug, Default, PartialEq)]
pub struct SongAnswer {
    pub id: i64,
    /// The object that the API server returned, and nothing after a failure.
    pub song: Option<Box<Song>>,
    /// The Song doesn't exist.
    pub gone: bool,
    /// What the screen says about a failure.
    pub complaint: String,
}
