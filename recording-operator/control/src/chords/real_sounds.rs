//! What the chord finder and the tuner said about strings that somebody plucks and strums, and
//! about a whole song, and what the page then shows (`testdata/README.md`).

use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::Deserialize;
use serde_json::value::RawValue;
use tokio::time::sleep;

use super::{Beside, HeardChords, TunersPlace};
use crate::facts::Facts;
use crate::feeds::chords::Lines;
use crate::feeds::lines::Hears;
use crate::now::Clock;
use crate::pages::Pages;
use crate::room::tuner::pitch_of;
use crate::time::{Span, Time};

/// How often the tuner says a pitch.
const STEP: Duration = Duration::from_millis(50);

/// Two seconds of each chord or string, one after the other.
#[derive(Deserialize)]
struct Strings {
    sound: String,
    /// What the tuner heard in each step, and 0 without a pitch.
    hertz: Vec<f64>,
    /// The steps whose pitch is the one of a chord.
    several: Vec<usize>,
    /// The lines of the chord finder, with the milliseconds at which they came.
    chords: Vec<Said>,
}

#[derive(Deserialize)]
struct Said {
    at: u64,
    line: Box<RawValue>,
}

/// Returns what the tuner's place has, each with the milliseconds since the first strike.
async fn in_the_place(strings: &Strings) -> Vec<(u64, String)> {
    // The chord finder counted from here.
    let clock = Clock::at(Time::from_nanoseconds(1_000_000 * 1_000_000_000));
    let (mut lines, last) = Lines::alone(clock.clone());
    let (mut place, mut before) = (TunersPlace::default(), None);
    let mut shown: Vec<(u64, String)> = Vec::new();
    let mut at = 0;
    for (step, hertz) in strings.hertz.iter().enumerate() {
        sleep(STEP).await;
        at += 50;
        for said in strings.chords.iter().filter(|said| said.at == at) {
            lines.hear(said.line.get().as_bytes()).unwrap();
        }
        let mut note = 0;
        if *hertz > 0.0 {
            note = pitch_of(*hertz, 440.0, before).note;
            before = Some(note);
        }
        let heard = heard(&last);
        let chords = &heard.0[0];
        let what = match place.look(clock.now(), chords, note, strings.several.contains(&step)) {
            Beside::Chord(chord) => chord.name,
            Beside::Note => note.to_string(),
            Beside::Nothing => continue,
        };
        if shown.last().is_none_or(|(_, last)| *last != what) {
            shown.push((at, what));
        }
    }
    shown
}

fn heard(last: &Arc<Mutex<HeardChords>>) -> HeardChords {
    last.lock().unwrap().clone()
}

fn strings(sound: &str) -> Strings {
    include_str!("../../testdata/chords/strings.jsonl")
        .lines()
        .map(|line| serde_json::from_str::<Strings>(line).unwrap())
        .find(|strings| strings.sound == sound)
        .unwrap()
}

#[tokio::test(start_paused = true)]
async fn strings_in_the_tuners_place() {
    for (sound, want) in [
        ("chords", "Am F C G Em"),
        ("tuning all strings", "40 45 50 55 59 64"),
        ("a melody", "57 59 60 62 64"),
        ("strings after chords", "Am C 50 55"),
        ("chords after strings", "45 50 G C"),
    ] {
        let shown = in_the_place(&strings(sound)).await;
        let names: Vec<_> = shown.into_iter().map(|(_, what)| what).collect();
        assert_eq!(names.join(" "), want, "{sound}");
    }
}

/// Somebody who changes chords each second reads each name while it still sounds. The first
/// chord after a silence takes longer, because the finder isn't sure of it yet.
#[tokio::test(start_paused = true)]
async fn a_chord_is_in_the_tuners_place_soon_after_the_strum() {
    let shown = in_the_place(&strings("chords")).await;
    assert_eq!(shown.len(), 5);
    for (at, chord) in &shown[1..] {
        assert!(
            at % 2000 <= 400,
            "{chord} is there {} ms after the strum",
            at % 2000
        );
    }
}

/// Returns what the line of the chords shows from now on, and how long it does. The chord of now
/// has a `>`, and the next one a `+`.
async fn chords_on_the_page(song: &str) -> Vec<(String, Span)> {
    #[derive(Deserialize)]
    struct Line {
        time: i64,
    }
    let time =
        |line: &str| Time::from_nanoseconds(serde_json::from_str::<Line>(line).unwrap().time);
    let clock = Clock::at(time(song.lines().next().unwrap()));
    let (mut lines, last) = Lines::alone(clock.clone());
    let mut pages = Pages::default();
    let mut states: Vec<(String, String, Span)> = Vec::new();
    for line in song.lines() {
        while clock.now() < time(line) {
            let f = Facts {
                now: clock.now(),
                chords: Some(heard(&last)),
                ..Facts::default()
            };
            let (page, _) = pages.draw(&f);
            let drawn = page.unwrap().r#loop.unwrap();
            let whole = format!("{:?} {:?} {:?}", drawn.bars, drawn.now, drawn.next);
            match states.last_mut().filter(|(before, ..)| *before == whole) {
                Some((.., lasts)) => *lasts += Span::millis(50),
                None => {
                    let bars = drawn.bars.iter().enumerate().skip(2).map(|(index, names)| {
                        let is = |at: &Option<screen_contract::ChordPlace>| {
                            at.as_ref().is_some_and(|at| at.bar == index + 1)
                        };
                        let mark = if is(&drawn.now) {
                            ">"
                        } else if is(&drawn.next) {
                            "+"
                        } else {
                            ""
                        };
                        format!("{mark}{}", names.first().map_or("?", |name| name))
                    });
                    states.push((whole, bars.collect::<Vec<_>>().join("|"), Span::millis(50)));
                }
            }
            sleep(STEP).await;
        }
        lines.hear(line.as_bytes()).unwrap();
    }
    states
        .into_iter()
        .map(|(_, line, lasts)| (line, lasts))
        .collect()
}

/// Near a change, the finder isn't sure for a moment, and says the chord of before only when it
/// knows where that ended. A person sees one chord after the other.
#[tokio::test(start_paused = true)]
async fn a_real_song_is_calm() {
    for (song, want) in [
        // People hear the phone itself, and the finder never knows the next chord.
        (
            include_str!("../../testdata/chords/direct.jsonl"),
            ">C|? >Am|? >F|? >C|? >G|? >Am|? >F|? >C|? >G|? >D|? >A|?",
        ),
        (
            include_str!("../../testdata/chords/split.jsonl"),
            ">D|+Em >Em|+C >C|+Am >Am|+F >F|+C >C|+G >G|+Am >Am|+F >F|+C >C|+G",
        ),
    ] {
        let states = chords_on_the_page(song).await;
        let shown: Vec<_> = states.iter().map(|(line, _)| &**line).collect();
        assert_eq!(shown.join(" "), want);
        // The piece begins and ends in the middle of a chord.
        for (line, lasts) in &states[1..states.len() - 1] {
            assert!(*lasts >= Span::millis(500), "{line} is there for {lasts:?}");
        }
    }
}
