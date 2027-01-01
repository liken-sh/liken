//! When somebody struck the strings. A loop that somebody plays begins with a strike and ends after
//! two bars without one.

use std::f64::consts::TAU;

use super::band::{Band, add, louder};
use super::guitarist::{Guitarist, Held};
use super::*;

const AM: Held = [0, 45, 52, 57, 60, 64];
const F_MAJOR: Held = [41, 48, 53, 57, 60, 65];

/// An eighth at 100 beats a minute.
const EIGHTH: f64 = 0.3;

/// How long the last chord rings.
const RINGS: f64 = 6.0;

const LEVELS: [f64; 4] = [-40.0, -20.0, 0.0, 6.0];

/// The strikes that the ear finds in a sound, in seconds. Where the sound itself begins, as in the
/// middle of a hum, there can be one more.
fn heard(sound: &[f32]) -> Vec<f64> {
    let mut ear = listens();
    ear.hear(sound);
    let strikes = ear.strikes().map(|at| at as f64 / SECOND as f64);
    strikes.filter(|at| *at > 0.05).collect()
}

/// The ear finds no strike that isn't there, and never misses two in a row. A strum takes up to 0.06 s,
/// so its time isn't exact.
#[track_caller]
fn finds(sound: &[f32], struck: &[f64]) {
    for decibels in LEVELS {
        let found = heard(&louder(sound, decibels));
        let is_near = |one: f64, other: f64| (one - other).abs() <= 0.05;
        let real = |at: &f64| struck.iter().any(|strike| is_near(*at, *strike));
        let has = |strike: &f64| found.iter().any(|at| is_near(*at, *strike));
        assert!(
            found.iter().all(real) && struck.windows(2).all(|two| two.iter().any(has)),
            "at {decibels} dB it found {found:.2?}, want {struck:.2?}"
        );
    }
}

/// Strums eighths, and lets the last chord ring. Returns the times too.
fn strummed(seed: u64) -> (Guitarist, Vec<f64>) {
    let mut guitarist = Guitarist::new(seed);
    let times: Vec<f64> = (0..33).map(|i| 0.5 + f64::from(i) * EIGHTH).collect();
    for (i, at) in times.iter().enumerate() {
        let to = if i == 32 { at + RINGS } else { at + EIGHTH };
        guitarist.strum([AM, F_MAJOR][i / 8 % 2], *at, to, i % 2 == 1);
    }
    (guitarist, times)
}

#[test]
fn every_strum_is_a_strike_and_a_chord_that_rings_is_none() {
    for seed in 0..4 {
        let (mut guitarist, times) = strummed(seed);
        finds(&guitarist.sound(), &times);
    }
}

/// One string after the other, and all of them ring on.
#[test]
fn every_picked_string_is_a_strike() {
    for seed in 0..4 {
        let mut guitarist = Guitarist::new(seed);
        let times: Vec<f64> = (0..32).map(|i| 0.5 + f64::from(i) * EIGHTH).collect();
        for (i, at) in times.iter().enumerate() {
            let held = [AM, F_MAJOR][i / 8 % 2];
            let mut one = Held::default();
            let string = [1, 3, 4, 5][i % 4];
            one[string] = held[string];
            guitarist.strum(one, *at, at + 4.0 * EIGHTH, false);
        }
        finds(&guitarist.sound(), &times);
    }
}

/// A microphone hears the metronome beside the guitar, more than 15 dB weaker than the strums.
#[test]
fn a_metronome_beside_a_chord_that_rings_is_no_strike() {
    let (mut guitarist, times) = strummed(1);
    let mut sound = guitarist.sound();
    for beat in 0..26 {
        let from = ((0.5 + f64::from(beat) * 2.0 * EIGHTH) * RATE as f64) as usize;
        for (i, sample) in sound.iter_mut().skip(from).take(RATE / 10).enumerate() {
            let at = i as f64 / RATE as f64;
            *sample += (0.009 * (TAU * 2000.0 * at).sin() * (-at / 0.03).exp()) as f32;
        }
    }
    finds(&sound, &times);
}

/// A mains hum with its harmonics, and noise.
#[test]
fn hum_and_noise_are_no_strikes() {
    let mut band = Band::new(3);
    let sound: Vec<f32> = (0..60 * RATE)
        .map(|i| {
            let turn = TAU * 50.0 * i as f64 / RATE as f64;
            let hum: f64 = (1..8)
                .map(|n| (turn * f64::from(n)).sin() / f64::from(n))
                .sum();
            (0.01 * hum + 0.003 * band.normal()) as f32
        })
        .collect();
    for decibels in LEVELS {
        let found = heard(&louder(&sound, decibels));
        assert!(
            found.iter().all(|at| *at < 0.1),
            "at {decibels} dB: {found:?}"
        );
    }
}

/// Somebody plays a verse 10 dB softer right after a loud chorus.
#[test]
fn soft_strums_after_loud_ones_are_strikes() {
    let (mut guitarist, mut times) = strummed(2);
    let loud = guitarist.sound();
    let (mut soft, later) = strummed(3);
    let begins = times[32] + 1.0;
    let mut sound: Vec<f64> = loud.iter().map(|sample| f64::from(*sample)).collect();
    sound.truncate((begins * RATE as f64) as usize);
    let verse: Vec<f64> = soft
        .sound()
        .iter()
        .map(|sample| f64::from(*sample))
        .collect();
    let first = sound.len();
    sound.resize(first + verse.len(), 0.0);
    add(&mut sound, &verse, first, 0.316);
    let sound: Vec<f32> = sound.iter().map(|sample| *sample as f32).collect();
    times.extend(later.iter().map(|at| at + begins));
    finds(&sound, &times);
}

#[test]
fn another_song_has_no_strikes_yet() {
    let mut ear = listens();
    ear.hear(&strummed(1).0.sound());
    assert!(ear.strikes().count() > 0);
    ear.restart();
    assert_eq!(ear.strikes().count(), 0);
}
