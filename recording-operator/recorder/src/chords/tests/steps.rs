//! What a player reads after each step of a song and of the splitter.

use super::room::*;
use crate::chords::MILLISECOND;
use crate::chords::splitter::Stage;

/// What happens at the start of a step.
enum Do {
    Nothing,
    Says(Stage, Option<f64>),
    Plays(&'static [i32]),
    Both(Stage, Option<f64>, &'static [i32]),
}

use Do::{Both, Nothing, Plays, Says};
use Stage::{Direct, Failed, Loading, Plays as Playing, Starting};

/// A step has how many seconds it takes, and what a player reads after it.
fn check(name: &str, steps: &[(f64, Do, &str)]) {
    let mut room = Room::new(None);
    room.wait(1.0);
    for (index, (seconds, act, want)) in steps.iter().enumerate() {
        match act {
            Nothing => {}
            Says(stage, delay) => room.splitter_says(*stage, *delay),
            Plays(chords) => room.plays(chords),
            Both(stage, delay, chords) => {
                room.splitter_says(*stage, *delay);
                room.plays(chords);
            }
        }
        room.wait(*seconds);
        assert_eq!(room.says("phone"), *want, "{name}, step {}", index + 1);
    }
    let ears = room.told.lock().unwrap().ears;
    assert!(ears <= 2, "{name}: {ears} ears for the songs of one phone");
}

const LATE: Option<f64> = Some(SPLIT);

#[test]
fn a_song_from_the_phone_itself() {
    check(
        "the phone itself",
        &[
            (1.0, Both(Direct, None, &[C, F, G]), "[C 1.0]"),
            (2.0, Nothing, "C [F 1.0]"),
            (2.0, Nothing, "C F [G 1.0]"),
            (5.0, Nothing, "C F [G 6.0]"),
        ],
    );
    check(
        "a phone that is paused for a moment",
        &[
            (1.0, Both(Direct, None, &[C, NOTHING]), "[C 1.0]"),
            (3.0, Nothing, "C"),
            (1.0, Plays(&[F]), "C [F 1.0]"),
        ],
    );
    check(
        "another song after a silence",
        &[
            (1.0, Both(Direct, None, &[C, NOTHING]), "[C 1.0]"),
            (10.0, Nothing, ""),
            (1.0, Plays(&[F]), "[F 1.0]"),
            (2.0, Plays(&[NOTHING]), "F"),
            (10.0, Nothing, ""),
            (1.0, Plays(&[G]), "[G 1.0]"),
        ],
    );
}

/// The finder has heard the next chord already.
#[test]
fn a_song_from_the_splitter() {
    check(
        "the split song",
        &[
            (1.0, Both(Starting, LATE, &[C, F, G, NOTHING]), "C in 5.5"),
            (6.5, Says(Playing, LATE), "[C 1.0] F in 1.0"),
            (2.0, Nothing, "C [F 1.0] G in 1.0"),
            (2.0, Nothing, "C F [G 1.0]"),
            (2.0, Says(Playing, None), ""),
        ],
    );
    check(
        "a song that nobody knows the delay of",
        &[(1.0, Plays(&[C, F, G]), ""), (4.0, Nothing, "")],
    );
    check(
        "a step of the splitter that is too slow",
        &[
            (
                9.5,
                Both(Playing, LATE, &[C, F, G, A, C, F]),
                "C [F 1.0] G in 1.0",
            ),
            (2.0, Says(Playing, None), ""),
            (0.1, Says(Playing, Some(8.5)), "C [F 0.1] G in 0.9"),
            (2.0, Nothing, "C F [G 1.1] A in 0.9"),
        ],
    );
    check(
        "another song while the last one still plays",
        &[
            (6.2, Both(Playing, LATE, &[C, NOTHING]), "C in 0.3"),
            (1.3, Plays(&[F, G]), "[C 1.0]"),
            (2.0, Nothing, "C F in 3.2"),
            (3.7, Nothing, "[F 0.5] G in 1.5"),
            (2.0, Nothing, "F [G 0.5]"),
        ],
    );
}

#[test]
fn a_switch_between_the_phone_and_the_splitter() {
    check(
        "from the split song to the phone",
        &[
            (
                7.5,
                Both(Playing, LATE, &[C, F, G, A, C, F]),
                "[C 1.0] F in 1.0",
            ),
            (0.2, Says(Direct, None), "C [A 0.2]"),
            (1.3, Nothing, "C A [C 1.0]"),
        ],
    );
    check(
        "from the phone to the split song",
        &[
            (5.0, Both(Direct, None, &[C, F, G, A, C, F]), "C F [G 1.0]"),
            (0.1, Says(Starting, LATE), "G in 6.4"),
            (6.6, Says(Playing, LATE), "C F [G 0.2] A in 0.8"),
        ],
    );
}

#[test]
fn a_splitter_that_cant_work() {
    check(
        "it loads its model while people hear the phone",
        &[
            (1.0, Both(Direct, None, &[C, F, G]), "[C 1.0]"),
            (2.0, Says(Loading, None), "C [F 1.0]"),
            (2.0, Says(Failed, None), "C F [G 1.0]"),
        ],
    );
    check(
        "it fails while it plays",
        &[
            (7.5, Both(Playing, LATE, &[C, F, G]), "[C 1.0] F in 1.0"),
            (0.1, Says(Failed, None), ""),
        ],
    );
    check(
        "it restarts in the middle of a song",
        &[
            (
                12.6,
                Both(Playing, LATE, &[C, F, G, A, C, F, G, A, C]),
                "C F G [A 0.1] C in 1.9",
            ),
            (0.1, Says(Loading, None), ""),
            (2.8, Nothing, ""),
            // It heard nothing before it started, and nobody hears the song for 6.5 seconds.
            (0.5, Says(Starting, LATE), "A in 5.0"),
            (4.0, Nothing, "A in 1.0"),
            // The splitter knows better than the delay that nobody hears it yet.
            (1.5, Nothing, "C F G A A in -0.5"),
            // It takes longer than the splitter said, so nobody knows when A comes.
            (0.3, Nothing, "C F G A"),
            (1.2, Says(Playing, LATE), "C F G A A [C 0.5]"),
        ],
    );
}

/// A prediction is all that there is without a delay, and it isn't a fact.
#[test]
fn the_prediction_of_an_ear() {
    let mut room = Room::new(Some(minor(D)));
    room.splitter_says(Direct, None);
    room.plays(&[C]);
    room.wait(2.0);
    assert_eq!(room.says("phone"), "[C 2.0] Dm in 1.0");
    assert!(!room.of("phone").next.as_ref().unwrap().sure);
}

/// A splitter that restarts takes the song with it. The phone goes on without it.
#[test]
fn a_splitter_that_is_gone() {
    for (stage, delay, soon, later) in [
        (Playing, LATE, "[C 10.5]", ""),
        (Direct, None, "[C 17.0]", "[C 22.0]"),
    ] {
        let mut room = Room::new(None);
        room.splitter_says(stage, delay);
        room.plays(&[C]);
        room.wait(14.0);
        room.splitter_is_gone();
        room.wait(3.0);
        assert_eq!(room.says("phone"), soon);
        room.wait(5.0);
        assert_eq!(room.says("phone"), later);
    }
}

/// The splitter delays the phone alone. A guitar beside it is heard at once, also while nobody
/// knows anything about a splitter.
#[test]
fn each_input_has_its_own_chords() {
    let mut room = Room::new(None);
    room.strums(&[D, A]);
    room.wait(3.0);
    assert_eq!(room.says("guitar"), "D [A 1.0]");
    let mut room = Room::new(None);
    room.splitter_says(Playing, LATE);
    room.plays(&[C, F, G]);
    room.strums(&[D, A]);
    room.wait(3.0);
    assert_eq!(
        [room.says("phone"), room.says("guitar")],
        ["C in 3.5", "D [A 1.0]"]
    );
    room.wait(6.5);
    assert_eq!(
        [room.says("phone"), room.says("guitar")],
        ["C [F 1.0] G in 1.0", "D [A 7.5]"]
    );
    assert!(!room.guitar_is_late());
}

/// A net takes more of a processor than all the rest, and helps only when people hear the song
/// some seconds after the chord finder.
#[test]
fn the_net_rests_while_people_hear_the_phone_itself() {
    let mut room = Room::new(None);
    room.plays(&[C]);
    for (stage, delay) in [
        (Direct, None),
        (Starting, LATE),
        (Playing, LATE),
        (Playing, None),
        (Direct, None),
    ] {
        room.splitter_says(stage, delay);
        room.wait(1.0);
    }
    assert_eq!(room.told.lock().unwrap().later, [false, true, false]);
}

#[test]
fn an_ear_hears_that_its_song_is_over() {
    let mut room = Room::new(None);
    room.splitter_says(Playing, LATE);
    room.plays(&[C, NOTHING]);
    room.wait(5.0);
    assert_eq!(room.told.lock().unwrap().ended, 0);
    room.wait(5.0);
    assert_eq!(room.told.lock().unwrap().ended, 1);
}

/// A chord that sounds on is no news, so the page isn't drawn again for it.
#[test]
fn a_finder_says_only_what_is_new() {
    for chords in [&[NOTHING], &[C]] {
        let mut room = Room::new(None);
        room.splitter_says(Direct, None);
        room.plays(chords);
        room.wait(5.0);
        room.news = 0;
        room.wait(20.0);
        assert_eq!(room.news, 0, "{chords:?}");
    }
}

/// A mixer that is switched off takes the song with it.
#[test]
fn a_source_that_goes_away() {
    let mut room = Room::new(None);
    room.splitter_says(Direct, None);
    room.plays(&[C]);
    room.wait(5.0);
    room.away = true;
    room.finder.close();
    room.wait(1.0);
    assert_eq!(room.says("phone"), "");
    room.away = false;
    room.wait(2.0);
    assert_eq!(room.says("phone"), "[C 2.0]");
    assert_eq!(room.finder.sound(0).songs.len(), 2);
}

/// After a short loss, the chords keep their times, because the ear hears silence in between. A
/// long one is the end of a song.
#[test]
fn sound_that_is_lost() {
    for (lost, songs, want) in [(300, 1, "C [F 0.7]"), (3000, 2, "[G 1.0]")] {
        let mut room = Room::new(None);
        room.splitter_says(Direct, None);
        room.plays(&[C, F, G]);
        room.wait(2.0);
        room.skip(lost * MILLISECOND);
        room.wait(1.0 - (lost % 1000) as f64 / 1000.0);
        assert_eq!(room.says("phone"), want);
        assert_eq!(room.finder.sound(0).songs.len(), songs);
    }
}

/// The lines are what `control` reads, so their names and the example don't change alone.
#[test]
fn a_line_of_the_finder() {
    let mut room = Room::new(None);
    room.splitter_says(Playing, LATE);
    room.plays(&[C, F, G]);
    room.wait(9.5);
    assert_eq!(
        serde_json::to_string(&room.line).unwrap(),
        concat!(
            r#"{"time":1798672609500000000,"inputs":[{"name":"phone","beat":0,"#,
            r#""now":{"name":"F","from":1798672608500000000,"sure":true},"#,
            r#""next":{"name":"G","at":1798672610500000000,"sure":true},"#,
            r#""heard":[{"name":"C","from":1798672606500000000,"to":1798672608500000000,"sure":true}],"#,
            r#""strikes":[1798672606500000000,1798672608500000000]},"#,
            r#"{"name":"guitar","beat":0}]}"#
        )
    );
}

/// `control` reads the same examples, which the finder before this one sent.
#[test]
fn the_examples_of_the_operator() {
    let examples = include_str!("../../../testdata/chords-state.jsonl");
    for example in examples.lines() {
        let line: crate::chords::state::Line = serde_json::from_str(example).unwrap();
        assert_eq!(serde_json::to_string(&line).unwrap(), example);
    }
}
