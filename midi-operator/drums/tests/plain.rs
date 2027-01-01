//! Without a form, the drums play the bytes that they played before there were forms.
//! testdata/plain.txt has the checksums of the drums as they were on 2027-01-01, for each
//! pattern on loops of several lengths.

mod image;

use std::collections::{BTreeMap, HashSet};
use std::fs;

use drums::{Dice, Named, Pattern, Player, load_patterns, notation::parse};
use image::Tune;

/// The checksum of what a pattern plays in a count-in and 26 bars, FNV-1a. It shows that
/// something changed, and testdata/recordings.txt shows what the drums play.
fn checksum(pattern: &Pattern, forms: &[Named], form: Option<u8>, length: i64) -> String {
    let mut tune = Tune::of(pattern, length);
    form.into_iter().for_each(|form| tune.form(form));
    (0..=26).for_each(|bar| tune.bar(bar));
    let dice = Box::new(Dice::new(7));
    let player = Player::new(vec![pattern.clone()], forms.to_vec(), dice).unwrap();
    let story = tune.play(player);
    let notes = story.lines().filter(|line| line.starts_with('>'));
    let sum = notes
        .flat_map(|line| [line, "\n"])
        .flat_map(str::bytes)
        .fold(0xCBF2_9CE4_8422_2325_u64, |sum, byte| {
            (sum ^ u64::from(byte)).wrapping_mul(0x100_0000_01B3)
        });
    format!("{sum:016x}")
}

/// The checksums by the pattern and the length of the loop.
fn before() -> Vec<(&'static str, i64, &'static str)> {
    let lines = include_str!("../testdata/plain.txt").lines();
    lines
        .map(|line| {
            let words: Vec<&str> = line.split(' ').collect();
            (words[0], words[1].parse().unwrap(), words[2])
        })
        .collect()
}

fn by_file(patterns: Vec<Pattern>) -> BTreeMap<String, Pattern> {
    let file = |pattern: &Pattern| {
        let label = &pattern.label;
        format!("{}/{:03}-{}", label.style, label.program, label.name)
    };
    patterns
        .into_iter()
        .map(|pattern| (file(&pattern), pattern))
        .collect()
}

/// After a change of a pattern that you want, copy the lines that this prints into the file.
#[test]
fn the_form_plain_plays_the_bytes_of_the_release_before() {
    let (patterns, forms) = image::whole();
    let before: HashSet<&str> = include_str!("../testdata/plain.txt").lines().collect();
    let patterns = by_file(patterns);
    assert_eq!(before.len(), 6 * patterns.len());
    let now = patterns.iter().flat_map(|(name, pattern)| {
        [0, 1, 4, 5, 8, 12].map(|length| {
            let sum = checksum(pattern, &forms, Some(1), length);
            format!("{name} {length} {sum}")
        })
    });
    let other: Vec<String> = now.filter(|line| !before.contains(&line[..])).collect();
    assert!(other.is_empty(), "these changed:\n{}", other.join("\n"));
}

/// Somebody's own MIDI file plays as it did, and so does the file that the build made from our
/// text.
#[test]
fn a_midi_file_plays_the_same_bytes_as_its_text() {
    let directory = tempfile::tempdir().unwrap();
    for (name, text) in image::texts() {
        let path = directory.path().join(format!("{name}.mid"));
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, parse(&text).unwrap().bytes()).unwrap();
    }
    let patterns = by_file(load_patterns(directory.path()).unwrap());
    // A loop of 5 bars begins and ends at other bars of a pattern than a song without one.
    for (name, length, want) in before().into_iter().filter(|(_, length, _)| *length == 5) {
        assert_eq!(checksum(&patterns[name], &[], None, length), want, "{name}");
    }
}

/// A style without a form of its own, a pattern that asks for plain, and another meter.
#[test]
fn what_is_plain_by_default() {
    let (patterns, forms) = image::whole();
    for name in [
        "texas-shuffle",
        "medium-swing",
        "bossa-nova",
        "rock-fill",
        "second-line",
        "slow-jam",
        "rock-in-three",
        "six-eight-soul",
    ] {
        let pattern = image::find(&patterns, name);
        assert_eq!(
            checksum(&pattern, &forms, None, 8),
            checksum(&pattern, &forms, Some(1), 8),
            "{name}"
        );
    }
}
