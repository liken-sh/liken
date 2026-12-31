//! The drums play the MIDI files of their image on a MIDI clock. Program Change
//! selects the file. The README beside this file says how to add one.

mod library;
pub mod notation;
mod player;

use std::fs;
use std::path::Path;

pub use library::{Pattern, describe, load_patterns};
pub use player::Player;

use clock::{Devices, Ending, Follower, error_text, log};

/// The image has the MIDI files in one directory for each style, and the list for
/// the operator at the path where it reads one from any sequencer.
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
            "the arguments are {}, want none to play, or index to check the MIDI files and list them",
            log::quoted_list(arguments)
        )),
    }
}

/// Writes the list for the operator. The build of the image runs it, so a file that
/// the drums can't play fails the build.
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
    let mut devices = Devices::open(env, ending)?;
    let patterns = load_patterns(&root.join(PATTERNS_DIRECTORY))?;
    let list = root.join(LIST_FILE);
    if fs::read(&list).ok().as_deref() != Some(describe(&patterns).as_bytes()) {
        log::warn(
            "The list of patterns doesn't match the MIDI files, so a Sequencer can't select all of them by name. \
             Add RUN [\"/drums\", \"index\"] to the Dockerfile after the last COPY",
            &[("list", &list.display())],
        );
    }
    Follower::new(
        Player::new(patterns),
        Box::new(devices.out),
        devices.channel,
    )
    .play(&mut devices.clock)
}
