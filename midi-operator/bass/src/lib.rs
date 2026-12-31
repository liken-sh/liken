//! The bass plays on a MIDI clock, and follows its chord loop, or the chords that
//! somebody holds on a keyboard. Program Change selects its pattern. The README
//! beside this file says how to write one.

mod hand;
mod library;
mod notation;
mod player;

use std::fs;
use std::path::Path;

pub use library::{describe, load_patterns};
pub use notation::{Pattern, Step};
pub use player::Player;

use clock::{Devices, Ending, Follower, channel, error_text, log, open_input};

/// The image has the patterns in one directory for each style, and the list for the
/// operator at the path where it reads one from any sequencer.
const PATTERNS_DIRECTORY: &str = "patterns";
const LIST_FILE: &str = "sequencer.yaml";

/// Runs the program below a directory, which is `/` in the image.
pub fn run(
    root: &Path,
    arguments: &[String],
    env: &dyn Fn(&str) -> String,
    ending: &Ending,
) -> Result<(), String> {
    match arguments {
        [] => follow(root, env, ending),
        [index] if index == "index" => write_list(root),
        _ => Err(format!(
            "the arguments are {}, want none to play, or index to check the patterns and list them",
            log::quoted_list(arguments)
        )),
    }
}

/// Writes the list for the operator. The build of the image runs it, so a pattern with
/// a mistake fails the build.
fn write_list(root: &Path) -> Result<(), String> {
    let list = root.join(LIST_FILE);
    let text = describe(&load_patterns(&root.join(PATTERNS_DIRECTORY))?);
    fs::write(&list, text).map_err(|error| {
        format!(
            "writing the list of patterns: open {}: {}",
            list.display(),
            error_text(&error)
        )
    })
}

/// Opens what the claim gave this container, and plays until the program has to end.
fn follow(root: &Path, env: &dyn Fn(&str) -> String, ending: &Ending) -> Result<(), String> {
    // Without an entry chords in spec.hears, the bass plays only a chord loop.
    let (path, text) = (env("MIDI_DEVICE_CHORDS"), env("MIDI_CHANNEL_CHORDS"));
    let chords = if path.is_empty() || text.is_empty() {
        None
    } else {
        Some(channel(&text).ok_or_else(|| {
            format!(
                "MIDI_CHANNEL_CHORDS is {}, want a MIDI channel from 1 to 16, or nothing for all of them but 10",
                log::quoted(&text)
            )
        })?)
    };
    let mut devices = Devices::open(env, ending)?;
    let has_keyboard = !path.is_empty();
    if has_keyboard {
        let keyboard = open_input(&path)
            .map_err(|error| format!("opening the keyboard in MIDI_DEVICE_CHORDS: {error}"))?;
        devices.clock = devices.clock.with_other("chords", keyboard, &path);
    }
    let patterns = load_patterns(&root.join(PATTERNS_DIRECTORY))?;
    let list = root.join(LIST_FILE);
    if fs::read(&list).ok().as_deref() != Some(describe(&patterns).as_bytes()) {
        log::warn(
            "The list of patterns doesn't match the files, so a Sequencer can't select all of them by name. \
             Add RUN [\"/bass\", \"index\"] to the Dockerfile after the last COPY",
            &[("list", &list.display())],
        );
    }
    let player = Player::new(patterns, has_keyboard, chords);
    Follower::new(player, Box::new(devices.out), devices.channel).play(&mut devices.clock)
}
