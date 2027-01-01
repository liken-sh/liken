//! The patterns and the forms of the image, and songs to play them on.

#![allow(dead_code)] // Each file of tests uses some of it.

use std::path::Path;

use bass::{Chance, Ears, Named, Pattern, Player};
use chord::Chord;
use clock::room::{Script, bytes};
use clock::{LoopBar, LoopChord, MILLISECOND, Time};

/// What the image has.
pub fn whole() -> (Vec<Pattern>, Vec<Named>) {
    bass::load(directory()).unwrap()
}

/// Plays as written: no note is softer or louder, and the pick is always the same one.
pub fn as_written(pick: usize) -> Box<dyn Chance> {
    Box::new(
        move |limit: usize| {
            if limit <= 3 { pick % limit } else { limit / 2 }
        },
    )
}

/// A player that begins with a pattern, and has no keyboard.
pub fn player(pattern: &Pattern, pick: usize) -> Player {
    player_with(pattern, Ears::NONE, pick)
}

pub fn player_with(pattern: &Pattern, ears: Ears, pick: usize) -> Player {
    let (mut patterns, forms) = whole();
    let other = |each: &Pattern| each.label.program != pattern.label.program;
    patterns.sort_by_key(other); // A player begins with the first one.
    Player::new(patterns, forms, ears, as_written(pick)).unwrap()
}

pub fn number(forms: &[Named], name: &str) -> u8 {
    forms.iter().find(|form| form.name == name).unwrap().number as u8
}

pub fn find(patterns: &[Pattern], name: &str) -> Pattern {
    let found = patterns.iter().find(|pattern| pattern.label.name == name);
    found.unwrap().clone()
}

/// The chords of a loop, one for each bar. A bar with two of them changes in the middle.
pub const CHORDS: [&str; 12] = [
    "F", "Dm7", "Gm7 C7", "C7", "F", "Am7", "Bb", "C7", "G", "Em C", "D/F#", "E",
];

/// What comes to the bass in a song, and when.
#[derive(Clone)]
pub struct Tune {
    sent: Vec<(Time, From, Vec<u8>)>,
    now: Time,
    pub beats: i64,
    pub unit: i64,
    pub interval: Time,
    /// The chords of the loop, or nothing for a song without one.
    chords: Vec<&'static str>,
}

/// At one moment, a finger or a stroke comes before the tick.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
enum From {
    Keyboard,
    Clock,
}

impl Tune {
    /// At the tempo of a pattern and in its meter.
    pub fn of(pattern: &Pattern, chords: &[&'static str]) -> Self {
        Self {
            sent: Vec::new(),
            now: 0,
            beats: pattern.beats,
            unit: pattern.unit,
            interval: 60_000_000_000 / (24 * pattern.quarter_notes_per_minute),
            chords: chords.to_vec(),
        }
    }

    pub fn ticks(&self) -> i64 {
        96 * self.beats / self.unit
    }

    pub fn bar_time(&self) -> Time {
        self.ticks() * self.interval
    }

    /// What the clock says about a bar of the loop that begins with bar 1.
    fn said(&self, bar: i64, taught: bool) -> Option<Vec<u8>> {
        let length = self.chords.len() as i64;
        if length == 0 || bar < 1 {
            return None;
        }
        let place = (bar - 1) % length;
        let mut said = LoopBar {
            bar,
            place: place + 1,
            length,
            round: (bar - 1) / length % 128,
            taught,
            ..LoopBar::default()
        };
        let names = self.chords[place as usize].split(' ').enumerate();
        for ((at, name), chord) in names.zip(&mut said.chords) {
            *chord = LoopChord {
                beat: 1 + at as u8 * (self.beats as u8).div_ceil(2),
                numbers: name.parse::<Chord>().unwrap().numbers(),
            };
        }
        Some(said.message())
    }

    /// Sends something to the clock's input before the next bar.
    pub fn clock(&mut self, bytes: &[u8]) {
        self.sent.push((self.now, From::Clock, bytes.to_vec()));
    }

    /// Selects a form, by its number.
    pub fn form(&mut self, number: u8) {
        self.clock(&[0xB1, 3, number]);
    }

    pub fn program(&mut self, number: u8) {
        self.clock(&[0xC1, number - 1]);
    }

    pub fn bar(&mut self, bar: i64) {
        self.said_bar(bar, false);
    }

    /// Sends a bar. The sender says the next one on its last beat.
    pub fn said_bar(&mut self, bar: i64, taught: bool) {
        if let Some(said) = self.said(bar, taught) {
            self.clock(&said);
        }
        let mut script = Script::default();
        script.bar(bar, self.beats as u8, self.unit as u8);
        for message in script.messages() {
            self.clock(&message);
        }
        let begin = self.now;
        for tick in 0..self.ticks() {
            if tick == self.ticks() - 96 / self.unit
                && let Some(said) = self.said(bar + 1, taught)
            {
                self.clock(&said);
            }
            self.now = begin + tick * self.interval;
            self.clock(&[0xF8]);
        }
        self.now = begin + self.bar_time();
    }

    /// Somebody holds a chord for the bar that comes next, and is early or late.
    pub fn hand(&mut self, keys: &[u8], late: Time) {
        let begin = self.now + late;
        for (finger, &key) in keys.iter().enumerate() {
            let down = begin + 5 * finger as Time * MILLISECOND;
            self.sent.push((down, From::Keyboard, vec![0x90, key, 90]));
            let up = begin + self.bar_time() - 60 * MILLISECOND;
            self.sent.push((up, From::Keyboard, vec![0x80, key, 0]));
        }
    }

    pub fn script(&self) -> Script {
        let mut sent = self.sent.clone();
        sent.sort_by_key(|(at, from, _)| (*at, *from));
        let (mut script, mut now) = (Script::default(), sent[0].0.min(0));
        for (at, from, message) in sent {
            script.wait(at - now);
            now = at;
            match from {
                From::Keyboard => script.other("chords", &message),
                From::Clock => script.clock(&message),
            }
        }
        script.wait(self.now - now);
        script
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub struct Note {
    /// The sixteenth, from 0.
    pub step: i64,
    pub key: u8,
    pub velocity: u8,
    /// Its length in sixteenths.
    pub length: i64,
}

impl Tune {
    /// The notes in each bar of a story, from the first one that was sent. Two at once are a
    /// mistake.
    pub fn bars_of(&self, story: &str) -> Vec<Vec<Note>> {
        let sixteenth = 6 * self.interval;
        let mut bars = vec![Vec::new(); (self.now / self.bar_time()) as usize];
        let mut sounding: Option<(Time, [u8; 2])> = None;
        for (at, message) in messages(story) {
            match (message[0] >> 4, sounding) {
                (9, None) => sounding = Some((at, [message[1], message[2]])),
                (8, Some((begin, [key, velocity]))) => {
                    assert_eq!(key, message[1], "another note ends at {at}");
                    let bar = &mut bars[(begin / self.bar_time()) as usize];
                    bar.push(Note {
                        step: (begin % self.bar_time() + sixteenth / 3) / sixteenth,
                        key,
                        velocity,
                        // Each note ends one tick early.
                        length: (at - begin + sixteenth / 2) / sixteenth,
                    });
                    sounding = None;
                }
                (0xB, None) => assert_eq!(message[1], 123, "a controller at {at}"),
                _ => panic!("two notes at once, or All Notes Off in a note, at {at}:\n{story}"),
            }
        }
        bars
    }
}

/// The messages of a story, such as "> 20000000 91 24 7E".
pub fn messages(story: &str) -> impl Iterator<Item = (Time, Vec<u8>)> {
    let writes = story.lines().filter_map(|line| line.strip_prefix("> "));
    writes.flat_map(|line| {
        let (at, message) = line.split_once(' ').unwrap();
        let at: Time = at.parse().unwrap();
        let messages = bytes(message);
        let messages: Vec<_> = messages.chunks(3).map(|each| (at, each.to_vec())).collect();
        messages
    })
}

pub fn directory() -> &'static Path {
    Path::new(env!("CARGO_MANIFEST_DIR"))
}
