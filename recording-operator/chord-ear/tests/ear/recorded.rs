//! What the first ear, a program in Go, said about made-up music. That ear was here before this
//! one, and `testdata/ear.jsonl` has what it knew after each tenth of a second.

use chord_ear::net::{Model, Net};
use chord_ear::{Beat, Ear, State};
use serde::Deserialize;
use std::sync::Arc;

use super::band::{Band, louder};
use super::guitarist::Guitarist;
use super::*;

/// One line of the file: a sound, and each state that differs from the one before it.
#[derive(Deserialize)]
struct Recorded {
    sound: String,
    rate: usize,
    decibels: f64,
    net: bool,
    /// How long after the ear somebody hears it, in nanoseconds.
    late: i64,
    /// The seconds between two beats of a clock, or 0 without one.
    beat: f64,
    /// The number of the tenth of a second, and what the ear knew after it.
    states: Vec<(usize, String)>,
}

/// Returns a sound of the file at its rate and level, as numbers of 16 bits.
fn sound(name: &str, rate: usize, decibels: f64) -> Vec<f32> {
    let mut guitarist = Guitarist::new(77);
    let sound = match name {
        "strummed" => Band::strummed(14.0, &[C, A + MINOR, F, G]),
        "picked" => {
            guitarist.chords(6, true);
            guitarist.sound()
        }
        "melody" => {
            guitarist.melody(8);
            guitarist.chord_after_melody();
            guitarist.sound()
        }
        _ => {
            let mut band = Band::new(3);
            let drums = band.drums(6 * RATE, 0.5);
            band.mix(&[&drums])
        }
    };
    let sound = louder(&sound, decibels);
    let samples = (sound.len() - 1) * rate / RATE;
    let between = |at: usize| {
        let place = at as f64 * RATE as f64 / rate as f64;
        let (first, share) = (place as usize, place.fract() as f32);
        let sample = sound[first] * (1.0 - share) + sound[(first + 1).min(sound.len() - 1)] * share;
        (sample * 32768.0).round() / 32768.0
    };
    (0..samples).map(between).collect()
}

/// All that a state has, in one line.
fn told(state: &State) -> String {
    let told = |heard: &Heard| {
        let sure = if heard.sure { "" } else { "?" };
        format!("{}{sure} {} {}", heard.chord.name(), heard.from, heard.to)
    };
    let one = |heard: &Option<Heard>| heard.as_ref().map_or("-".to_owned(), told);
    let past: Vec<String> = state.past.iter().map(told).collect();
    format!(
        "{} {} | {} | {} | {}",
        state.beat,
        state.alone,
        one(&state.now),
        one(&state.next),
        past.join(", ")
    )
}

#[test]
fn the_ear_says_the_same_as_the_one_before_it() {
    for line in include_str!("../../testdata/ear.jsonl").lines() {
        let want: Recorded = serde_json::from_str(line).unwrap();
        let mut ear = if want.net {
            Ear::with_net(want.rate as u32, Box::new(Net::new(Arc::new(Model::own()))))
        } else {
            Ear::new(want.rate as u32)
        }
        .unwrap();
        ear.later(want.net);
        let (mut state, mut last, mut beats) = (State::default(), String::new(), 0);
        let mut states = Vec::new();
        let sound = sound(&want.sound, want.rate, want.decibels);
        for (tenth, block) in sound.chunks(want.rate / 10).enumerate() {
            while want.beat > 0.0 && f64::from(beats) * want.beat * 1e9 < ear.heard() as f64 {
                ear.beat(Beat {
                    at: (f64::from(beats) * want.beat * 1e9) as i64,
                    place: beats % 4,
                    meter: 4,
                });
                beats += 1;
            }
            ear.hear(block);
            ear.at(ear.heard() - want.late, &mut state);
            let now = told(&state);
            if now != last {
                states.push((tenth, now.clone()));
                last = now;
            }
        }
        for (got, want) in states.iter().zip(&want.states) {
            assert_eq!(got, want, "{}", line.split("states").next().unwrap());
        }
        assert_eq!(states.len(), want.states.len(), "{}", want.sound);
    }
}
