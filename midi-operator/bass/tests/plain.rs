//! With the form plain, the bass plays the bytes that it played before there were forms.
//! testdata/plain.txt has the checksums of the bass as it was on 2027-01-01, for each pattern
//! under a hand, on loops of several lengths, and on a loop with a hand beside it.

mod image;

use std::collections::HashSet;

use bass::{Ears, Named, Pattern, Player};
use clock::room::Room;
use clock::{MILLISECOND, Time};
use image::{CHORDS, Tune};

/// The checksum of what a pattern plays in a count-in and 26 bars, FNV-1a.
fn checksum(player: Player, tune: &Tune) -> String {
    let story = Room::play(tune.script(), player, 2);
    let notes = story.lines().filter(|line| line.starts_with('>'));
    let sum = notes
        .flat_map(|line| [line, "\n"])
        .flat_map(str::bytes)
        .fold(0xCBF2_9CE4_8422_2325_u64, |sum, byte| {
            (sum ^ u64::from(byte)).wrapping_mul(0x100_0000_01B3)
        });
    format!("{sum:016x}")
}

/// A hand that comes early, on time, a little late, and too late.
const HAND: [(&[u8], Time); 5] = [
    (&[60, 64, 67], -40),
    (&[60, 64, 69], 0),
    (&[60, 65, 69], 35),
    (&[59, 62, 65, 67], 50),
    (&[59, 64, 67], 120),
];

/// A song with a hand on the keyboard or without one, on a loop of some bars or on none.
fn song(pattern: &Pattern, form: Option<u8>, hand: bool, length: usize) -> Tune {
    let mut tune = Tune::of(pattern, &CHORDS[..length]);
    form.into_iter().for_each(|form| tune.form(form));
    for bar in 0..=26 {
        let (keys, late) = HAND[bar as usize % HAND.len()];
        if hand && bar > 0 {
            tune.hand(keys, late * MILLISECOND);
        }
        tune.bar(bar);
    }
    tune
}

const SONGS: [(&str, bool, usize); 7] = [
    ("hand", true, 0),
    ("1", false, 1),
    ("4", false, 4),
    ("5", false, 5),
    ("8", false, 8),
    ("12", false, 12),
    ("hand-beside-8", true, 8),
];

/// The checksum of a pattern with a form by its number, or with its default.
fn sum(pattern: &Pattern, forms: &[Named], form: Option<u8>, hand: bool, length: usize) -> String {
    let ears = Ears {
        keyboard: hand,
        ..Ears::NONE
    };
    let patterns = vec![pattern.clone()];
    let player = Player::new(patterns, forms.to_vec(), ears, image::as_written(0)).unwrap();
    checksum(player, &song(pattern, form, hand, length))
}

/// After a change of a pattern that you want, copy the lines that this prints into the file.
#[test]
fn the_form_plain_plays_the_bytes_of_the_release_before() {
    let (patterns, forms) = image::whole();
    let before: HashSet<&str> = include_str!("../testdata/plain.txt").lines().collect();
    let now = patterns.iter().flat_map(|pattern| {
        SONGS.map(|(name, hand, length)| {
            let sum = sum(pattern, &forms, Some(1), hand, length);
            let label = &pattern.label;
            format!(
                "{}/{:03}-{} {name} {sum}",
                label.style, label.program, label.name
            )
        })
    });
    let other: Vec<String> = now.filter(|line| !before.contains(&line[..])).collect();
    assert!(other.is_empty(), "these changed:\n{}", other.join("\n"));
    assert_eq!(before.len(), SONGS.len() * patterns.len());
}

/// An image without forms, a style without a form of its own, a pattern that asks for plain,
/// and another meter. The drums have the same list.
#[test]
fn what_is_plain_by_default() {
    let (patterns, whole) = image::whole();
    let plain = |name: &str, forms: &[Named]| {
        let pattern = image::find(&patterns, name);
        let want = sum(&pattern, &[], None, false, 8);
        assert_eq!(sum(&pattern, forms, None, false, 8), want, "{name}");
        assert_eq!(sum(&pattern, &whole, Some(1), false, 8), want, "{name}");
    };
    plain("straight-eighths", &[]);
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
        plain(name, &whole);
    }
}

#[test]
fn the_same_patterns_ask_for_a_form_as_those_of_the_drums() {
    let (ours, _) = image::whole();
    let (theirs, _) = drums::load(&image::directory().join("../drums")).unwrap();
    for (ours, theirs) in ours.iter().zip(&theirs) {
        assert_eq!(ours.label.path(), theirs.label.path());
        assert_eq!(ours.form, theirs.form, "{}", ours.label.path());
    }
}
