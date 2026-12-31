//! A person hears the same song at once or later, and at any volume.

use std::collections::BTreeMap;
use std::sync::Arc;

use chord_ear::net::{Model, Net};

use super::band::{Band, add, deep, louder, loudness, steps};
use super::*;

/// The ways in which a person hears a song: at once, and after the splitter.
#[derive(Clone, Copy)]
struct Way {
    net: bool,
    late: i64,
}

const AT_ONCE: Way = Way {
    net: false,
    late: 0,
};
const LATER: Way = Way {
    net: false,
    late: SPLITTER_LATE,
};
const LATER_WITH_OUR_NET: Way = Way {
    net: true,
    late: SPLITTER_LATE,
};
const MUCH_LATER: Way = Way {
    net: true,
    late: 79 * SECOND / 10,
};

/// What a person reads each tenth of a second.
fn shown(sound: &[f32], way: Way) -> Vec<String> {
    let mut ear = if way.net {
        listens_with(Net::new(Arc::new(Model::own())))
    } else {
        listens()
    };
    let read = |sound: &[f32; RATE / 10]| {
        ear.hear(sound);
        let now = known(&ear, way.late).now;
        now.map_or("nothing".to_owned(), |now| {
            format!("{} {}", now.chord.name(), now.sure)
        })
    };
    sound
        .as_chunks::<{ RATE / 10 }>()
        .0
        .iter()
        .map(read)
        .collect()
}

/// A piano that plays G, D, Em, and C below middle C, with a bass and drums, from a phone that is
/// quiet. Each chord lasts two seconds.
fn low_song(seconds: usize) -> Vec<f32> {
    let mut band = Band::new(6);
    band.cents = 0.0;
    let samples = seconds * RATE;
    let (mut hands, mut bass) = (vec![0.0; samples], vec![0.0; samples]);
    for (at, chord) in (0..seconds)
        .step_by(2)
        .zip([G, D, E + MINOR, C].into_iter().cycle())
    {
        for strike in [0.0, 0.75, 1.5] {
            for step in steps(chord) {
                let class = (chord + step) % 12;
                let note = if class < 4 { 60 + class } else { 48 + class };
                let sound = band.piano(note as f64, RATE);
                add(
                    &mut hands,
                    &sound,
                    ((at as f64 + strike) * RATE as f64) as usize,
                    0.4,
                );
            }
        }
        for eighth in 0..8 {
            add(
                &mut bass,
                &band.pluck(deep(chord), RATE / 4, 0.997, 0.4),
                at * RATE + eighth * RATE / 4,
                1.0,
            );
        }
    }
    let drums = band.drums(samples, 0.5);
    let sound = band.mix(&[&hands, &bass, &drums]);
    let level = loudness(&sound.iter().copied().map(f64::from).collect::<Vec<_>>());
    louder(&sound, 20.0 * (0.005 / level).log10())
}

/// Chords below middle C are the most usual ones on a piano. Someone who plays along to them can never
/// be left without a name.
#[track_caller]
fn has_a_name_all_the_time(way: Way, sure: usize) {
    let shown = &shown(&low_song(40), way)[120..];
    let mut times = BTreeMap::new();
    for name in shown {
        *times.entry(&name[..]).or_insert(0) += 1;
    }
    assert_eq!(times.get("nothing"), None);
    let right: usize = ["G true", "D true", "Em true", "C true"]
        .iter()
        .filter_map(|name| times.get(name))
        .sum();
    assert!(
        right * 100 >= sure * shown.len(),
        "it shows {times:?}, want {sure}% sure and right"
    );
}

#[test]
fn low_chords_have_a_name_at_once() {
    has_a_name_all_the_time(AT_ONCE, 60);
}

#[test]
fn low_chords_have_a_name_later() {
    has_a_name_all_the_time(LATER, 95);
}

#[test]
fn low_chords_have_a_name_with_our_net() {
    has_a_name_all_the_time(LATER_WITH_OUR_NET, 95);
}

#[test]
fn low_chords_have_a_name_much_later() {
    has_a_name_all_the_time(MUCH_LATER, 95);
}

/// A phone at half of its volume plays the same song.
#[track_caller]
fn the_level_changes_no_name(way: Way) {
    let sound = low_song(30);
    let want = shown(&sound, way);
    for decibels in [20.0, 10.0, -6.0, -12.0, -20.0] {
        let got = shown(&louder(&sound, decibels), way);
        let others = got
            .iter()
            .zip(&want)
            .filter(|(got, want)| got != want)
            .count();
        assert!(
            others * 50 <= want.len(),
            "{others} of {} are others at {decibels} dB",
            want.len()
        );
    }
}

#[test]
fn the_level_changes_no_name_at_once() {
    the_level_changes_no_name(AT_ONCE);
}

#[test]
fn the_level_changes_no_name_later() {
    the_level_changes_no_name(LATER_WITH_OUR_NET);
}
