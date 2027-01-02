//! What each key does during a film. A remote publishes the kernel's name of a key, and
//! each program that reads it decides what the key means there.
//!
//! The volume and power keys have no row. The operator reads them from the same topic, so
//! a press does the same during a film and between films.

use serde::Deserialize;

use super::order::{Action, Order};

/// The payload of a remote's events topic.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
pub struct Press {
    pub key: String,
    /// What the kernel reports: 0 for a release, 1 for a press, and 2 for a repeat.
    pub value: i32,
}

pub const RELEASE: i32 = 0;
pub const PRESS: i32 = 1;
pub const REPEAT: i32 = 2;

const SEEK_SECONDS: i64 = 10;

/// The keys that the operator reads from the same topic. It sets the level and logs the
/// press.
pub fn is_volume(key: &str) -> bool {
    matches!(
        key,
        "KEY_VOLUMEUP" | "KEY_VOLUMEDOWN" | "KEY_MUTE" | "KEY_UNMUTE"
    )
}

/// What an event of a key does, or nothing. A seek, a chapter step, and an arrow repeat
/// while the key is held. Any other key acts on the press alone, so a held pause key
/// pauses once.
///
/// `KEY_PLAYCD`, `KEY_PAUSECD`, and `KEY_STOPCD` each set a state, so a second press
/// changes nothing. They are what the kernel's rc-cec keymap reports for the functions
/// Play, Pause, and Stop of a TV's remote, and HDMI-CEC 1.3a, section CEC 13.13.3,
/// defines those to set a state.
pub fn bound(event: &Press) -> Option<Order> {
    let (action, amount, repeats) = match event.key.as_str() {
        "KEY_PLAYPAUSE" | "KEY_PLAY" | "KEY_PAUSE" => (Action::PAUSE, 0, false),
        "KEY_PLAYCD" => (Action::PLAY, 0, false),
        "KEY_PAUSECD" => (Action::HOLD, 0, false),
        "KEY_STOPCD" => (Action::STOP, 0, false),
        "KEY_REWIND" => (Action::SEEK, -SEEK_SECONDS, true),
        "KEY_FASTFORWARD" => (Action::SEEK, SEEK_SECONDS, true),
        "KEY_PREVIOUSSONG" => (Action::CHAPTER, -1, true),
        "KEY_NEXTSONG" => (Action::CHAPTER, 1, true),
        "KEY_SUBTITLE" => (Action::SUBTITLES, 0, false),
        "KEY_AUDIO" => (Action::AUDIO, 0, false),
        "KEY_INFO" => (Action::INFO, 0, false),
        "KEY_UP" => (Action::UP, 0, true),
        "KEY_DOWN" => (Action::DOWN, 0, true),
        "KEY_LEFT" => (Action::LEFT, 0, true),
        "KEY_RIGHT" => (Action::RIGHT, 0, true),
        "KEY_ENTER" | "KEY_OK" | "KEY_SELECT" | "KEY_KPENTER" => (Action::SELECT, 0, false),
        "KEY_BACK" | "KEY_ESC" | "KEY_EXIT" => (Action::BACK, 0, false),
        "KEY_HOMEPAGE" | "KEY_WWW" => (Action::HOME, 0, false),
        "KEY_CYCLEWINDOWS" => (Action::CYCLE_FOCUS, 0, false),
        _ => return None,
    };
    let acts = event.value == PRESS || (event.value == REPEAT && repeats);
    acts.then(|| Order {
        action: action.to_string(),
        amount,
        remote: String::new(),
    })
}
