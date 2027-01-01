//! The bass plays on a MIDI clock, and follows its chord loop, or the chords that
//! somebody holds on a keyboard. Program Change selects its pattern, and a Control Change
//! its form. It can listen to the drums. The README beside this file says how to write a
//! pattern.

mod drums;
mod forms;
mod hand;
mod library;
mod messages;
mod notation;
mod player;

use std::fs;
use std::path::Path;

pub use grid::form::{Chance, Dice, Named};
pub use library::{describe, load_patterns};
pub use notation::{Pattern, Step};
pub use player::{Ears, Player};

use clock::{Devices, Ending, Follower, channel, error_text, log, open_input};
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
        "bass",
        &root.join(FORMS_DIRECTORY),
        &notation::check,
        arguments,
    )
}

/// Reads the patterns and the forms below a directory. A mistake in any of them is an error.
pub fn load(root: &Path) -> Result<(Vec<Pattern>, Vec<Named>), String> {
    let patterns = load_patterns(&root.join(PATTERNS_DIRECTORY))?;
    let forms = form::load("bass", &root.join(FORMS_DIRECTORY), &notation::check)?;
    library::check_names(&patterns, &forms)?;
    Ok((patterns, forms))
}

/// Writes the list for the operator. The build of the image runs it, so a pattern or a form
/// with a mistake fails the build.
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
    // Without an entry chords in spec.hears, the bass plays only a chord loop, and without an
    // entry drums, it hears no fill.
    let (keyboard, drums) = (env("MIDI_DEVICE_CHORDS"), env("MIDI_DEVICE_DRUMS"));
    let heard_channel = |device: &str, name: &str, otherwise: &str| {
        let text = env(name);
        if device.is_empty() || text.is_empty() {
            return Ok(None);
        }
        channel(&text).map(Some).ok_or_else(|| {
            format!(
                "{name} is {}, want a MIDI channel from 1 to 16, or nothing for {otherwise}",
                log::quoted(&text)
            )
        })
    };
    let ears = Ears {
        keyboard: !keyboard.is_empty(),
        chords: heard_channel(&keyboard, "MIDI_CHANNEL_CHORDS", "all of them but 10")?,
        drums: heard_channel(&drums, "MIDI_CHANNEL_DRUMS", "channel 10")?
            .unwrap_or(Ears::NONE.drums),
    };
    let mut devices = Devices::open(env, ending)?;
    for (name, what, path) in [
        ("chords", "the keyboard in MIDI_DEVICE_CHORDS", &keyboard),
        ("drums", "the drums in MIDI_DEVICE_DRUMS", &drums),
    ] {
        if !path.is_empty() {
            let input = open_input(path).map_err(|error| format!("opening {what}: {error}"))?;
            devices.clock = devices.clock.with_other(name, input, path);
        }
    }
    let (patterns, forms) = load(root)?;
    let list = root.join(LIST_FILE);
    if fs::read(&list).ok().as_deref() != Some(describe(&patterns, &forms).as_bytes()) {
        log::warn(
            "The list doesn't match the patterns and the forms, so a Sequencer can't select all of them by name. \
             Add RUN [\"/bass\", \"index\"] to the Dockerfile after the last COPY",
            &[("list", &list.display())],
        );
    }
    let player = Player::new(patterns, forms, ears, Box::new(Dice::from_the_system()))?;
    Follower::new(player, Box::new(devices.out), devices.channel).play(&mut devices.clock)
}
