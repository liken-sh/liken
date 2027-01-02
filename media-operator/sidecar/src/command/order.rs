//! The commands of a commands topic, and the commands of mpv that carry them out.
//!
//! Any program, such as a phone app, can publish one on a `Play`'s commands topic. A key
//! press becomes the same command, so both take one path to mpv.

use mpv_ipc::{Command, message};
use serde::{Deserialize, Serialize};
use serde_json::json;

/// The payload of a commands topic.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(default)]
pub struct Order {
    pub action: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub amount: i64,
    /// `namespace/name` of the remote whose press made the command. The operator acts on
    /// the press itself, so it skips a `home` that has it.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub remote: String,
}

fn is_zero(amount: &i64) -> bool {
    *amount == 0
}

/// The values of `action`. `pause` is a toggle, and `play` and `hold` set a state.
pub struct Action;

impl Action {
    pub const PAUSE: &str = "pause";
    pub const PLAY: &str = "play";
    pub const HOLD: &str = "hold";
    pub const SEEK: &str = "seek";
    pub const CHAPTER: &str = "chapter";
    pub const SUBTITLES: &str = "subtitles";
    pub const AUDIO: &str = "audio";
    pub const INFO: &str = "info";
    pub const CYCLE_FOCUS: &str = "cycle-focus";
    pub const HOME: &str = "home";
    pub const STOP: &str = "stop";
    pub const PLAY_NEXT: &str = "play-next";
    pub const UP: &str = "up";
    pub const DOWN: &str = "down";
    pub const LEFT: &str = "left";
    pub const RIGHT: &str = "right";
    pub const SELECT: &str = "select";
    pub const BACK: &str = "back";
}

impl Order {
    /// Whether the display carries the action out, and not mpv.
    fn is_navigation(&self) -> bool {
        matches!(
            self.action.as_str(),
            Action::UP
                | Action::DOWN
                | Action::LEFT
                | Action::RIGHT
                | Action::SELECT
                | Action::BACK
        )
    }

    /// mpv's command for the action, or nothing for an action that mpv has none for,
    /// such as one of a newer program.
    ///
    /// The pause, seek, and chapter commands have `no-osd`, because the display draws
    /// what they did, and mpv's own overlay would draw it again. The track commands have
    /// `osd-auto`, so mpv shows the name of the track, which the display doesn't draw.
    pub fn for_mpv(&self) -> Option<Command> {
        Some(match self.action.as_str() {
            Action::PAUSE => vec![json!("no-osd"), json!("cycle"), json!("pause")],
            Action::PLAY => set_pause("no"),
            Action::HOLD => set_pause("yes"),
            Action::SEEK => vec![json!("no-osd"), json!("seek"), json!(self.amount)],
            Action::CHAPTER => vec![
                json!("no-osd"),
                json!("add"),
                json!("chapter"),
                json!(self.amount),
            ],
            Action::SUBTITLES => vec![json!("osd-auto"), json!("cycle"), json!("sub")],
            Action::AUDIO => vec![json!("osd-auto"), json!("cycle"), json!("audio")],
            Action::INFO => vec![
                json!("expand-properties"),
                json!("show-text"),
                json!("${filename}\n${time-pos} / ${duration}"),
                json!(4000),
            ],
            action if self.is_navigation() => script_message(&[action]),
            _ => return None,
        })
    }

    /// The command for a repeat of a held key. The display acts on a navigation command
    /// with the word `repeat` as on a press, and doesn't log it. mpv refuses an
    /// argument more on its own commands.
    pub fn repeated(&self, mut command: Command) -> Command {
        if self.is_navigation() {
            command.push(json!("repeat"));
        }
        command
    }

    /// The command that follows the action's own. After a seek or a chapter step, the
    /// display shows the new position. A pause needs none, because the display watches
    /// mpv's `pause` property.
    pub fn feedback(&self) -> Option<Command> {
        matches!(self.action.as_str(), Action::SEEK | Action::CHAPTER)
            .then(|| script_message(&[message::SUMMON]))
    }

    /// The action in plain words, for the log.
    pub fn describe(&self) -> String {
        match self.action.as_str() {
            Action::PAUSE => "pause or resume".to_string(),
            Action::PLAY => "play".to_string(),
            Action::HOLD => "pause".to_string(),
            Action::SEEK => format!("seek {:+} s", self.amount),
            Action::CHAPTER => format!("chapter {:+}", self.amount),
            Action::SUBTITLES => "next subtitle track".to_string(),
            Action::AUDIO => "next audio track".to_string(),
            action => action.to_string(),
        }
    }
}

fn set_pause(to: &str) -> Command {
    vec![json!("no-osd"), json!("set"), json!("pause"), json!(to)]
}

pub fn script_message(words: &[&str]) -> Command {
    let words = words.iter().map(|word| json!(word));
    std::iter::once(json!("script-message"))
        .chain(words)
        .collect()
}

/// Ends mpv with exit code 0, so the pod is `Completed` and not `Error`, as when a film
/// plays to its end.
pub fn quit() -> Command {
    vec![json!("quit"), json!("0")]
}
