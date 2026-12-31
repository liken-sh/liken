//! The file player plays MIDI files on a MIDI clock. Program Change selects the file.
//! The README beside this file says what it plays of a file with several parts.

mod copying;
mod library;
mod names;
mod player;
mod shelf;
mod song;
mod tend;
pub mod tunes;
mod walk;
mod watch;

use std::fs;
use std::path::Path;
use std::rc::Rc;

pub use copying::Copying;
pub use library::{Entry, Library, Numbers, describe, read_library};
pub use player::{Player, Songs};
pub use shelf::{Ready, Shelf};
pub use song::Song;

use clock::{Devices, Ending, Follower, error_text, log};

/// The image has a few tunes in the directory for the files, and their list at the path
/// where the operator reads one from any sequencer. For a Sequencer with spec.files, the
/// operator mounts the files over the tunes, and a directory for their list.
const FILES_DIRECTORY: &str = "files";
const LIST_DIRECTORY: &str = "list";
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

/// Writes the list for an image that has the files in it. The build of the image runs it,
/// so a file that can't play fails the build.
fn write_list(root: &Path) -> Result<(), String> {
    let directory = root.join(FILES_DIRECTORY);
    let library = read_library(
        &directory,
        1,
        &Numbers::new(),
        &mut Default::default(),
        &mut |_| {},
    );
    if !library.refused.is_empty() {
        let failed: Vec<String> = library
            .refused
            .iter()
            .map(|each| format!("{}: {}", each.file, each.why))
            .collect();
        return Err(format!(
            "these files in {} can't play:\n{}",
            directory.display(),
            failed.join("\n")
        ));
    }
    if library.entries.is_empty() {
        return Err(format!(
            "{} has no MIDI files, want some such as classical/ode-to-joy.mid",
            directory.display()
        ));
    }
    let list = root.join(LIST_FILE);
    fs::write(&list, describe(&library)).map_err(|error| {
        format!(
            "writing the list of the files: open {}: {}",
            list.display(),
            error_text(&error)
        )
    })
}

/// Opens what the claim gave this container, and plays until the program has to end. A
/// file or a directory that can't be read ends nothing: it's in the log and in the list.
fn follow(root: &Path, env: &dyn Fn(&str) -> String, ending: &Ending) -> Result<(), String> {
    let mut devices = Devices::open(env, ending)?;
    // Without a directory for the list, the files are in the image, and so is their list.
    let list = Some(root.join(LIST_DIRECTORY)).filter(|list| list.exists());
    let shelf = Shelf::new(&root.join(FILES_DIRECTORY), list, devices.channel);
    let (songs, reading) = tend::start(shelf)?;
    let played = Follower::new(
        Player::new(Rc::new(songs), devices.channel),
        Box::new(devices.out),
        devices.channel,
    )
    .play(&mut devices.clock);
    // The player is gone, and so the reader ends.
    let _ = reading.join();
    played
}
