use chord::Keys;
use clock::{MILLISECOND, Time};

use crate::player::Harmony;

/// How long after its last key a chord is complete. The fingers of one chord land some
/// milliseconds apart.
pub const SETTLING: Time = 20 * MILLISECOND;

/// The same for keys that came from the bottom up and are a chord already, unless the
/// next key is likely to change its root.
const NAMING: Time = 8 * MILLISECOND;

/// How long after a new chord a key of the last one can still go up, and be no part of
/// the new one. People move from C to A minor with one finger, and lift the other a
/// little late.
const LIFTING: Time = 150 * MILLISECOND;

/// How many half steps one finger moves from a chord to the next one, at most. The keys
/// of a melody are further from the chord below it.
const REACH: u8 = 5;

/// The longest time between two fingers of a chord that somebody rolls up.
const ROLLING: Time = 150 * MILLISECOND;

/// How many times longer than the others one of these times can be. Hands put the keys of
/// a chord down a little apart, and a melody follows.
const UNEVEN: Time = 2;

const DRUM_CHANNEL: u8 = 9; // channel 10

/// A time before any key.
const NEVER: Time = Time::MIN / 2;

/// What somebody holds on the keyboard. Only a key that goes down starts a new chord,
/// because fingers leave a chord one at a time.
pub struct Hand {
    channel: Option<u8>, // the one to listen to, from 0 to 15, or all but the drums' one
    message: [u8; 2],
    length: usize,

    channels: [u16; 128], // the channels on which each key is down
    down: Keys,           // the keys that are down on any channel
    struck: Keys,         // the keys of the newest chord, also after they went up
    last: Time,           // when the last key went down
    climb: Keys,          // the keys that went down from the bottom up, as in a roll
    pub first: Time,      // when the first of them went down
    widest: Time,         // the longest time between two of them
    changed: bool,        // The keys may name another chord than found.

    found: Option<Harmony>,
    held: Keys,  // the lowest keys that give found its bass note
    began: Time, // the first of the climb that gave them
}

impl Hand {
    pub fn new(channel: Option<u8>) -> Self {
        Self {
            channel,
            message: [0; 2],
            length: 0,
            channels: [0; 128],
            down: Keys::default(),
            struck: Keys::default(),
            last: NEVER,
            climb: Keys::default(),
            first: NEVER,
            widest: 0,
            changed: false,
            found: None,
            held: Keys::default(),
            began: NEVER,
        }
    }

    /// Takes one byte of the keyboard.
    pub fn receive(&mut self, at: Time, byte: u8) {
        match byte {
            0xF8..=0xFF => return, // A timing message can come inside of another one.
            0x80..=0xF7 => {
                (self.message[0], self.length) = (byte, 1);
                return;
            }
            _ if self.length == 0 || self.message[0] >= 0xF0 => return,
            _ if self.length == 1 => {
                // A program and a pressure have one data byte.
                if !matches!(self.message[0] & 0xF0, 0xC0 | 0xD0) {
                    (self.message[1], self.length) = (byte, 2);
                }
                return;
            }
            _ => self.length = 1, // A status byte that repeats is left out.
        }
        let [status, key] = self.message;
        let channel = status & 0x0F;
        let heard = self
            .channel
            .map_or(channel != DRUM_CHANNEL, |wanted| wanted == channel);
        if !heard {
            return;
        }
        let on = 1 << channel;
        match (status & 0xF0, key) {
            (0x90, _) if byte > 0 => self.press(at, key, on),
            (0x80 | 0x90, _) => self.lift(at, key, on),
            // All Sound Off and All Notes Off: the keyboard is gone. Its last chord stays.
            (0xB0, 120 | 123) => (0..128).for_each(|key| self.release(key, on)),
            _ => {}
        }
    }

    fn release(&mut self, key: u8, on: u16) {
        self.channels[usize::from(key)] &= !on;
        if self.channels[usize::from(key)] == 0 {
            self.down.release(key);
        }
    }

    fn press(&mut self, at: Time, key: u8, on: u16) {
        let climbs = self.climbs(at, key);
        if at - self.last > SETTLING {
            self.chord(at); // Nobody may have asked for the last chord yet.
            self.struck = Keys::default();
        }
        if climbs {
            self.widest = self.widest.max(at - self.last);
        } else {
            (self.climb, self.first, self.widest) = (Keys::default(), at, 0);
        }
        self.struck.press(key);
        self.climb.press(key);
        (self.last, self.changed) = (at, true);
        self.channels[usize::from(key)] |= on;
        self.down.press(key);
    }

    /// Says whether the key can be the next one of a chord that somebody rolls up: it
    /// comes soon, and above the others, which are all still down. Once three notes are a
    /// chord, a key that takes much longer than they did is a melody.
    fn climbs(&self, at: Time, key: u8) -> bool {
        let gap = at - self.last;
        let pace = if self.together() {
            self.widest.min(SETTLING)
        } else {
            self.widest
        };
        // Some of three different notes can be from the chord before, when a hand moves
        // only one or two fingers.
        let is_chord = || self.together() || self.down.notes() >= 3;
        if gap > ROLLING || gap > SETTLING && gap > UNEVEN * pace && is_chord() {
            return false;
        }
        self.climb.iter().all(|each| each < key) && self.holds_climb()
    }

    fn holds_climb(&self) -> bool {
        self.climb.iter().all(|key| self.down.holds(key))
    }

    /// Says whether the newest keys are a chord that went down at once.
    fn together(&self) -> bool {
        self.struck.notes() >= 3
    }

    /// Says whether somebody rolls up a chord and holds it. Two keys that overlap can be a
    /// left hand that walks, and a chord after a low key has a beat of its own.
    pub fn rolls(&self) -> bool {
        self.climb.notes() >= 3 && !self.together() && self.holds_climb()
    }

    fn lift(&mut self, at: Time, key: u8, on: u16) {
        let left = at - self.last <= LIFTING && self.moved(key) || self.holds_new();
        if !self.struck.holds(key) && left {
            self.changed = true;
        } else {
            self.chord(at); // The key is still a part of the last chord.
        }
        self.release(key, on);
    }

    /// Says whether a finger can have gone from the key to a new one.
    fn moved(&self, key: u8) -> bool {
        self.struck.iter().any(|each| each.abs_diff(key) <= REACH)
    }

    /// Says whether two or more keys went down together last, and all are still down. They
    /// are a new chord and no melody, so a key of the last chord that goes up is no part of
    /// it, however late.
    fn holds_new(&self) -> bool {
        self.struck.iter().all(|key| self.down.holds(key)) && self.struck.iter().count() >= 2
    }

    /// When a chord that began to come will be complete, or nothing when none did.
    pub fn complete(&self) -> Option<Time> {
        if !self.changed {
            return None;
        }
        let is_named = || self.named().is_some_and(|found| !self.can_grow(found));
        let soon = self.climb.notes() >= 3 && !self.under_melody() && is_named();
        Some(self.last + if soon { NAMING } else { SETTLING })
    }

    /// Says whether the climb is a minor or diminished triad with its root at the bottom.
    /// One more key above it often makes another chord: with a C on top, E G B is C major
    /// 7, and E G B flat is C 7. The bass would play the E first, and then the C.
    fn can_grow(&self, [root, _, third, _, seventh]: Harmony) -> bool {
        let lowest = self.climb.iter().next();
        self.climb.notes() == 3
            && third == 3
            && seventh == 0
            && lowest.is_some_and(|key| key % 12 == root)
    }

    /// The last complete chord.
    pub fn chord(&mut self, now: Time) -> Option<Harmony> {
        if self.complete().is_some_and(|complete| now >= complete) {
            self.changed = false;
            self.take();
        }
        self.found
    }

    fn take(&mut self) {
        let Some(found) = self.named() else { return };
        // The keys of a melody never become a part of the chord below it.
        if self.found.is_none() || !self.under_melody() {
            (self.held, self.began) = (base(self.keys(), found), self.first);
        }
        self.found = Some(found);
    }

    /// The keys that are down, and those of the newest chord.
    fn keys(&self) -> Keys {
        self.struck.iter().chain(self.down.iter()).collect()
    }

    /// The chord of the keys. A melody above a chord that is still held can add a seventh
    /// to it, and moves neither its root nor its bass note.
    fn named(&self) -> Option<Harmony> {
        let named = numbers(self.keys())?;
        match self.found {
            Some(found) if named[..2] != found[..2] && self.under_melody() => Some(found),
            _ => Some(named),
        }
    }

    /// Says whether the last chord is still held, and all other keys are above it. While
    /// somebody still rolls that chord up, they are a part of it.
    fn under_melody(&self) -> bool {
        if self.held.notes() < 3 || self.first == self.began {
            return false;
        }
        let highest = self.held.iter().last();
        self.held.iter().all(|key| self.down.holds(key))
            && self
                .keys()
                .iter()
                .all(|key| self.held.holds(key) || Some(key) > highest)
    }

    /// The chord at a beat. One that isn't complete counts if it has a name with three
    /// notes already, because its last key is most likely down.
    pub fn guess(&mut self, now: Time) -> Option<Harmony> {
        let found = self.chord(now);
        if self.changed && self.keys().iter().count() >= 3 {
            self.named().or(found)
        } else {
            found
        }
    }

    /// Drops the chord, unless its keys are still down.
    pub fn forget(&mut self) {
        (self.struck, self.changed, self.found) = (Keys::default(), false, None);
        self.take();
    }
}

fn numbers(keys: Keys) -> Option<Harmony> {
    keys.chord().map(chord::Chord::numbers)
}

/// The fewest keys from the bottom up that give the chord its root and its bass note.
/// What is above them can be a melody that began with the chord. Fewer than three
/// different notes can still grow into another chord.
fn base(keys: Keys, found: Harmony) -> Keys {
    let mut some = Keys::default();
    for key in keys.iter() {
        some.press(key);
        if some.notes() >= 3 && numbers(some).is_some_and(|part| part[..2] == found[..2]) {
            break;
        }
    }
    some
}

#[cfg(test)]
mod tests;
