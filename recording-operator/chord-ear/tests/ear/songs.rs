use std::f64::consts::PI;

use chord_ear::{Beat, Ear, SECOND};

use super::band::{Band, hertz};
use super::*;

#[test]
fn it_names_the_chords_of_a_song() {
    let mut ear = listens();
    ear.hear(&Band::strummed(16.0, &[C, A + MINOR, F, G]));
    let state = known(&ear, 0);
    assert_eq!(
        names(&State {
            next: None,
            ..state.clone()
        }),
        "C Am F G C Am F G nothing"
    );
    for (i, heard) in state.past.iter().enumerate() {
        let want = i as i64 * 2 * SECOND;
        assert!(
            heard.sure && (heard.from - want).abs() <= 3 * SECOND / 10,
            "{heard:?}, want one from {want}"
        );
    }
}

#[test]
fn it_knows_what_comes_next_when_somebody_hears_the_sound_later() {
    let mut ear = listens();
    ear.hear(&Band::strummed(16.0, &[C, A + MINOR, F, G]));
    let state = known(&ear, 13 * SECOND / 2); // 9.5 s after the start
    assert_eq!(names(&state), "C Am F G C Am");
    let next = state.next.unwrap();
    assert!(
        next.sure && (next.from - 10 * SECOND).abs() <= 3 * SECOND / 10,
        "{next:?}"
    );
}

#[test]
fn it_predicts_a_chord_from_the_last_times() {
    let mut ear = listens();
    ear.hear(&Band::strummed(41.0, &[C, A + MINOR, F, G]));
    let next = known(&ear, 0).next.unwrap();
    assert!(next.sure && next.chord.name() == "Am", "{next:?}");
    assert!(
        (next.from - 42 * SECOND).abs() <= 3 * SECOND / 10,
        "{next:?}"
    );
}

#[test]
fn a_first_time_is_never_sure_of_what_comes_next() {
    let mut ear = listens();
    ear.hear(&Band::strummed(7.0, &[C, A + MINOR, F, G]));
    assert!(!known(&ear, 0).next.unwrap().sure);
}

#[test]
fn silence_has_no_chord() {
    let mut ear = listens();
    ear.hear(&Band::strummed(4.0, &[C, G]));
    ear.hear(&[0.0; 3 * RATE]);
    let state = known(&ear, 0);
    assert_eq!((state.now, state.next), (None, None));
    assert!(
        (SECOND..=3 * SECOND).contains(&ear.silent()),
        "{}",
        ear.silent()
    );
}

#[test]
fn noise_is_never_a_sure_chord() {
    let mut band = Band::new(1);
    let mut ear = listens();
    ear.hear(
        &(0..8 * RATE)
            .map(|_| (band.normal() * 0.1) as f32)
            .collect::<Vec<_>>(),
    );
    assert!(!known(&ear, 0).now.is_some_and(|now| now.sure));
}

/// A record that turns 2% too slowly is a third of a semitone low.
#[test]
fn it_hears_music_that_is_out_of_tune() {
    let sound = Band::strummed(12.0, &[C, A + MINOR, F, G]);
    let slow = |i: usize| {
        let at = i as f32 * 0.98;
        let next = sound[(at as usize + 1).min(sound.len() - 1)];
        sound[at as usize] + at.fract() * (next - sound[at as usize])
    };
    let mut ear = listens();
    ear.hear(&(0..sound.len()).map(slow).collect::<Vec<_>>());
    assert!(
        names(&known(&ear, 0)).starts_with("C Am F G C"),
        "{}",
        names(&known(&ear, 0))
    );
}

#[test]
fn a_restart_forgets_everything() {
    let sound = Band::strummed(9.0, &[E + MINOR, C, G, D]);
    let (mut fresh, mut used) = (listens(), listens());
    used.beat(Beat {
        at: 0,
        place: 0,
        meter: 4,
    });
    used.hear(&Band::strummed(11.0, &[C, F]));
    used.restart();
    fresh.hear(&sound);
    used.hear(&sound);
    assert_eq!(known(&used, 0), known(&fresh, 0));
}

#[test]
fn the_size_of_a_block_changes_nothing() {
    let sound = Band::strummed(6.0, &[C, G]);
    let (mut whole, mut parts) = (listens(), listens());
    whole.hear(&sound);
    for part in sound.chunks(317) {
        parts.hear(part);
    }
    assert_eq!(known(&parts, 0), known(&whole, 0));
}

#[test]
fn it_takes_the_rates_of_sound_cards() {
    for rate in [8000, 11025, 16000, 22050, 44100, 48000, 96000, 192_000] {
        let sample = |i: u32| {
            // A minor.
            let tone = |note| 0.1 * (f64::from(i) * 2.0 * PI * hertz(note) / f64::from(rate)).sin();
            [45.0, 57.0, 60.0, 64.0].map(tone).iter().sum::<f64>() as f32
        };
        let mut ear = Ear::new(rate).unwrap();
        assert!(ear.hear(&(0..2 * rate).map(sample).collect::<Vec<_>>()));
        assert_eq!(
            (name(known(&ear, 0).now), ear.heard()),
            ("Am", 2 * SECOND),
            "at {rate}"
        );
    }
}

#[test]
fn it_refuses_a_rate_that_no_sound_card_has() {
    for rate in [0, 7999, 192_001] {
        assert!(Ear::new(rate).is_err(), "{rate}");
    }
}
