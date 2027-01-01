//! What holds for the drums on any clock.

mod image;

use clock::allocations::{Counting, in_a_song};
use clock::{Follower, LoopBar, random};
use drums::{Dice, Player};

#[global_allocator]
static COUNTING: Counting = Counting;

fn player(seed: u64) -> Player {
    let (patterns, forms) = image::whole();
    Player::new(patterns, forms, Box::new(Dice::new(seed))).unwrap()
}

#[test]
fn the_drums_allocate_nothing_while_they_play() {
    let said = |bar: i64| LoopBar {
        bar,
        place: (bar - 1) % 12 + 1,
        length: 12,
        round: (bar - 1) / 12,
        ..LoopBar::default()
    };
    let messages: Vec<Vec<u8>> = (0..=60).map(|bar| said(bar).message()).collect();
    for form in 0..=5 {
        // The log allocates, and has a line for each other form. So only bar 1 has one.
        let before = |to: &mut Follower<Player>, bar: u8| {
            let select = [0xB9, 3, form];
            let messages = messages[usize::from(bar)].iter().chain(&select);
            messages.for_each(|&byte| to.receive(to.song.now, byte));
        };
        assert_eq!(in_a_song(player(1), 10, before), 0, "the form {form}");
    }
}

#[test]
fn no_drum_stays_on_whatever_the_clock_does() {
    for seed in 0..100 {
        random::play(seed, player(seed), 10);
    }
}
