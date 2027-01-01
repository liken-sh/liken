//! The drums and the bass with their forms, on a chord loop.

use std::fs;
use std::path::Path;

use bass::{Dice, Ears, Player};
use clock::room::{Room, Script};
use clock::{MILLISECOND, Part, Time};
use midifile::{File, Note};

use crate::{BASS, HAND, MINUTE, a_bar};

const DRUMS: u8 = 9;
const RIM: u8 = 37;

/// Two of the longest circles of our forms, and the bars where they begin again.
const BARS: i64 = 68;

/// How long a stroke takes from the drums to the bass.
const CABLE: Time = 2 * MILLISECOND;

/// One clock tick in the file.
const TICK: i64 = 40;

/// A form, a pattern, and the chords of a loop with one bar for each.
const SONGS: [&str; 4] = [
    "signpost straight-eighths G D Em C G D C D",
    "hold-the-one sixteenth-funk Em7 Em7 A7 A7",
    "trading laid-back-soul F Dm7 Gm7 C7 F Am7 Bb C7",
    "breath laid-back-soul F Dm7 Gm7 C7 F Am7 Bb C7",
];

/// Writes the songs above, or the one of the arguments.
pub fn write(target: &Path, arguments: &[String]) -> Result<(), String> {
    fs::create_dir_all(target).map_err(|error| error.to_string())?;
    let own = arguments.join(" ");
    let songs = if own.is_empty() {
        &SONGS[..]
    } else {
        &[&own[..]]
    };
    for song in songs {
        let words: Vec<&str> = song.split(' ').collect();
        let [form, pattern, chords @ ..] = &words[..] else {
            return Err("want a form, a pattern, and the chords of a loop".into());
        };
        if !(1..=32).contains(&chords.len()) {
            return Err("the loop has to have 1 to 32 chords, one for each bar".into());
        }
        let path = target.join(format!("{form}-{pattern}-on-{}-bars.mid", chords.len()));
        fs::write(&path, band(form, pattern, chords)?).map_err(|error| error.to_string())?;
        println!("{}", path.display());
    }
    Ok(())
}

/// The dice always fall the same way, so two files can be compared.
fn band(form: &str, pattern: &str, chords: &[&str]) -> Result<Vec<u8>, String> {
    let crates = Path::new(env!("CARGO_MANIFEST_DIR"));
    let (patterns, forms) = bass::load(crates)?;
    let chosen = patterns.iter().find(|each| each.label.name == pattern);
    let chosen = chosen.ok_or_else(|| format!("there's no pattern named {pattern}"))?;
    let number = forms.iter().find(|each| each.name == form);
    let number = number
        .ok_or_else(|| format!("there's no form named {form}"))?
        .number as u8;

    let interval = MINUTE / (24 * chosen.quarter_notes_per_minute);
    let (beats, unit) = (chosen.beats, chosen.unit);
    let mut script = Script::default();
    let program = chosen.label.program as u8 - 1;
    script.clock(&[0xC0 | BASS, program]);
    script.clock(&[0xB0 | BASS, 3, number, 0xB0 | DRUMS, 3, number]);
    for bar in 0..=BARS {
        script.bar(bar, beats as u8, unit as u8);
        let beat = 96 / unit;
        script.ticks(beat * (beats - 1), interval);
        script.clock(&a_bar(chords, bar + 1, beats)?.message());
        script.ticks(beat, interval);
    }

    let (kits, drum_forms) = drums::load(&crates.join("../drums"))?;
    let drums = drums::Player::new(kits, drum_forms, Box::new(Dice::new(1)))?;
    let strokes = play(script.clone(), drums, DRUMS);
    script.hear("drums", &strokes, CABLE);
    let bass = Player::new(patterns.clone(), forms, Ears::NONE, Box::new(Dice::new(2)))?;
    let line = play(script, bass, BASS);

    let mut file = File {
        ticks_per_quarter_note: 24 * TICK,
        quarter_notes_per_minute: chosen.quarter_notes_per_minute as f64,
        beats,
        unit,
        ..File::default()
    };
    let (length, beat) = (file.bar_length(), file.bar_length() / beats);
    file.length = (BARS + 1) * length;
    file.notes = (0..beats)
        .map(|at| note(DRUMS, RIM, 100, at * beat, TICK))
        .collect();
    for writes in [&strokes, &line] {
        add(&mut file.notes, writes, interval);
    }
    for bar in 1..=BARS {
        let [root, _, third, fifth, seventh] = a_bar(chords, bar, beats)?.chords[0].numbers;
        let others = [third, fifth, seventh]
            .into_iter()
            .filter(|above| *above != 0);
        for above in [0].into_iter().chain(others) {
            let key = 55 + (root + above + 5) % 12; // from the G below middle C
            let held = length * 15 / 16;
            file.notes.push(note(HAND, key, 52, bar * length, held));
        }
    }
    file.notes.sort_by_key(|note| note.start);
    Ok(with_instruments(&file.bytes()))
}

type Writes = Vec<(Time, Vec<u8>)>;

fn play(script: Script, part: impl Part, channel: u8) -> Writes {
    let room = Room::new(script);
    room.clone().follow(part, channel + 1);
    room.writes()
}

fn note(channel: u8, key: u8, velocity: u8, start: i64, length: i64) -> Note {
    Note {
        start,
        length,
        channel,
        key,
        velocity,
        open: false,
    }
}

fn add(notes: &mut Vec<Note>, writes: &Writes, interval: Time) {
    for (at, bytes) in writes {
        let at = at * TICK / interval;
        for &[status, key, velocity] in bytes.as_chunks().0 {
            let channel = status & 0xF;
            match status >> 4 {
                9 => notes.push(note(channel, key, velocity, at, 1)),
                8 => {
                    let same = |each: &&mut Note| (each.channel, each.key) == (channel, key);
                    if let Some(note) = notes.iter_mut().rev().find(same) {
                        note.length = (at - note.start).max(1);
                    }
                }
                _ => {} // All Notes Off
            }
        }
    }
}

/// Puts an electric piano, a fingered bass, and their volumes at the start of the track. The
/// header of the file and the one of its track have 22 bytes, and the last 4 are the length.
fn with_instruments(file: &[u8]) -> Vec<u8> {
    let instruments = [
        &[0, 0xC0 | HAND, 4][..],
        &[0, 0xC0 | BASS, 33],
        &[0, 0xB0 | HAND, 7, 105],
        &[0, 0xB0 | BASS, 7, 100],
        &[0, 0xB0 | DRUMS, 7, 127],
    ]
    .concat();
    let length = (file.len() - 22 + instruments.len()) as u32;
    [
        &file[..18],
        &length.to_be_bytes(),
        &instruments,
        &file[22..],
    ]
    .concat()
}
