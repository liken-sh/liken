//! When somebody heard the strikes of each input.

use super::room::*;
use crate::chords::splitter::Stage::Plays;
use crate::chords::state::ChordsOfInput;

const LATE: Option<f64> = Some(SPLIT);

/// The phone plays a chord each two seconds, and so does a guitar that begins later.
fn jam() -> Room {
    let mut room = Room::new(None);
    room.splitter_says(Plays, LATE);
    room.plays(&[C, F, G, NOTHING]);
    room.wait(0.5);
    room.strums(&[D, A, NOTHING]);
    room
}

#[test]
fn each_input_has_the_strikes_that_somebody_heard() {
    let mut room = jam();
    room.wait(3.0);
    assert_eq!(room.strikes("phone"), [] as [f64; 0]);
    assert_eq!(room.strikes("guitar"), [3.0, 1.0]);
    // People hear the phone 6.5 s later.
    room.wait(5.5);
    assert_eq!(room.strikes("phone"), [2.5, 0.5]);
    assert_eq!(room.strikes("guitar"), [8.5, 6.5]);
}

#[test]
fn a_strike_is_in_the_lines_for_ten_seconds() {
    let mut room = jam();
    room.wait(9.9);
    assert_eq!(room.strikes("guitar"), [9.9, 7.9]);
    room.wait(0.2);
    assert_eq!(room.strikes("guitar"), [8.1]);
    room.wait(2.0);
    assert_eq!(room.strikes("guitar"), [] as [f64; 0]);
}

/// The line goes out at once for a strike, and not for the end of its ten seconds.
#[test]
fn only_a_new_strike_is_news() {
    let with = |strikes: &[i64]| ChordsOfInput {
        strikes: strikes.to_vec(),
        ..ChordsOfInput::default()
    };
    for (old, new, is_news) in [
        (&[][..], &[][..], false),
        (&[], &[1], true),
        (&[1], &[1], false),
        (&[1], &[1, 2], true),
        (&[1, 2], &[2], false),
        (&[2], &[], false),
    ] {
        assert_eq!(with(new).is_news(&with(old)), is_news, "{old:?}, {new:?}");
    }
}
