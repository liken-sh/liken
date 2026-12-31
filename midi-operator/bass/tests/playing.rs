//! What holds for the bass on any clock and under any hand.

use std::path::Path;

use bass::{Pattern, Player, load_patterns};
use clock::allocations::{Counting, in_a_song};
use clock::{LoopBar, LoopChord, Part, random};

#[global_allocator]
static COUNTING: Counting = Counting;

fn ours() -> Vec<Pattern> {
    load_patterns(&Path::new(env!("CARGO_MANIFEST_DIR")).join("patterns")).unwrap()
}

/// A hand that plays another chord before each bar.
#[test]
fn the_bass_allocates_nothing_under_a_hand() {
    let mut last = 0;
    let count = in_a_song(Player::new(ours(), true, None), 2, |to, bar| {
        let root = 48 + bar % 7;
        let up = [(last, 0), (last + 4, 0), (last + 7, 0)];
        let down = [(root, 100), (root + 4, 100), (root + 7, 100)];
        for (key, velocity) in up.into_iter().chain(down) {
            for byte in [0x90, key, velocity] {
                to.part.hear(&to.song, &mut to.notes, to.song.now, byte);
            }
        }
        last = root;
    });
    assert_eq!(count, 0);
}

#[test]
fn the_bass_allocates_nothing_on_a_chord_loop() {
    let said: Vec<Vec<u8>> = (0..=61).map(two_chords).collect();
    let count = in_a_song(Player::new(ours(), false, None), 2, |to, bar| {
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
    let patterns = ours();
    for seed in 0..100 {
        let has_keyboard = seed % 2 == 0;
        random::play(seed, Player::new(patterns.clone(), has_keyboard, None), 2);
    }
}
