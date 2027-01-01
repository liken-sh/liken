//! Random songs, clocks, and hands from a seed. The same seed gives the same ones again.

use std::cell::RefCell;
use std::collections::BTreeSet;
use std::rc::Rc;

use crate::{Follower, LoopBar, LoopChord, MILLISECOND, Output, Part, Time};

/// Marsaglia's xorshift.
pub struct Random(u64);

impl Random {
    pub fn new(seed: u64) -> Self {
        // Seeds beside each other shall begin differently, and 0 gives only zeros.
        Self(seed.wrapping_add(1).wrapping_mul(0x9E37_79B9_7F4A_7C15) | 1)
    }

    /// A number from 0 to one below the limit.
    pub fn below(&mut self, limit: usize) -> usize {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        (self.0 >> 11) as usize % limit
    }

    pub fn byte(&mut self) -> u8 {
        self.below(256) as u8
    }

    pub fn one_of<T: Copy>(&mut self, all: &[T]) -> T {
        all[self.below(all.len())]
    }

    /// Changes some bytes of a MIDI file, and moves some. It leaves the header and the
    /// beginning of the first track, because a file without them is refused at once.
    pub fn damage(&mut self, file: &mut Vec<u8>) {
        const BEGINNING: usize = 22;
        let Some(length) = file.len().checked_sub(BEGINNING).filter(|&left| left > 0) else {
            return;
        };
        for _ in 0..self.below(5) {
            let at = BEGINNING + self.below(length);
            match self.below(4) {
                0 => {
                    let byte = file.remove(at);
                    file.insert(BEGINNING + self.below(length), byte);
                }
                1 => file[at] = self.one_of(&[0, 1, 0x7F, 0x80, 0xFF]),
                _ => file[at] = self.byte(),
            }
        }
    }
}

/// A synthesizer that knows which notes sound. It accepts no other messages than whole
/// notes and controllers, no note that begins twice, and no end of one that doesn't sound.
#[derive(Clone, Default)]
struct Synthesizer(Rc<RefCell<BTreeSet<u8>>>);

impl Output for Synthesizer {
    fn write(&mut self, message: &[u8]) -> Result<(), String> {
        let mut sounding = self.0.borrow_mut();
        let (messages, rest) = message.as_chunks::<3>();
        assert!(rest.is_empty(), "{message:02X?}");
        for &[status, key, velocity] in messages {
            assert!(key < 128 && velocity < 128, "{message:02X?}");
            match status & 0xF0 {
                0x90 => assert!(sounding.insert(key), "{key} begins twice"),
                0x80 => assert!(sounding.remove(&key), "{key} ends and doesn't sound"),
                0xB0 => {}
                _ => panic!("{message:02X?}"),
            }
        }
        Ok(())
    }

    fn farewell(&mut self) {}
}

/// Plays a part on a random clock, with jumps, stops, silences, other programs and forms,
/// and bytes that are no message, and with random hands on a keyboard and random drums. No
/// note may sound after the Stop.
pub fn play<P: Part>(seed: u64, part: P, channel: u8) {
    const TICK: Time = 20_833_333;
    let synthesizer = Synthesizer::default();
    let mut to = Follower::new(part, Box::new(synthesizer.clone()), channel);
    let mut random = Random::new(seed);
    let (mut now, mut bar) = (0, 0_usize);
    for _ in 0..200 {
        now += random.one_of(&[
            1_000,
            5 * MILLISECOND,
            TICK,
            60 * MILLISECOND,
            600 * MILLISECOND,
        ]);
        let bytes = match random.below(12) {
            0 => vec![random.one_of(&[0xFA, 0xFC, 0xFB, 0xF7, 0xFE])],
            1 => (0..random.below(9)).map(|_| random.byte()).collect(),
            2 => {
                let (beats, unit) = (random.below(14) as u8, random.below(8) as u8);
                vec![0xF0, 0x7F, 0x7F, 3, 2, 4, beats, unit, 24, 8, 0xF7]
            }
            3 if random.below(2) == 0 => vec![0xC0, random.below(128) as u8],
            3 => vec![0xB0 | (channel - 1), 3, random.below(8) as u8],
            4 => chord_loop(&mut random, bar),
            5 | 6 => {
                let jumps = random.below(5) == 0;
                bar = if jumps { random.below(0x4000) } else { bar + 1 };
                vec![0xF0, 0x7F, 0x7F, 3, 1, low(bar), low(bar >> 7), 0xF7]
            }
            7 | 8 => {
                let (from, status) = random.one_of(&[("chords", 0x90), ("drums", 0x99)]);
                for _ in 0..random.below(6) {
                    for byte in [status, 36 + random.below(40) as u8, random.one_of(&[0, 90])] {
                        to.part.hear(&to.song, &mut to.notes, from, now, byte);
                    }
                }
                Vec::new()
            }
            _ => {
                for _ in 0..random.below(100) {
                    now += TICK;
                    to.receive(now, 0xF8);
                    if to.song.running && random.below(3) == 0 {
                        to.song.now = now + TICK / 3;
                        to.part.wake(&to.song, &mut to.notes);
                    }
                }
                Vec::new()
            }
        };
        bytes.iter().for_each(|&byte| to.receive(now, byte));
    }
    to.receive(now, 0xFC);
    let left = synthesizer.0.borrow();
    assert!(left.is_empty(), "seed {seed}: {left:?} still sound");
}

/// What a sender says about a bar of a chord loop, with numbers that no chord has too.
fn chord_loop(random: &mut Random, bar: usize) -> Vec<u8> {
    let mut chord = |beat| {
        let mut numbers = [0; 5].map(|_| random.below(12) as u8);
        numbers[2 + random.below(3)] = random.below(128) as u8;
        LoopChord { beat, numbers }
    };
    let chords = [chord(1), chord(3)];
    let length = random.below(9);
    let said = LoopBar {
        bar: bar as i64,
        place: random.below(length + 1) as i64,
        length: length as i64,
        round: random.below(128) as i64,
        taught: random.below(4) == 0,
        chords,
    };
    said.message()
}

fn low(number: usize) -> u8 {
    (number & 0x7F) as u8
}
