//! What holds for the file player with any files and on any clock.

use std::cell::RefCell;
use std::path::Path;
use std::rc::Rc;
use std::sync::Arc;

use clock::allocations::{Counting, in_a_song};
use clock::random::{self, Random};
use clock::room::{Recording, hex, logged};
use file_player::{Player, Ready, Shelf, Songs, tunes};

#[global_allocator]
static COUNTING: Counting = Counting;

/// Reads a file when somebody chooses it.
struct AtOnce(RefCell<Shelf>);

fn shelf(files: &Path, channel: u8) -> Shelf {
    let mut shelf = Shelf::new(files, None, channel);
    shelf.read(&mut |_| {});
    shelf.load(true);
    shelf
}

fn player(shelf: Shelf, channel: u8) -> Player {
    Player::new(Rc::new(AtOnce(RefCell::new(shelf))), channel)
}

impl Songs for AtOnce {
    fn ready(&self) -> Option<Arc<Ready>> {
        self.0.borrow().ready.clone()
    }

    fn choose(&self, number: usize) {
        let shelf = &mut *self.0.borrow_mut();
        if shelf.wanted.replace(number) != Some(number) {
            shelf.load(false);
        }
    }
}

#[test]
fn the_player_allocates_nothing_while_it_plays() {
    let files = tempfile::tempdir().unwrap();
    tunes::write(files.path()).unwrap();
    // The operator says the number of the file before each bar.
    let player = player(shelf(files.path(), 1), 1);
    let count = in_a_song(player, 1, |to, _| {
        [0xC0, 0]
            .iter()
            .for_each(|&byte| to.receive(to.song.now, byte));
    });
    assert_eq!(count, 0);
}

/// Four files that somebody put there, with some bytes that are wrong.
#[test]
fn no_note_stays_on_whatever_is_in_the_files() {
    let all = Recording::read_all(include_str!("../testdata/arrangements.txt"));
    let good: Vec<Vec<u8>> = all.iter().map(|case| hex(&case.files()[0].1)).collect();
    let mut random = Random::new(7);
    let mut played = 0;
    for seed in 0..100 {
        let files = tempfile::tempdir().unwrap();
        for number in 0..4 {
            let mut file = good[random.below(good.len())].clone();
            random.damage(&mut file);
            std::fs::write(files.path().join(format!("{number}.mid")), file).unwrap();
        }
        let channel = random.one_of(&[1, 5, 10]);
        // The log has a line for each file that can't play.
        logged(|| {
            let shelf = shelf(files.path(), channel);
            played += usize::from(
                shelf
                    .ready
                    .as_ref()
                    .is_some_and(|it| it.song(4, 4).is_some()),
            );
            random::play(seed, player(shelf, channel), channel);
        });
    }
    assert!(played > 50, "only {played} of the directories had a song");
}
