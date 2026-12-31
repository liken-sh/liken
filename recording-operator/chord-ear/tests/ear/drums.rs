//! Drums have a pitch, and no chord.

use std::f64::consts::TAU;
use std::sync::Arc;

use chord_ear::net::{Model, Net};

use super::band::{Band, add, louder};
use super::*;

/// A kick on the first beat, a snare on the second, and cymbals, at 120 beats a minute. The kick has
/// a pitch, in Hz, and falls faster with a larger fall.
fn drums_alone(seconds: usize, pitch: f64, fall: f64) -> Vec<f32> {
    let mut band = Band::new(1);
    let sample = |i: usize| {
        let at = i as f64 / RATE as f64;
        let (kick, snare, cymbal) = (at % 1.0, (at + 0.5) % 1.0, at % 0.25);
        let kick =
            0.5 * (-kick * fall).exp() * (TAU * pitch * kick + 8.0 * (-kick * 50.0).exp()).sin();
        let snare =
            0.3 * (-snare * 15.0).exp() * (0.4 * (TAU * 190.0 * snare).sin() + 0.6 * band.normal());
        (kick + snare + 0.1 * (-cymbal * 60.0).exp() * band.normal()) as f32
    };
    (0..seconds * RATE).map(sample).collect()
}

/// Somebody who plays along to a song that begins with drums reads no name, though a kick and a snare
/// have a pitch. That's the net's work. The arithmetic alone can name such a kick.
#[test]
fn drums_alone_are_no_chord() {
    let model = Arc::new(Model::own());
    for (pitch, fall) in [
        (45.0, 8.0),
        (55.0, 8.0),
        (65.0, 8.0),
        (45.0, 20.0),
        (55.0, 20.0),
        (65.0, 20.0),
    ] {
        let drums = drums_alone(30, pitch, fall);
        for decibels in [0.0, -20.0] {
            let mut ear = listens_with(Net::new(Arc::clone(&model)));
            let mut named = 0;
            for sound in louder(&drums, decibels).as_chunks::<{ RATE / 10 }>().0 {
                ear.hear(sound);
                named += usize::from(
                    ear.heard() > 10 * SECOND && known(&ear, SPLITTER_LATE).now.is_some(),
                );
            }
            assert!(
                named * 20 <= 200,
                "{named} of 200 tenths have a name, with {pitch} Hz, {fall}, {decibels} dB"
            );
        }
    }
}

/// The lowest power chord of a guitar has only one note above the bass. When it rings for some
/// seconds, the high notes and the overtones are gone long before the low ones.
#[test]
fn a_low_power_chord_is_no_drum() {
    for every in [1, 2, 4] {
        let mut band = Band::new(3);
        let mut out = vec![0.0; 20 * RATE];
        for at in (0..20).step_by(every) {
            for note in [40.0, 47.0, 52.0] {
                add(
                    &mut out,
                    &band.pluck(note, every * RATE, 0.997, 0.6),
                    at * RATE,
                    1.0,
                );
            }
        }
        let mut ear = listens();
        for sound in band.mix(&[&out]).as_chunks::<{ RATE / 10 }>().0 {
            ear.hear(sound);
            let root = known(&ear, 0).now.map(|now| usize::from(now.chord.root));
            assert!(
                ear.heard() <= 2 * SECOND || root == Some(E),
                "every {every} s, {root:?} at {}",
                ear.heard()
            );
        }
        let now = known(&ear, SPLITTER_LATE).now.unwrap();
        assert!(
            now.sure && usize::from(now.chord.root) == E,
            "every {every} s, {now:?}"
        );
    }
}
