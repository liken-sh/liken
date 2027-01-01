//! Strings that somebody plucks and strums. The tests of `control` read what the finder says about
//! them.

use std::path::Path;

use chord_ear::net::Model;
use hearing::blocks::Block;
use serde::{Deserialize, Serialize};

use super::room::BLOCK;
use crate::chords::finder::{Finder, Input};
use crate::chords::state::{Line, Moment};
use crate::chords::{MILLISECOND, Nanos, SECOND, model};

const RATE: usize = 48_000;
const FILE: &str = "testdata/chords-of-strings.jsonl";

const AM: &[f64] = &[45.0, 52.0, 57.0, 60.0, 64.0];
const F: &[f64] = &[41.0, 48.0, 53.0, 57.0, 60.0, 65.0];
const C: &[f64] = &[48.0, 52.0, 55.0, 60.0, 64.0];
const G: &[f64] = &[43.0, 47.0, 50.0, 55.0, 59.0, 67.0];
const EM: &[f64] = &[40.0, 47.0, 52.0, 55.0, 59.0, 64.0];

/// A name, how long it's silent before the first strum, and the strings of each strum. One comes
/// every two seconds.
const SOUNDS: &[(&str, f64, &[&[f64]])] = &[
    ("chords", 0.0, &[AM, F, C, G, EM]),
    (
        "tuning all strings",
        0.0,
        &[&[40.0], &[45.0], &[50.0], &[55.0], &[59.0], &[64.0]],
    ),
    (
        "a melody",
        0.0,
        &[&[57.0], &[59.0], &[60.0], &[62.0], &[64.0]],
    ),
    ("strings after chords", 0.0, &[AM, C, &[50.0], &[55.0]]),
    ("chords after strings", 0.0, &[&[45.0], &[50.0], G, C]),
    ("four chords", 0.0, &[AM, F, C, G]),
    ("four chords after a silence", 0.5, &[AM, F, C, G]),
];

/// A line of the file. `time` in it counts from the start of the sound.
#[derive(Deserialize, PartialEq, Serialize)]
struct Said {
    sound: String,
    says: Line,
}

/// SplitMix64, between -1 and 1.
fn noise(seed: &mut u64) -> f64 {
    *seed = seed.wrapping_add(0x9e37_79b9_7f4a_7c15);
    let mixed = (*seed ^ *seed >> 30).wrapping_mul(0xbf58_476d_1ce4_e5b9);
    let mixed = (mixed ^ mixed >> 27).wrapping_mul(0x94d0_49bb_1331_11eb);
    ((mixed ^ mixed >> 31) >> 11) as f64 / (1u64 << 52) as f64 - 1.0
}

/// Adds a string to a sound. What goes around in it loses its high notes first.
fn pluck(to: &mut [f32], note: f64, seed: &mut u64) {
    let period = RATE as f64 / (440.0 * f64::powf(2.0, (note - 69.0) / 12.0));
    let length = (period - 0.5) as usize;
    let rest = period - 0.5 - length as f64;
    let bend = (1.0 - rest) / (1.0 + rest);
    let peak = length / 5;
    let mut string: Vec<f64> = (0..length)
        .map(|at| {
            let shape = if at < peak {
                at as f64 / peak as f64 - 0.5
            } else {
                0.5 - at as f64 / length as f64
            };
            shape + 0.08 * noise(seed)
        })
        .collect();
    let (mut out, mut before, mut passed) = (0.0, 0.0, 0.0);
    for (index, sample) in to.iter_mut().enumerate() {
        let value = string[index % length];
        let soft = 0.999 * (value + before) / 2.0;
        out = bend * soft + passed - bend * out;
        (passed, before) = (soft, value);
        string[index % length] = out;
        *sample += 0.08 * out as f32;
    }
}

fn strummed(silence: f64, strums: &[&[f64]]) -> Vec<f32> {
    let (first, lasts, mut seed) = ((silence * RATE as f64) as usize, 2 * RATE, 1);
    let mut sound = vec![0.0; first + strums.len() * lasts];
    for (index, notes) in strums.iter().enumerate() {
        for (place, note) in notes.iter().enumerate() {
            let from = first + index * lasts + place * RATE / 100;
            let to = first + (index + 1) * lasts - RATE / 8;
            pluck(&mut sound[from..to], *note, &mut seed);
        }
    }
    sound
}

/// The lines that somebody reads while the sound plays: one at each change, and one each second.
fn lines_of(sound: &[f32], net: &std::sync::Arc<Model>) -> Vec<Line> {
    let guitar = Input {
        name: "guitar".into(),
        numbers: vec![1],
        splits: false,
    };
    let mut finder = Finder::new(vec![guitar], |input| model::ears(input, net));
    // The clock of the finder counts from a time that is long ago.
    let start = 1000 * SECOND;
    let mut now = start;
    finder.begin(now);
    let mut lines: Vec<Line> = Vec::new();
    for samples in sound
        .as_chunks::<{ RATE * BLOCK as usize / SECOND as usize }>()
        .0
    {
        let block = Block {
            rate: RATE as u32,
            samples: samples.to_vec(),
            at: now as u64,
            lost: None,
        };
        finder.hear(&block).unwrap();
        now += BLOCK;
        let line = finder.line(Moment {
            monotonic: now,
            wall: now - start,
        });
        let last = lines.last();
        if last.is_none_or(|l| l.inputs != line.inputs || line.time - l.time >= SECOND) {
            lines.push(line);
        }
    }
    lines
}

/// What the lines have in common on every machine: the names, and the times to 0.1 s.
fn outline(said: &[Said]) -> Vec<(String, Nanos, Option<String>)> {
    let mut outline: Vec<(String, Nanos, Option<String>)> = Vec::new();
    for each in said {
        let now = each.says.inputs[0].now.as_ref();
        let name = now.map(|now| format!("{} {}", now.name, now.sure));
        let last = outline.last();
        if last.is_none_or(|last| last.0 != each.sound || last.2 != name) {
            outline.push((each.sound.clone(), each.says.time, name));
        }
    }
    outline
}

/// `WRITE_EXAMPLES=1 cargo test strings_that_somebody_strums` writes the file again.
#[test]
fn strings_that_somebody_strums() {
    let (net, _) = model::load(None);
    let mut said = Vec::new();
    for (name, silence, strums) in SOUNDS {
        for says in lines_of(&strummed(*silence, strums), &net) {
            let sound = (*name).to_owned();
            said.push(Said { sound, says });
        }
    }
    if std::env::var_os("WRITE_EXAMPLES").is_some() {
        let line = |each: &Said| serde_json::to_string(each).unwrap() + "\n";
        let text: String = said.iter().map(line).collect();
        std::fs::write(Path::new(FILE), text).unwrap();
    }
    let file = std::fs::read_to_string(FILE).unwrap();
    let examples: Vec<Said> = file
        .lines()
        .map(|line| serde_json::from_str(line).unwrap())
        .collect();
    let (got, want) = (outline(&said), outline(&examples));
    assert_eq!(got.len(), want.len());
    for (got, want) in got.iter().zip(&want) {
        assert_eq!((&got.0, &got.2), (&want.0, &want.2));
        assert!(
            (got.1 - want.1).abs() <= 100 * MILLISECOND,
            "{} of {}: {got:?}",
            want.1,
            want.0
        );
    }
}

/// `control` begins a loop with the strike of the first chord, so it has to know it soon.
#[test]
fn a_line_comes_soon_after_each_strike() {
    let (net, _) = model::load(None);
    let lines = lines_of(&strummed(0.5, &[AM, F, C]), &net);
    for struck in [500, 2500, 4500] {
        let struck = struck * MILLISECOND;
        let is_near = |at: &i64| (at - struck).abs() <= 40 * MILLISECOND;
        let first = lines
            .iter()
            .find(|line| line.inputs[0].strikes.iter().any(is_near));
        let after = first.unwrap().time - struck;
        assert!(after <= 100 * MILLISECOND, "{struck}: {after}");
    }
}
