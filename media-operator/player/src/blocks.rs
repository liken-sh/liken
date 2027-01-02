//! What the command sidecar of a playback pod tells the display about the item that plays, for
//! a display on a workstation that has no sidecar and no bus. It reads the lines of mpv's IPC
//! socket, and gives the commands to write to it.

use serde::Deserialize;
use serde_json::Value;
use serde_json::value::RawValue;

/// The block of a Play that says what plays next. The display offers it at the end.
pub const NEXT_VARIABLE: &str = "MEDIA_NEXT";

/// The property that says which item plays, counted from zero.
pub const PROPERTY: &str = "playlist-pos";

/// The messages that the display sends to every client of the socket (input.go).
const EXIT: &str = "liken-exit";
const REQUEST: &str = "liken-presentation-request";

/// One command of mpv: its name and its arguments.
pub type Command = Vec<String>;

/// A line that mpv writes, with only the fields that this program reads.
#[derive(Deserialize)]
struct Line {
    #[serde(default)]
    event: String,
    #[serde(default)]
    name: String,
    #[serde(default)]
    data: Value,
    #[serde(default)]
    args: Vec<String>,
}

#[derive(Debug, Default)]
pub struct Blocks {
    blocks: Vec<Box<RawValue>>,
    next: Option<String>,
    /// The item that plays, or `None` when mpv reports none.
    playing: Option<usize>,
    /// The last item that the display heard of.
    shown: Option<usize>,
    ended: bool,
}

impl Blocks {
    /// A next block that is not a JSON object is none.
    pub fn new(blocks: Vec<Box<RawValue>>, next: String) -> Self {
        let is_object = serde_json::from_str::<serde_json::Map<String, Value>>(&next).is_ok();
        Self {
            blocks,
            next: is_object.then_some(next),
            ..Self::default()
        }
    }

    /// Reads one line from mpv, and returns the commands that answer it. A line that is not
    /// valid JSON, or that says nothing about the item, has no answer.
    pub fn hear(&mut self, line: &[u8]) -> Vec<Command> {
        let Ok(line) = serde_json::from_slice::<Line>(line) else {
            return Vec::new();
        };
        match (line.event.as_str(), line.args.first().map(String::as_str)) {
            ("property-change", _) if line.name == PROPERTY && !self.ended => {
                line.data.as_i64().map(|index| self.play(index))
            }
            ("client-message", Some(REQUEST)) => self.shown.map(|item| self.show(item, true)),
            ("client-message", Some(EXIT)) => {
                self.ended = true;
                Some(vec![vec!["quit".into(), "0".into()]])
            }
            _ => None,
        }
        .unwrap_or_default()
    }

    fn play(&mut self, index: i64) -> Vec<Command> {
        let item = usize::try_from(index).ok();
        if item == self.playing {
            return Vec::new();
        }
        self.playing = item;
        let Some(item) = item else {
            return Vec::new();
        };
        // The next block is for the whole run, so it goes out with the first item.
        let first = self.shown.replace(item).is_none();
        self.show(item, first)
    }

    fn show(&self, item: usize, with_next: bool) -> Vec<Command> {
        let message =
            |name: &str, block: &str| vec!["script-message".into(), name.into(), block.to_owned()];
        // The display reads the metadata of the file for an item with an empty block.
        let block = self.blocks.get(item).map_or("{}", |block| block.get());
        let mut commands = vec![message("presentation", block)];
        if with_next {
            commands.extend(self.next.as_deref().map(|next| message("next", next)));
        }
        commands
    }
}
