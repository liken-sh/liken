//! Writes MIDI files of the bass with the drums, so that a person can listen to a
//! pattern, to a hand that comes early or late, and to a chord loop:
//!
//!     cargo run -p bass --example preview <directory>
//!
//! With the word forms, it writes the band on a chord loop instead: the drums and the bass with
//! a form, where the bass hears the drums, and soft chords. Without more words, these are the
//! forms of our styles, and the form that no style has:
//!
//!     cargo run -p bass --example preview <directory> forms [<form> <pattern> <chord>...]

mod forms;

use std::path::Path;
use std::{env, fs, iter};

use bass::{Ears, Pattern, Player, load_patterns};
use chord::Chord;
use clock::room::{Room, Script, bytes};
use clock::{LoopBar, LoopChord, MILLISECOND, Time};
use midifile::{File, Note};

const MINUTE: Time = 60_000 * MILLISECOND;

/// A chord for each bar, as somebody plays it with the hand in one place: C, A minor,
/// F, G, C, E minor, D minor 7, and G7.
const TUNE: [&[u8]; 8] = [
    &[60, 64, 67],
    &[60, 64, 69],
    &[60, 65, 69],
    &[59, 62, 67],
    &[60, 64, 67],
    &[59, 64, 67],
    &[60, 62, 65, 69],
    &[59, 62, 65, 67],
];

/// Four notes above each chord of the tune. Each one goes up a little after the next
/// one went down. With the chord, many of them have the name of another one.
const MELODY: [[u8; 4]; 8] = [
    [74, 76, 79, 71],
    [79, 76, 74, 72],
    [77, 74, 76, 72],
    [74, 76, 69, 71],
    [79, 81, 83, 81],
    [79, 76, 74, 71],
    [77, 76, 74, 72],
    [74, 76, 77, 71],
];

/// The loops go around until eight bars are over.
const LOOPS: [(&str, &[&str]); 2] = [
    ("on-a-loop", &["Am", "F", "C", "G"]),
    ("with-two-chords-in-a-bar", &["G C", "D C"]),
];

const HANDS: [(&str, Time); 3] = [
    ("-on-time", 0),
    ("-40-ms-early", -40 * MILLISECOND),
    ("-40-ms-late", 40 * MILLISECOND),
];

fn main() -> Result<(), String> {
    let mut arguments = env::args().skip(1);
    let target = arguments.next().ok_or("name a directory for the files")?;
    if let Some(word) = arguments.next() {
        if word != "forms" {
            return Err(format!(
                "found {word} after the directory, want forms or nothing"
            ));
        }
        return forms::write(Path::new(&target), &arguments.collect::<Vec<_>>());
    }
    let crates = Path::new(env!("CARGO_MANIFEST_DIR"));
    for (at, pattern) in load_patterns(&crates.join("patterns"))?.iter().enumerate() {
        let label = &pattern.label;
        let name = format!("{:03}-{}", label.program, label.name);
        let text = crates.join(format!("../drums/patterns/{}/{name}.txt", label.style));
        let text = fs::read_to_string(&text).map_err(|error| error.to_string())?;
        let drums = drums::notation::parse(&text)?;
        let write = |end: &str, preview: Preview| {
            let directory = Path::new(&target).join(&label.style);
            fs::create_dir_all(&directory)
                .and_then(|()| {
                    fs::write(directory.join(format!("{name}{end}.mid")), preview.bytes())
                })
                .map_err(|error| error.to_string())
        };
        // The player plays one pattern alone, so each file gets its own.
        let alone = || -> Result<Vec<Pattern>, String> {
            Ok(vec![
                load_patterns(&crates.join("patterns"))?.swap_remove(at),
            ])
        };
        for (end, bars) in LOOPS {
            write(
                &format!("-{end}"),
                Preview::of_a_loop(alone()?, &drums, bars)?,
            )?;
        }
        if ["straight-eighths", "texas-shuffle", "cross-stick-ballad"].contains(&&label.name[..]) {
            for (end, hand) in HANDS {
                write(end, Preview::of_a_hand(alone()?, &drums, hand, false)?)?;
            }
            write(
                "-with-a-melody",
                Preview::of_a_hand(alone()?, &drums, 0, true)?,
            )?;
        } else {
            write("", Preview::of_a_hand(alone()?, &drums, 0, false)?)?;
        }
    }
    Ok(())
}

const BASS: u8 = 1;
const HAND: u8 = 0;

/// A file with an empty bar before the others, and what the bass gets to play it.
struct Preview {
    file: File,
    interval: Time, // between two ticks
    sent: Vec<(Time, From, Vec<u8>)>,
}

#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
enum From {
    Keyboard,
    Clock,
}

impl Preview {
    fn new(pattern: &Pattern, bars: i64) -> Self {
        let quarter_notes_per_minute = pattern.quarter_notes_per_minute;
        let file = File {
            ticks_per_quarter_note: 960,
            quarter_notes_per_minute: quarter_notes_per_minute as f64,
            beats: pattern.beats,
            unit: pattern.unit,
            length: (bars + 1) * 3840 * pattern.beats / pattern.unit,
            notes: Vec::new(),
        };
        Self {
            file,
            interval: MINUTE / (24 * quarter_notes_per_minute),
            sent: Vec::new(),
        }
    }

    /// The bass on a chord loop, which the hand plays along in the file.
    fn of_a_loop(patterns: Vec<Pattern>, drums: &File, names: &[&str]) -> Result<Self, String> {
        const BARS: i64 = 8;
        let mut preview = Self::new(&patterns[0], BARS);
        let (beats, unit) = (patterns[0].beats, patterns[0].unit);
        for bar in 0..=BARS {
            preview.begin_bar(bar);
            // The conductor says the next bar on the last beat, and the one after it
            // half a beat later.
            let (beat, end) = (96 / unit * preview.interval, preview.bar(bar + 1));
            preview.send(
                end - beat,
                From::Clock,
                &a_bar(names, bar + 1, beats)?.message(),
            );
            preview.send(
                end - beat / 2,
                From::Clock,
                &a_bar(names, bar + 2, beats)?.message(),
            );
        }
        preview.add_bass(alone(patterns, false)?);
        preview.add_drums(drums, |bar, bars| {
            a_bar(names, bar, beats).map_or(0, |said| said.pattern_bar(bars))
        });
        for bar in 1..=BARS {
            preview.add_chords(bar, &a_bar(names, bar, beats)?.chords);
        }
        Ok(preview)
    }

    /// The bass with a hand that plays the tune, early or late.
    fn of_a_hand(
        patterns: Vec<Pattern>,
        drums: &File,
        hand: Time,
        melody: bool,
    ) -> Result<Self, String> {
        let mut preview = Self::new(&patterns[0], TUNE.len() as i64);
        for bar in 0..=TUNE.len() as i64 {
            preview.begin_bar(bar);
        }
        for (at, (keys, notes)) in iter::zip(TUNE, MELODY).enumerate() {
            let begin = preview.bar(at as i64 + 1) + hand;
            let bar = preview.bar(1);
            let end = begin + bar - 60 * MILLISECOND;
            // The fingers land in 12 ms, and the last one is on time.
            let last = keys.len() as Time - 1;
            for (finger, &key) in keys.iter().enumerate() {
                let early = 12 * MILLISECOND * (last - finger as Time) / last;
                preview.press(key, 80, begin - early, end);
            }
            for (note, &key) in notes.iter().enumerate().filter(|_| melody) {
                let down = begin + note as Time * bar / 4;
                preview.press(key, 100, down, end.min(down + bar / 4 + 30 * MILLISECOND));
            }
        }
        preview.add_bass(alone(patterns, true)?);
        preview.add_drums(drums, |bar, bars| (bar - 1) % bars);
        Ok(preview)
    }

    /// The time when a bar begins, from 0.
    fn bar(&self, number: i64) -> Time {
        number * 96 * self.file.beats / self.file.unit * self.interval
    }

    fn begin_bar(&mut self, number: i64) {
        let exponent = self.file.unit.ilog2() as u8;
        let meter = [
            0xF0,
            0x7F,
            0x7F,
            3,
            2,
            4,
            self.file.beats as u8,
            exponent,
            24,
            8,
            0xF7,
        ];
        let marker = [0xF0, 0x7F, 0x7F, 3, 1, number as u8, 0, 0xF7];
        let (begin, end) = (self.bar(number), self.bar(number + 1));
        self.send(begin, From::Clock, &[&meter[..], &marker].concat());
        for tick in (begin..end).step_by(self.interval as usize) {
            self.send(tick, From::Clock, &[0xF8]);
        }
    }

    fn send(&mut self, at: Time, from: From, message: &[u8]) {
        self.sent.push((at, from, message.to_vec()));
    }

    fn press(&mut self, key: u8, velocity: u8, down: Time, up: Time) {
        self.send(down, From::Keyboard, &[0x90, key, 100]);
        self.send(up, From::Keyboard, &[0x80, key, 0]);
        self.add(HAND, key, velocity, down, up);
    }

    fn add(&mut self, channel: u8, key: u8, velocity: u8, begin: Time, end: Time) {
        let ticks = |time: Time| time * 960 / (24 * self.interval);
        let (start, length) = (ticks(begin), ticks(end - begin));
        self.file.notes.push(Note {
            start,
            length,
            channel,
            key,
            velocity,
            open: false,
        });
    }

    /// Plays what was sent, and adds the notes of the bass.
    fn add_bass(&mut self, player: Player) {
        let mut sent = std::mem::take(&mut self.sent);
        // A finger that lands with a tick is there before it.
        sent.sort_by_key(|(at, from, _)| (*at, *from));
        let (mut script, mut now) = (Script::default(), 0);
        for (at, from, message) in sent {
            script.wait(at - now);
            now = at;
            match from {
                From::Clock => script.clock(&message),
                From::Keyboard => script.other("chords", &message),
            }
        }
        script.wait(self.bar(self.file.length / self.file.bar_length()) - now);
        let story = Room::play(script, player, BASS + 1);
        let mut sounding = None;
        for (at, message) in story.lines().filter_map(written).flatten() {
            match (message[0] >> 4, sounding.take()) {
                (9, _) => sounding = Some((at, message[1], message[2])),
                (_, Some((begin, key, velocity))) => self.add(BASS, key, velocity, begin, at),
                _ => {} // All Notes Off
            }
        }
    }

    /// Adds the drum pattern with the same name. `bar_of` says which of its bars plays,
    /// from 0, and gets how many it has.
    fn add_drums(&mut self, drums: &File, bar_of: impl Fn(i64, i64) -> i64) {
        let length = drums.bar_length();
        for bar in 1..self.file.length / (2 * length) {
            let played = bar_of(bar, drums.bars());
            for note in drums
                .notes
                .iter()
                .filter(|note| note.start / length == played)
            {
                self.file.notes.push(Note {
                    start: 2 * (note.start % length + bar * length),
                    length: 2 * note.length,
                    ..*note
                });
            }
        }
    }

    fn add_chords(&mut self, bar: i64, chords: &[LoopChord; 2]) {
        let (beat, beats) = (3840 / self.file.unit, self.file.beats);
        for (at, said) in chords.iter().enumerate().filter(|(_, said)| said.beat != 0) {
            let first = i64::from(said.beat);
            let next = i64::from(chords[1].beat);
            let end = if at == 0 && next != 0 {
                next - 1
            } else {
                beats
            };
            let [root, _, third, fifth, _] = said.numbers;
            for interval in [0, third, fifth] {
                self.file.notes.push(Note {
                    start: (bar * beats + first - 1) * beat,
                    length: (end - first + 1) * beat - beat / 8,
                    channel: HAND,
                    key: 57 + (root + interval + 3) % 12, // from the A below middle C
                    velocity: 70,
                    open: false,
                });
            }
        }
    }

    fn bytes(mut self) -> Vec<u8> {
        self.file.notes.sort_by_key(|note| note.start);
        self.file.bytes()
    }
}

/// The bass without forms.
fn alone(patterns: Vec<Pattern>, keyboard: bool) -> Result<Player, String> {
    let ears = Ears {
        keyboard,
        ..Ears::NONE
    };
    Player::new(patterns, Vec::new(), ears, Box::new(|_: usize| 0))
}

/// What the clock says about a bar of a loop that begins with bar 1.
fn a_bar(names: &[&str], bar: i64, beats: i64) -> Result<LoopBar, String> {
    let length = names.len() as i64;
    if bar < 1 {
        return Ok(LoopBar {
            bar,
            ..LoopBar::default()
        });
    }
    let mut said = LoopBar {
        bar,
        place: (bar - 1) % length + 1,
        length,
        round: (bar - 1) / length % 128,
        ..LoopBar::default()
    };
    let named = names[(said.place - 1) as usize].split(' ').enumerate();
    for ((at, name), chord) in named.zip(&mut said.chords) {
        let numbers = name
            .parse::<Chord>()
            .map_err(|error| error.to_string())?
            .numbers();
        *chord = LoopChord {
            beat: 1 + at as u8 * (beats as u8).div_ceil(2),
            numbers,
        };
    }
    Ok(said)
}

/// The messages in a line of a story, such as "> 20000000 91 28 5A".
fn written(line: &str) -> Option<Vec<(Time, Vec<u8>)>> {
    let (at, message) = line.strip_prefix("> ")?.split_once(' ')?;
    let at = at.parse().ok()?;
    Some(
        bytes(message)
            .chunks(3)
            .map(|each| (at, each.to_vec()))
            .collect(),
    )
}
