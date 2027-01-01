//! Writes MIDI files of the drums with a form, so that a person can listen to it before a
//! release:
//!
//!     cargo run -p drums --example preview <directory> [<form> [<pattern> [<bars of the loop>]]]
//!
//! Without a pattern, a form plays on each pattern of its styles that fits it, and a form
//! without a style plays on those of soul and ballad.

use std::path::Path;
use std::{env, fs};

use clock::room::{Room, Script, bytes};
use clock::{LoopBar, Time};
use drums::{Dice, Named, Pattern, Player};
use midifile::{File, Note};

const CHANNEL: u8 = 10;

/// The longest circle of our forms, and the bar where it begins again.
const BARS: i64 = 33;

fn main() -> Result<(), String> {
    let arguments: Vec<String> = env::args().skip(1).collect();
    let word = |index: usize| arguments.get(index).map(String::as_str);
    let target = Path::new(word(0).ok_or("name a directory for the files")?);
    let length: i64 = word(3).unwrap_or("8").parse().unwrap_or(0);
    if !(1..=32).contains(&length) {
        return Err("the loop has to have 1 to 32 bars".into());
    }
    let (patterns, forms) = drums::load(Path::new(env!("CARGO_MANIFEST_DIR")))?;
    fs::create_dir_all(target).map_err(|error| error.to_string())?;
    let mut count = 0;
    for form in &forms {
        let chosen = word(1).map_or(!form.form.is_plain(), |name| name == form.name);
        for pattern in patterns.iter().filter(|_| chosen) {
            if word(2).map_or(suits(form, pattern), |name| name == pattern.label.name) {
                let file = preview(pattern, form, &forms, length)?;
                let name = format!("{}-{}-on-{length}-bars.mid", form.name, pattern.label.name);
                fs::write(target.join(name), file.bytes()).map_err(|error| error.to_string())?;
                count += 1;
            }
        }
    }
    if count == 0 {
        return Err("there's no such form or pattern".into());
    }
    println!("wrote {count} MIDI files to {}", target.display());
    Ok(())
}

fn suits(Named { form, .. }: &Named, pattern: &Pattern) -> bool {
    let style = &pattern.label.style;
    let is_its_style = if form.default_for.is_empty() {
        ["soul", "ballad"].contains(&&style[..])
    } else {
        form.default_for.contains(style)
    };
    is_its_style
        && form
            .meter
            .is_none_or(|meter| meter == (pattern.beats, pattern.unit))
}

/// Plays it on a clock. The dice always fall the same way, so two files can be compared.
fn preview(pattern: &Pattern, form: &Named, forms: &[Named], length: i64) -> Result<File, String> {
    let (beats, unit, tempo) = (
        pattern.beats,
        pattern.unit,
        pattern.quarter_notes_per_minute,
    );
    let interval = 60_000_000_000 / (24 * tempo);
    let mut script = Script::default();
    script.clock(&[0xB0 + CHANNEL - 1, 3, form.number as u8]);
    for bar in 1..=BARS {
        let said = LoopBar {
            bar,
            place: (bar - 1) % length + 1,
            length,
            round: (bar - 1) / length,
            ..LoopBar::default()
        };
        script.clock(&said.message());
        script.bar(bar, beats as u8, unit as u8);
        script.ticks(96 * beats / unit, interval);
    }
    let player = Player::new(
        vec![pattern.clone()],
        forms.to_vec(),
        Box::new(Dice::new(1)),
    )?;
    let story = Room::play(script, player, CHANNEL);

    let mut file = File {
        ticks_per_quarter_note: 960,
        quarter_notes_per_minute: tempo as f64,
        beats,
        unit,
        ..File::default()
    };
    file.length = BARS * file.bar_length();
    let tick = |at: Time| at * 40 / interval;
    for line in story.lines().filter_map(|line| line.strip_prefix("> ")) {
        let (at, message) = line.split_once(' ').ok_or("the room wrote no message")?;
        let at: Time = at.parse().map_err(|_| "the room wrote no time")?;
        for &[status, key, velocity] in bytes(message).as_chunks().0 {
            if status >> 4 == 9 {
                file.notes.push(Note {
                    start: tick(at),
                    length: 1,
                    channel: CHANNEL - 1,
                    key,
                    velocity,
                    open: false,
                });
            } else if let Some(note) = file.notes.iter_mut().rfind(|note| note.key == key) {
                note.length = (tick(at) - note.start).max(1);
            }
        }
    }
    Ok(file)
}
