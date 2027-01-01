//! The operator reads the lists of the drums and the bass, and finds the default form by a rule of
//! its own. `ourprograms_test.go` compares it with what the programs do, from files that they write.

use std::path::{Path, PathBuf};

use bass::{Ears, Named};
use clock::room::{Room, Script};
use clock::{MILLISECOND, Part};
use grid::Label;
use grid::form::Dice;

/// Writes the form that a program names in its log for each pattern and each value of the Control
/// Change. Each program plays on a channel of its own, as its `Sequencer` says.
fn played<P: Part>(
    channel: u8,
    patterns: &[(&Label, i64, i64)],
    forms: &[Named],
    player: impl Fn() -> P,
) -> String {
    let mut played = String::new();
    for (label, beats, unit) in patterns {
        for number in [0].into_iter().chain(forms.iter().map(|form| form.number)) {
            let mut script = Script::default();
            script.clock(&[0xBF + channel, label.program as u8 - 1]);
            script.clock(&[0xAF + channel, 3, number as u8]);
            script.bar(1, *beats as u8, *unit as u8);
            script.ticks(1, 20 * MILLISECOND);
            let story = Room::play(script, player(), channel);
            let (_, form) = story.split_once(" form=").unwrap();
            let form = form.split_whitespace().next().unwrap();
            played += &format!("{} {number} {form}\n", label.name);
        }
    }
    played
}

/// The files with their names.
pub fn files() -> [(&'static str, String); 4] {
    let ours = Path::new(env!("CARGO_MANIFEST_DIR"));
    let dice = || Box::new(Dice::new(1));

    let (patterns, forms) = drums::load(&ours.join("../drums")).unwrap();
    let of_the_drums: Vec<_> = patterns
        .iter()
        .map(|each| (&each.label, each.beats, each.unit))
        .collect();
    let player = || drums::Player::new(patterns.clone(), forms.clone(), dice()).unwrap();
    let drums = played(10, &of_the_drums, &forms, player);
    let list_of_the_drums = drums::describe(&patterns, &forms);

    let (patterns, forms) = bass::load(ours).unwrap();
    let of_the_bass: Vec<_> = patterns
        .iter()
        .map(|each| (&each.label, each.beats, each.unit))
        .collect();
    let player = || bass::Player::new(patterns.clone(), forms.clone(), Ears::NONE, dice()).unwrap();
    let bass = played(2, &of_the_bass, &forms, player);
    [
        ("drums.yaml", list_of_the_drums),
        ("drums-forms.txt", drums),
        ("bass.yaml", bass::describe(&patterns, &forms)),
        ("bass-forms.txt", bass),
    ]
}

/// The directory with the files.
pub fn directory() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../testdata")
}

#[test]
fn the_files_for_the_operator_are_of_these_programs() {
    for (name, text) in files() {
        let written = std::fs::read_to_string(directory().join(name)).unwrap_or_default();
        assert!(
            written == text,
            "testdata/{name} is from before a change. Run: cargo run -p bass --example for-the-operator"
        );
    }
}
