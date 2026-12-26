//! What the page makes of a voice or an instrument, through the lines that
//! `control` sends about it.
use std::f64::consts::TAU;

use crate::{history::Pitch, stream::Heard, studio::Studio};

/// Hears a pitch that is this many cents above A4 at each second, or none.
/// `control` names the nearest note of each instant.
fn sing(seconds: f64, cents: impl Fn(f64) -> Option<f64>) -> Studio {
    let mut studio = Studio::default();
    let mut named = 69.0;
    for line in 0..(seconds * 20.0).round() as u32 {
        let now = f64::from(line) / 20.0;
        let mut track = serde_json::json!({"name": "voice", "peak": -12});
        if let Some(cents) = cents(now) {
            let exact = 69.0 + cents / 100.0;
            if (exact - named).abs() > 0.55 {
                named = exact.round();
            }
            track["pitch"] = serde_json::json!({
                "note": named as u8, "cents": ((exact - named) * 100.0).clamp(-50.0, 50.0),
                "hertz": 442.0 * (cents / 1200.0).exp2(),
            });
        }
        let line = serde_json::json!({
            "state": "ready", "now": now * 1000.0, "tracks": [track],
            "tuner": {"state": "listening", "reference": 442},
        });
        studio.hear(&Heard::Line(line.to_string()), now);
    }
    studio
}

fn pitch(studio: &Studio) -> &Pitch {
    &studio.history.tracks["voice"].pitch
}

fn keys(studio: &Studio) -> Vec<u8> {
    pitch(studio).notes.iter().map(|note| note.key).collect()
}

#[test]
fn a_vibrato_is_one_note_and_its_middle_is_the_reading() {
    let depths = [15.0, 40.0, 70.0];
    let rates = [4.0, 5.5, 7.0];
    let cases = depths.iter().flat_map(|depth| {
        rates.iter().flat_map(move |rate| {
            let centers = [-20.0, 0.0, 20.0, 45.0];
            centers.map(|center| (*depth, *rate, center))
        })
    });
    for ((depth, rate, center), phase) in cases.flat_map(|c| [0.0, 0.25, 0.5, 0.75].map(|p| (c, p)))
    {
        let name = format!("{depth} cents at {rate} Hz around {center}, from {phase}");
        let turn = |at: f64| center + depth * ((at * rate + phase) * TAU).sin();
        let studio = sing(4.0, |at| Some(turn(at)));
        let holder = studio.history.turn.holder.as_deref();
        assert_eq!(holder, Some("voice"), "{name}");
        assert_eq!(keys(&studio).len(), 1, "{name}: {:?}", keys(&studio));
        let reading = pitch(&studio).reading(3.95).unwrap();
        let read = f64::from(reading.key) * 100.0 - 6900.0 + reading.cents.unwrap();
        assert!((read - center).abs() < 6.0, "{name}: {read}");
    }
}

/// Half steps, with a little error in each, and leaps with a vibrato.
#[test]
fn a_real_change_of_note_starts_a_new_one_within_a_tenth_of_a_second() {
    let vibrato = |at: f64| 30.0 * (at * 5.5 * TAU).sin();
    let cases: [(&str, &[f64], f64); 3] = [
        ("half steps", &[0.0, 100.0, 200.0, 300.0, 200.0, 100.0], 0.0),
        ("out of tune", &[-15.0, 95.0, 190.0, 310.0, 205.0], 0.0),
        ("leaps", &[0.0, 200.0, 700.0, 300.0, -500.0], 1.0),
    ];
    for (name, steps, depth) in cases {
        let step = |at: f64| ((at + 1e-9) / 0.6) as usize;
        let length = steps.len() as f64 * 0.6;
        let sung = |at: f64| steps[step(at)] + depth * vibrato(at);
        let nearest = |cents: &f64| (69.0 + cents / 100.0).round() as u8;
        let want: Vec<u8> = steps.iter().map(nearest).collect();
        assert_eq!(keys(&sing(length, |at| Some(sung(at)))), want, "{name}");
        for change in 1..steps.len() {
            let soon = sing(change as f64 * 0.6 + 0.15, |at| Some(sung(at)));
            assert_eq!(keys(&soon), want[..=change], "{name}, change {change}");
            let start = pitch(&soon).notes[change].start();
            assert!(
                (start - change as f64 * 0.6).abs() < 0.01,
                "{name}: {start}"
            );
        }
    }
}

#[test]
fn a_slide_passes_each_note_at_most_once() {
    for (name, from, to, length, want) in [
        (
            "a string up from 90 cents flat",
            -90.0,
            0.0,
            8.0,
            vec![68, 69],
        ),
        (
            "a slow slide over a whole tone",
            0.0,
            200.0,
            2.0,
            vec![69, 70, 71],
        ),
        (
            "a fast slide over a whole tone",
            0.0,
            200.0,
            0.25,
            vec![69, 71],
        ),
    ] {
        let sung = |at: f64| from + (to - from) * ((at - 1.0) / length).clamp(0.0, 1.0);
        let keys = keys(&sing(length + 2.5, |at| Some(sung(at))));
        assert!(keys.is_sorted(), "{name}: {keys:?}");
        assert!(keys.len() <= 3, "{name}: {keys:?}");
        assert_eq!(
            (keys[0], keys.last()),
            (want[0], want.last()),
            "{name}: {keys:?}"
        );
    }
}

#[test]
fn a_pitch_is_measured_from_its_note_beyond_half_a_step() {
    let studio = sing(3.0, |at| Some(70.0 * (at * 5.0 * TAU).sin()));
    let cents = pitch(&studio).notes[0]
        .points
        .iter()
        .map(|(_, cents)| *cents);
    assert!(cents.reduce(f64::max).unwrap() > 60.0);
}

/// Somebody can hold one note for an hour, such as a drone.
#[test]
fn a_long_note_keeps_only_what_the_page_can_show() {
    let studio = sing(3600.0, |at| Some(8.0 * (at / 600.0).min(1.0)));
    let note = &pitch(&studio).notes[0];
    assert!(note.points.len() < 320, "{}", note.points.len());
    assert_eq!(note.start(), 0.0);
    assert!(studio.history.tracks["voice"].detail.len() < 320);
}

#[test]
fn only_a_note_that_holds_keeps_the_page_open() {
    let blips = |at: f64| (at < 1.0 || at % 10.0 < 0.2).then_some(0.0);
    let studio = sing(60.0, blips);
    assert!(!studio.history.flowing(60.0));
    let studio = sing(25.0, blips);
    assert!(studio.history.flowing(25.0));
}
