//! The drums play the patterns of their image on a MIDI clock. Program Change selects the
//! pattern, and a Control Change the form. The README beside this file says how to add one.

mod forms;
mod library;
pub mod notation;
mod player;

use std::fs;
use std::path::Path;

pub use grid::form::{Chance, Dice, Named};
pub use library::{Pattern, describe, load_patterns};
pub use player::Player;

use clock::{Devices, Ending, Follower, error_text, log};
use grid::form;

/// The image has the patterns in one directory for each style, the forms in another one, and
/// the list for the operator at the path where it reads one from any sequencer.
const PATTERNS_DIRECTORY: &str = "patterns";
const FORMS_DIRECTORY: &str = "forms";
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
        [show, rest @ ..] if show == "show" => {
            print!("{}", picture(root, rest)?);
            Ok(())
        }
        _ => Err(format!(
            "the arguments are {}, want none to play, index to check the patterns and the forms and list them, or show to see a form",
            log::quoted_list(arguments)
        )),
    }
}

/// Returns what a form does in each bar, for the name of a form or the path of a file. After
/// it can come `--loop` and the bars of a chord loop.
pub fn picture(root: &Path, arguments: &[String]) -> Result<String, String> {
    form::show_command(
        "drums",
        &root.join(FORMS_DIRECTORY),
        &notation::check,
        arguments,
    )
}

/// Reads the patterns and the forms below a directory. A mistake in any of them is an error.
pub fn load(root: &Path) -> Result<(Vec<Pattern>, Vec<Named>), String> {
    let patterns = load_patterns(&root.join(PATTERNS_DIRECTORY))?;
    let check = |form: &form::Form| {
        notation::check(form)?;
        library::check_form(&patterns, form)
    };
    let forms = form::load("drums", &root.join(FORMS_DIRECTORY), &check)?;
    library::check_patterns(&patterns, &forms)?;
    Ok((patterns, forms))
}

/// Writes the list for the operator. The build of the image runs it, so a file that
/// the drums can't play fails the build.
fn write_list(root: &Path) -> Result<(), String> {
    let list = root.join(LIST_FILE);
    let (patterns, forms) = load(root)?;
    let text = describe(&patterns, &forms);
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
    let (patterns, forms) = load(root)?;
    let list = root.join(LIST_FILE);
    if fs::read(&list).ok().as_deref() != Some(describe(&patterns, &forms).as_bytes()) {
        log::warn(
            "The list doesn't match the patterns and the forms, so a Sequencer can't select all of them by name. \
             Add RUN [\"/drums\", \"index\"] to the Dockerfile after the last COPY",
            &[("list", &list.display())],
        );
    }
    Follower::new(
        Player::new(patterns, forms, Box::new(Dice::from_the_system()))?,
        Box::new(devices.out),
        devices.channel,
    )
    .play(&mut devices.clock)
}
