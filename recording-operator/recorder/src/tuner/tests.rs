//! The detector and the ear against what the tuner in Go heard, and against the pitch that
//! a sound really has.

use super::ear::{BLOCKS_PER_SECOND, Ear, Heard, Pitch};
use super::pitch::Detector;
use super::sounds::Sound;
use super::track::{Track, apart};

/// How far a pitch may be from the one of the tuner in Go, in cents. Both do the same
/// arithmetic, and only the sine and the logarithm of their libraries differ in the last
/// digit. A steady tone is already up to 0.1 cents off, and nobody sees less than 0.1 on the
/// page.
const SAME: f64 = 1e-6;

fn sounds() -> Vec<Sound> {
    include_str!("../../testdata/tuner-sounds.jsonl")
        .lines()
        .map(Sound::read)
        .collect()
}

/// Compares the pitches of a channel, where 0 is none.
fn assert_same(got: &[f64], want: &[f64], what: &str) {
    assert_eq!(got.len(), want.len(), "{what}");
    for (block, (got, want)) in got.iter().zip(want).enumerate() {
        let is_same = got == want || (*got > 0.0 && *want > 0.0 && apart(*got, *want) <= SAME);
        assert!(is_same, "{what}, number {block}: got {got}, want {want}");
    }
}

#[test]
fn the_detector_finds_what_the_one_in_go_found() {
    for sound in sounds() {
        let mut detector = Detector::new(sound.rate);
        let block = (sound.rate / BLOCKS_PER_SECOND) as usize;
        for (channel, want) in sound.render().iter().zip(&sound.detected) {
            // The ear's test asks a detector after each block, so some are enough here.
            let ends = (4..channel.len() / block).step_by(5);
            let (got, want): (Vec<f64>, Vec<f64>) = ends
                .map(|at| {
                    let found = detector.detect(&channel[..(at + 1) * block]);
                    (found.unwrap_or(0.0), want[at])
                })
                .unzip();
            assert_same(&got, &want, &sound.name);
        }
    }
}

/// What an ear says after each block of a sound.
fn hear(sound: &Sound) -> Vec<Heard> {
    let channels = sound.render();
    let block = (sound.rate / BLOCKS_PER_SECOND) as usize;
    let mut ear = Ear::new(sound.rate, channels.len());
    (0..channels[0].len() / block)
        .map(|at| {
            let parts: Vec<&[f32]> = channels
                .iter()
                .map(|samples| &samples[at * block..][..block])
                .collect();
            ear.hear(&parts.concat())
        })
        .collect()
}

fn digits(flags: impl Iterator<Item = bool>) -> String {
    flags.map(|flag| if flag { '1' } else { '0' }).collect()
}

#[test]
fn the_ear_shows_what_the_one_in_go_showed() {
    for sound in sounds() {
        let heard = hear(&sound);
        assert_eq!(
            digits(heard.iter().map(|h| h.plays)),
            sound.plays,
            "whether somebody plays {}",
            sound.name
        );
        for (channel, want) in sound.pitches.iter().enumerate() {
            let pitches = || heard.iter().map(|h| h.pitches[channel]);
            let got: Vec<f64> = pitches().map(|p| p.map_or(0.0, |p| p.hertz)).collect();
            assert_same(&got, want, &sound.name);
            let several = digits(pitches().map(|p| p.is_some_and(|p| p.several)));
            assert_eq!(several, sound.several[channel], "{}", sound.name);
        }
    }
}

/// A sine of a level in dBFS.
fn tone(rate: u32, samples: usize, hertz: f64, level: f64) -> Vec<f32> {
    let amplitude = 2_f64.sqrt() * 10_f64.powf(level / 20.0);
    (0..samples)
        .map(|index| {
            let turns = hertz * index as f64 / f64::from(rate);
            (amplitude * (std::f64::consts::TAU * turns + 0.7).sin()) as f32
        })
        .collect()
}

#[test]
fn a_steady_tone_is_exact_over_the_whole_range() {
    let mut detector = Detector::new(16_000);
    let mut hertz = 30.87;
    while hertz < 2100.0 {
        let sound = tone(16_000, detector.window(), hertz, -20.0);
        let got = detector.detect(&sound).unwrap();
        assert!(apart(got, hertz) <= 0.1, "got {got}, want {hertz}");
        hertz *= 1.09;
    }
}

#[test]
fn the_mains_hide_no_string_in_tune() {
    let mut detector = Detector::new(16_000);
    for reference in [415.0, 432.0, 440.0, 442.0] {
        for note in [28, 31, 33, 35, 38, 40, 43, 45, 47, 50, 55] {
            for cents in [-5.0, 0.0, 5.0] {
                let hertz = reference * ((f64::from(note - 69) + cents / 100.0) / 12.0).exp2();
                let sound = tone(16_000, detector.window(), hertz, -20.0);
                let got = detector.detect(&sound).unwrap_or(0.0);
                assert!(apart(got, hertz) <= 0.1, "got {got}, want {hertz}");
            }
        }
    }
}

#[test]
fn a_sound_that_is_too_short_has_no_pitch() {
    assert_eq!(Detector::new(48_000).detect(&[0.1; 100]), None);
}

/// Notes of 0.3 seconds are too short to tune by.
#[test]
fn nobody_holds_a_note_in_a_row_of_short_ones() {
    let rate = 16_000;
    let samples = 2 * rate as usize;
    let (low, high) = (
        tone(rate, samples, 392.0, -20.0),
        tone(rate, samples, 523.25, -20.0),
    );
    let sound: Vec<f32> = (0..samples)
        .map(|at| if at % 9600 < 4800 { low[at] } else { high[at] })
        .collect();
    let mut ear = Ear::new(rate, 1);
    let heard: Vec<Heard> = sound.chunks(800).map(|block| ear.hear(block)).collect();
    assert!(heard.iter().any(|heard| heard.pitches[0].is_some()));
    assert!(!heard.iter().any(|heard| heard.plays));
}

/// Two microphones on one trumpet are almost as loud, and the page must not jump from one to
/// the other.
#[test]
fn two_loud_channels_do_not_take_turns() {
    let rate = 16_000;
    let sways = |sign: f64| -> Vec<f32> {
        let sway = |at: usize| (std::f64::consts::TAU * at as f64 / f64::from(rate)).sin();
        tone(rate, 2 * rate as usize, 466.16, -20.0)
            .iter()
            .enumerate()
            .map(|(at, value)| value * 10_f64.powf(sign * 1.5 * sway(at) / 20.0) as f32)
            .collect()
    };
    let (first, second) = (sways(1.0), sways(-1.0));
    let mut ear = Ear::new(rate, 2);
    let shown: Vec<bool> = first
        .chunks(800)
        .zip(second.chunks(800))
        .map(|(first, second)| ear.hear(&[first, second].concat()))
        .skip(10)
        .map(|heard| {
            let [first, second] = heard.pitches[..] else {
                panic!("want two channels");
            };
            assert!(first.is_some() != second.is_some());
            first.is_some()
        })
        .collect();
    assert!(shown.iter().all(|first| *first == shown[0]), "{shown:?}");
}

#[test]
fn a_sample_that_is_no_number_does_not_stay() {
    let mut ear = Ear::new(16_000, 1);
    let mut sound = tone(16_000, 16_000, 220.0, -20.0);
    sound[10] = f32::NAN;
    sound[11] = f32::INFINITY;
    let last = sound.chunks(800).map(|block| ear.hear(block)).last();
    let Some(Pitch { hertz, several }) = last.unwrap().pitches[0] else {
        panic!("want a pitch");
    };
    assert!(apart(hertz, 220.0) < 0.1 && !several, "got {hertz}");
}

/// The pitch of a track after each block, where 0 is none.
fn follow(heard: &[f64]) -> Vec<f64> {
    let mut track = Track::default();
    heard
        .iter()
        .map(|hertz| {
            track.hear(Some(*hertz).filter(|hertz| *hertz > 0.0));
            track.hertz().unwrap_or(0.0)
        })
        .collect()
}

/// A mistake of the detector is an octave or a fifth, and comes once.
#[test]
fn a_track_doubts_one_wrong_pitch_and_a_short_breath() {
    let heard = [220., 220., 440., 220., 0., 0., 220., 330., 330., 0., 0., 0.];
    let want = [
        0., 220., 220., 220., 220., 220., 220., 220., 330., 330., 330., 0.,
    ];
    assert_same(&follow(&heard), &want, "the track");
}

#[test]
fn a_track_follows_a_wide_vibrato() {
    let sway = |block: u32, cents: f64| {
        let turns = 5.5 * f64::from(block) / f64::from(BLOCKS_PER_SECOND);
        440.0 * (cents * (std::f64::consts::TAU * turns).sin() / 1200.0).exp2()
    };
    for cents in [15.0, 40.0, 70.0, 100.0] {
        let heard: Vec<f64> = (0..5 * BLOCKS_PER_SECOND).map(|b| sway(b, cents)).collect();
        let shown = follow(&heard);
        for (block, (shown, heard)) in shown.iter().zip(&heard).enumerate().skip(1) {
            assert!(apart(*shown, *heard) <= 4.0, "{cents} cents, block {block}");
        }
    }
}

/// Somebody who turns a peg looks at the number while it moves, and a steady string must stand
/// still.
#[test]
fn a_track_follows_a_peg_and_calms_a_steady_string() {
    let sharp = |cents: f64| 110.0 * (cents / 1200.0).exp2();
    let peg: Vec<f64> = (0..40).map(|block| sharp(f64::from(block) * 4.0)).collect();
    for (shown, heard) in follow(&peg).iter().zip(&peg).skip(1) {
        assert!(apart(*shown, *heard) <= 4.0);
    }
    let steady: Vec<f64> = (0..40)
        .map(|block| sharp(f64::from(block % 2) - 0.5))
        .collect();
    let last = follow(&steady)[39];
    assert!(apart(last, 110.0) <= 0.3, "got {last}");
}
