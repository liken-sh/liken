//! What holds for the drums on any clock.

mod image;

use clock::allocations::{Counting, in_a_song};
use clock::random;
use drums::{Pattern, Player};

#[global_allocator]
static COUNTING: Counting = Counting;

fn ours() -> Vec<Pattern> {
    let texts = image::texts();
    let texts = texts.iter().map(|(name, text)| (&name[..], text.clone()));
    image::library(&texts.collect::<Vec<_>>())
}

#[test]
fn the_drums_allocate_nothing_while_they_play() {
    assert_eq!(in_a_song(Player::new(ours()), 10, |_, _| {}), 0);
}

#[test]
fn no_drum_stays_on_whatever_the_clock_does() {
    let patterns = ours();
    for seed in 0..100 {
        random::play(seed, Player::new(patterns.clone()), 10);
    }
}
