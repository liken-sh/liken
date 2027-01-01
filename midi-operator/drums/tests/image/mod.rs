//! The patterns and the forms of the image, and songs to play them on.

#![allow(dead_code)] // Each file of tests uses some of it.

use std::fs;
use std::iter;
use std::path::{Path, PathBuf};

use clock::room::{Room, Script, bytes};
use clock::{LoopBar, Time};
use drums::{Chance, Named, Pattern, Player, load_patterns};

/// Loads patterns from their text, by the name of their file.
pub fn library(texts: &[(&str, String)]) -> Vec<Pattern> {
    let directory = tempfile::tempdir().unwrap();
    for (name, text) in texts {
        let path = directory.path().join(format!("{name}.txt"));
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, text).unwrap();
    }
    load_patterns(directory.path()).unwrap()
}

/// The texts of the image, by the name of their file.
pub fn texts() -> Vec<(String, String)> {
    let directory = Path::new(env!("CARGO_MANIFEST_DIR")).join("patterns");
    let files = grid::files_below(&directory).unwrap();
    let names = files.iter().filter_map(|file| file.strip_suffix(".txt"));
    names
        .map(|name| {
            (
                name.to_owned(),
                fs::read_to_string(directory.join(format!("{name}.txt"))).unwrap(),
            )
        })
        .collect()
}

/// What the image has.
pub fn whole() -> (Vec<Pattern>, Vec<Named>) {
    drums::load(Path::new(env!("CARGO_MANIFEST_DIR"))).unwrap()
}

pub fn find(patterns: &[Pattern], name: &str) -> Pattern {
    let found = patterns.iter().find(|pattern| pattern.label.name == name);
    found.unwrap().clone()
}

/// Plays as written: no note is softer or louder, every ghost note is there, and the pick is
/// always the same one.
pub fn as_written(pick: usize) -> Box<dyn Chance> {
    Box::new(
        move |limit: usize| {
            if limit <= 3 { pick % limit } else { limit / 2 }
        },
    )
}

/// A player that has no forms.
pub fn without_forms(patterns: Vec<Pattern>) -> Player {
    Player::new(patterns, Vec::new(), as_written(0)).unwrap()
}

/// What a clock sends for some bars of a song.
#[derive(Clone)]
pub struct Tune {
    pub script: Script,
    pub beats: i64,
    pub unit: i64,
    pub interval: Time,
    /// The bars of the chord loop, or 0 for a song without one.
    pub length: i64,
}

impl Tune {
    /// At the tempo of a pattern and in its meter.
    pub fn of(pattern: &Pattern, length: i64) -> Self {
        Self {
            script: Script::default(),
            beats: pattern.beats,
            unit: pattern.unit,
            interval: 60_000_000_000 / (24 * pattern.quarter_notes_per_minute),
            length,
        }
    }

    pub fn bar_time(&self) -> Time {
        96 * self.beats / self.unit * self.interval
    }

    /// Sends a bar. It's in the loop when its number is over 0.
    pub fn bar(&mut self, bar: i64) {
        self.said_bar(bar, false);
    }

    pub fn said_bar(&mut self, bar: i64, taught: bool) {
        if self.length > 0 && bar > 0 {
            let said = LoopBar {
                bar,
                place: (bar - 1) % self.length + 1,
                length: self.length,
                round: (bar - 1) / self.length % 128,
                taught,
                ..LoopBar::default()
            };
            self.script.clock(&said.message());
        }
        self.script.bar(bar, self.beats as u8, self.unit as u8);
        self.script
            .ticks(96 * self.beats / self.unit, self.interval);
    }

    /// Selects a form, by its number.
    pub fn form(&mut self, number: u8) {
        self.script.clock(&[0xB9, 3, number]);
    }

    pub fn program(&mut self, number: u8) {
        self.script.clock(&[0xC9, number - 1]);
    }

    /// Plays it on channel 10, and returns the story of the room.
    pub fn play(&self, player: Player) -> String {
        Room::play(self.script.clone(), player, 10)
    }

    /// Plays it, and returns the notes of each bar that was sent, from 0.
    pub fn bars(&self, player: Player) -> Vec<Vec<Note>> {
        self.bars_of(&self.play(player))
    }

    pub fn bars_of(&self, story: &str) -> Vec<Vec<Note>> {
        let mut bars = Vec::new();
        for (at, message) in messages(story) {
            if message[0] != 0x99 {
                continue;
            }
            let bar = (at / self.bar_time()) as usize;
            bars.resize_with(bars.len().max(bar + 1), Vec::new);
            bars[bar].push(Note {
                // The notes of a pattern are at most 40 ms late.
                step: (at % self.bar_time() + 6 * self.interval / 2) / (6 * self.interval),
                key: message[1],
                velocity: message[2],
            });
        }
        bars
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub struct Note {
    /// The sixteenth, from 0.
    pub step: i64,
    pub key: u8,
    pub velocity: u8,
}

/// The messages of a story, such as "> 20000000 99 24 7E".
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

/// The directory with the files for the tests of the operator.
pub fn of_the_operator() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../testdata")
}

/// The list of the drums, and the form that they name in their log for each pattern and each
/// value of the Control Change.
pub fn for_the_operator() -> [(&'static str, String); 2] {
    let (patterns, forms) = whole();
    let mut played = String::new();
    for pattern in &patterns {
        for number in iter::once(0).chain(forms.iter().map(|form| form.number)) {
            let mut tune = Tune::of(pattern, 0);
            tune.program(pattern.label.program as u8);
            tune.form(number as u8);
            tune.bar(1);
            let player = Player::new(patterns.clone(), forms.clone(), as_written(0));
            let story = tune.play(player.unwrap());
            let (_, form) = story.split_once(" form=").unwrap();
            let form = form.split_whitespace().next().unwrap();
            played += &format!("{} {number} {form}\n", pattern.label.name);
        }
    }
    [
        ("drums.yaml", drums::describe(&patterns, &forms)),
        ("drums-forms.txt", played),
    ]
}
