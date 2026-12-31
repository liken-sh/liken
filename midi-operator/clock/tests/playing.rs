//! The tools that the tests of the parts share find a part that does something wrong.

use clock::allocations::{Counting, in_a_song};
use clock::pipes::{Pipe, Running};
use clock::random::{self, Random};
use clock::{Notes, Part, Song, Time, open_output};

#[global_allocator]
static COUNTING: Counting = Counting;

/// Plays a note on each beat, and ends it half a beat later.
#[derive(Default)]
struct Beats {
    sounds: bool,
    forgets: bool,   // to end the note at a Stop
    allocates: bool, // on each beat
}

impl Beats {
    fn end(&mut self, notes: &mut Notes) {
        if std::mem::take(&mut self.sounds) {
            notes.end(60);
            notes.send();
        }
    }
}

impl Part for Beats {
    fn overdue(&mut self, _: &Song, _: &mut Notes) {}
    fn bar(&mut self, _: &Song, notes: &mut Notes) {
        self.end(notes);
    }
    fn tick(&mut self, song: &Song, notes: &mut Notes) {
        if self.allocates {
            drop(std::hint::black_box(Box::new(song.position)));
        }
        match song.position % 24 {
            0 => {
                self.sounds = true;
                notes.begin(60, 100);
                notes.send();
            }
            12 => self.end(notes),
            _ => {}
        }
    }
    fn due(&self, _: &Song) -> Option<Time> {
        None
    }
    fn wake(&mut self, _: &Song, _: &mut Notes) {}
    fn stop(&mut self, _: &Song, notes: &mut Notes) {
        if !self.forgets {
            self.end(notes);
        }
    }
    fn program(&mut self, _: usize) {}
    fn quarter_notes_per_minute(&self) -> i64 {
        125
    }
}

#[test]
fn a_part_that_ends_its_notes() {
    (0..50).for_each(|seed| random::play(seed, Beats::default(), 10));
}

#[test]
#[should_panic(expected = "still sound")]
fn a_part_that_forgets_a_note() {
    for seed in 0..50 {
        let forgets = Beats {
            forgets: true,
            ..Beats::default()
        };
        random::play(seed, forgets, 10);
    }
}

#[test]
fn the_allocations_of_a_part() {
    assert_eq!(in_a_song(Beats::default(), 10, |_, _| {}), 0);
    let allocates = Beats {
        allocates: true,
        ..Beats::default()
    };
    assert_eq!(in_a_song(allocates, 10, |_, _| {}), 59 * 96);
}

#[test]
fn a_damaged_file_keeps_its_length_and_its_beginning() {
    let file: Vec<u8> = (0..60).collect();
    let mut changed = 0;
    for seed in 0..50 {
        let mut damaged = file.clone();
        Random::new(seed).damage(&mut damaged);
        assert_eq!((damaged.len(), &damaged[..22]), (60, &file[..22]));
        changed += usize::from(damaged != file);
    }
    assert!(changed > 25, "only {changed} files changed");
    let mut short = vec![1, 2, 3];
    Random::new(1).damage(&mut short);
    assert_eq!(short, [1, 2, 3]);
}

/// A program in a test hears that it has to end, also while it waits for its device.
#[test]
fn a_program_that_waits_for_its_device() {
    let directory = tempfile::tempdir().unwrap();
    let path = clock::pipes::make(directory.path(), "cable");
    let opens = path.clone();
    let mut waits = Running::start(move |ending| {
        open_output(&opens)?;
        assert!(ending.wait(std::time::Duration::ZERO));
        Ok(())
    });
    waits.tell();
    let mut cable = Pipe::open(&path);
    assert_eq!(waits.result(), Ok(()));
    assert!(cable.rest().is_empty());
}
