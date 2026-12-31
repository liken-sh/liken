//! Songs with a clock.

use chord_ear::{Beat, SECOND};

use super::band::Band;
use super::*;

#[test]
fn a_chord_of_a_clock_comes_on_a_beat() {
    let mut ear = listens();
    let sound = Band::strummed(41.0, &[C, A + MINOR, F, G]);
    for (beat, sound) in sound.as_chunks::<{ RATE / 2 }>().0.iter().enumerate() {
        ear.beat(Beat {
            at: beat as i64 * SECOND / 2,
            place: beat as u32 % 4,
            meter: 4,
        });
        ear.hear(sound);
    }
    let state = known(&ear, 0);
    let next = state.next.unwrap();
    assert_eq!(
        (state.beat, next.chord.name(), next.from),
        (SECOND / 2, "Am", 42 * SECOND)
    );
    ear.clock_stopped();
    assert_eq!(known(&ear, 0).beat, 0);
}

/// A clock that nobody hears any more says nothing about the chords after it.
#[test]
fn a_silent_clock_does_not_hold_a_chord() {
    let mut ear = listens();
    let sound = Band::strummed(20.0, &[C, A + MINOR, F, G]);
    for beat in 0..4 {
        ear.beat(Beat {
            at: beat * SECOND / 2,
            place: beat as u32,
            meter: 4,
        });
    }
    ear.hear(&sound);
    assert!(
        names(&known(&ear, 0)).starts_with("C Am F G C Am F G C Am"),
        "{}",
        names(&known(&ear, 0))
    );
}
