//! What holds for the bass on any clock and under any hand.

mod image;

use bass::{Dice, Ears, Player};
use clock::allocations::{Counting, in_a_song};
use clock::{LoopBar, LoopChord, Part, random};

#[global_allocator]
static COUNTING: Counting = Counting;

/// The whole image, with dice that fall the same way in each run.
fn ours(keyboard: bool) -> Player {
    let (patterns, forms) = image::whole();
    let ears = Ears {
        keyboard,
        ..Ears::NONE
    };
    Player::new(patterns, forms, ears, Box::new(Dice::new(7))).unwrap()
}

/// A hand that plays another chord before each bar.
#[test]
fn the_bass_allocates_nothing_under_a_hand() {
    let mut last = 0;
    let count = in_a_song(ours(true), 2, |to, bar| {
        let root = 48 + bar % 7;
        let up = [(last, 0), (last + 4, 0), (last + 7, 0)];
        let down = [(root, 100), (root + 4, 100), (root + 7, 100)];
        for (key, velocity) in up.into_iter().chain(down) {
            for byte in [0x90, key, velocity] {
                to.part
                    .hear(&to.song, &mut to.notes, "chords", to.song.now, byte);
            }
        }
        last = root;
    });
    assert_eq!(count, 0);
}

/// The drums play something new in every bar.
#[test]
fn the_bass_allocates_nothing_while_it_hears_the_drums() {
    let said: Vec<Vec<u8>> = (0..=61).map(two_chords).collect();
    let count = in_a_song(ours(false), 2, |to, bar| {
        for &byte in &said[usize::from(bar)] {
            to.receive(to.song.now, byte);
        }
        for key in [36, 38, 41 + bar % 10] {
            for byte in [0x99, key, 100] {
                to.part
                    .hear(&to.song, &mut to.notes, "drums", to.song.now, byte);
            }
        }
    });
    assert_eq!(count, 0);
}

#[test]
fn the_bass_allocates_nothing_on_a_chord_loop() {
    let said: Vec<Vec<u8>> = (0..=61).map(two_chords).collect();
    let count = in_a_song(ours(false), 2, |to, bar| {
        let bar = usize::from(bar);
        for &byte in said[bar].iter().chain(&said[bar + 1]) {
            to.receive(to.song.now, byte);
        }
    });
    assert_eq!(count, 0);
}

/// What a sender says about a bar of a loop that goes from C to F.
fn two_chords(bar: i64) -> Vec<u8> {
    let root = if bar % 2 == 1 { 0 } else { 5 };
    let chord = LoopChord {
        beat: 1,
        numbers: [root, root, 4, 7, 0],
    };
    let said = LoopBar {
        bar,
        place: (bar + 1) % 2 + 1,
        length: 2,
        round: (bar - 1).max(0) / 2,
        taught: false,
        chords: [chord, LoopChord::default()],
    };
    said.message()
}

#[test]
fn no_note_stays_on_whatever_the_clock_and_the_hand_do() {
    for seed in 0..200 {
        random::play(seed, ours(seed % 2 == 0), 2);
    }
}
