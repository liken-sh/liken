//! What the bass takes for a fill, from drums that a test writes stroke by stroke. The real ones
//! are in `band.rs`.

mod image;

use std::ops::RangeInclusive;

use bass::{Ears, Player};
use clock::room::Room;
use clock::{MILLISECOND, Time};
use image::{CHORDS, Note, Tune, as_written, find};

const KICK: u8 = 36;
const SNARE: u8 = 38;
const TOM: u8 = 41;
const CRASH: u8 = 49;

/// A stroke of a kit in a bar: the key, the tick of the clock, and the velocity.
type Stroke = (u8, i64, u8);

/// Two strokes that the groove doesn't have, and two others.
const PAIR: &[Stroke] = &[(SNARE, 36, 84), (SNARE, 42, 84)];
const OTHER_PAIR: &[Stroke] = &[(TOM, 54, 84), (TOM, 60, 84)];

/// The strokes that some bars have beside the groove.
type More = (RangeInclusive<i64>, &'static [Stroke]);

/// A bass with the form trading, for drums that it hears.
fn song(length: usize, bars: RangeInclusive<i64>) -> Tune {
    let (patterns, _) = image::whole();
    let pattern = find(&patterns, "disco");
    let mut tune = Tune::of(&pattern, &CHORDS[..length]);
    tune.program(pattern.label.program as u8);
    tune.form(4);
    bars.for_each(|bar| tune.bar(bar));
    tune
}

/// The strokes of some bars, with the time of each. In the groove, the snare is a tick late.
fn strokes(tune: &Tune, bars: impl Iterator<Item = i64>, more: &[More]) -> Vec<(Time, Vec<u8>)> {
    let groove = [
        (KICK, 0, 112),
        (SNARE, 25, 98),
        (KICK, 48, 60),
        (SNARE, 73, 98),
    ];
    let mut notes = Vec::new();
    for bar in bars {
        let more = more.iter().filter(|(bars, _)| bars.contains(&bar));
        let more = more.flat_map(|(_, strokes)| *strokes);
        for (key, tick, velocity) in groove.iter().chain(more) {
            let at = bar * tune.bar_time() + tick * tune.interval;
            notes.push((at, vec![0x99, *key, *velocity]));
        }
    }
    notes.sort();
    notes
}

fn play(tune: &Tune, heard: &[(Time, Vec<u8>)], delay: Time) -> String {
    let (patterns, forms) = image::whole();
    let player = Player::new(patterns, forms, Ears::NONE, as_written(0)).unwrap();
    let mut script = tune.script();
    script.hear("drums", heard, delay);
    Room::play(script, player, 2)
}

/// The bars where the bass heard a fill. After each of them, its beat 1 is harder. The first bar
/// of a song is the count-in, which has the number 0.
fn fills(tune: &Tune, heard: &[(Time, Vec<u8>)], delay: Time) -> Vec<i64> {
    let first = |bars: Vec<Vec<Note>>| -> Vec<u8> {
        let bars = bars.iter().skip(1);
        bars.map(|bar| bar.first().map_or(0, |note| note.velocity))
            .collect()
    };
    let alone = first(tune.bars_of(&play(tune, &[], 0)));
    let played = first(tune.bars_of(&play(tune, heard, delay)));
    let compared = (0..).zip(alone.iter().zip(&played));
    compared
        .filter(|(_, (alone, played))| played > alone)
        .map(|(bar, _)| bar)
        .collect()
}

#[test]
fn what_is_a_fill() {
    let tune = song(8, 0..=9);
    for (what, strokes_of_8, is_fill) in [
        ("the groove", &[][..], false),
        ("two strokes", PAIR, true),
        ("a beat apart", &[(SNARE, 36, 84), (SNARE, 60, 84)], true),
        (
            "more than a beat",
            &[(SNARE, 30, 84), (SNARE, 60, 84)],
            false,
        ),
        ("one stroke", &[(SNARE, 36, 84)], false),
        (
            "two soft strokes",
            &[(SNARE, 36, 55), (SNARE, 42, 55)],
            false,
        ),
        (
            "the softest ones",
            &[(SNARE, 36, 56), (SNARE, 42, 56)],
            true,
        ),
        ("a flam", &[(SNARE, 36, 84), (TOM, 37, 84)], false),
        ("a crash and a tom", &[(CRASH, 36, 84), (TOM, 42, 84)], true),
        ("a tom after a tom", &[(50, 36, 84), (TOM, 42, 84)], true),
        (
            "a kick and a snare",
            &[(KICK, 36, 84), (SNARE, 42, 84)],
            true,
        ),
        ("a swung pair", &[(SNARE, 36, 84), (SNARE, 44, 84)], true),
        ("hi-hats", &[(42, 36, 84), (46, 42, 84)], false),
        ("a ride and a cowbell", &[(51, 36, 84), (56, 42, 84)], false),
        (
            "known ones, early and late",
            &[(SNARE, 23, 84), (KICK, 50, 84)],
            false,
        ),
        (
            "a kick that was softer",
            &[(KICK, 48, 120), (SNARE, 55, 84)],
            false,
        ),
        // A stroke of beat 1 can be there before the bar.
        ("from beat 1 on", &[(CRASH, 0, 84), (SNARE, 6, 84)], true),
        ("just in time", &[(TOM, 66, 84), (TOM, 81, 84)], true),
        ("in the last eighth", &[(TOM, 66, 84), (TOM, 82, 84)], false),
    ] {
        for delay in [-3 * MILLISECOND, 0, 9 * MILLISECOND] {
            let heard = strokes(&tune, 1..=9, &[(8..=8, strokes_of_8)]);
            let want = if is_fill { &[8][..] } else { &[] };
            assert_eq!(fills(&tune, &heard, delay), want, "{what}, {delay} ns");
        }
    }
}

/// What the bass remembers of the bars before, and when it begins again. The drums play from a bar
/// on, and are silent in another one.
#[test]
fn what_is_known() {
    const EACH: [&[Stroke]; 2] = [&[(SNARE, 36, 84)], &[(SNARE, 42, 84)]];
    for (what, length, (first, silent), more, want) in [
        (
            "in the middle of 4 bars",
            8,
            (1, 0),
            &[(7..=7, PAIR)][..],
            &[][..],
        ),
        // Each 4 bars end with this loop, in the bars 6, 12, and 18.
        (
            "the end of a loop of 6",
            6,
            (1, 0),
            &[(18..=18, PAIR)],
            &[18],
        ),
        ("no end in a loop of 6", 6, (1, 0), &[(16..=16, PAIR)], &[]),
        (
            "strokes of 7 bars ago",
            8,
            (1, 0),
            &[(1..=1, EACH[0]), (2..=2, EACH[1]), (8..=8, PAIR)],
            &[],
        ),
        (
            "strokes of 9 bars ago",
            8,
            (1, 0),
            &[(2..=2, EACH[0]), (3..=3, EACH[1]), (12..=12, PAIR)],
            &[12],
        ),
        (
            "another groove",
            8,
            (1, 0),
            &[(6..=19, PAIR), (8..=8, OTHER_PAIR)],
            &[],
        ),
        (
            "the end of another groove",
            8,
            (1, 0),
            &[(6..=19, PAIR), (12..=12, OTHER_PAIR)],
            &[12],
        ),
        (
            "the first bar of another groove",
            8,
            (1, 0),
            &[(7..=7, PAIR), (12..=12, PAIR)],
            &[],
        ),
        ("a silent bar before", 8, (1, 6), &[(8..=8, PAIR)], &[]),
        // The drums join in bar 4, and nobody knows what they play at the end of 4 bars.
        (
            "drums that join at an end",
            8,
            (4, 0),
            &[(8..=8, PAIR), (12..=12, PAIR)],
            &[],
        ),
    ] {
        let tune = song(length, 0..=19);
        let bars = (first..=19).filter(|bar| *bar != silent);
        let heard = strokes(&tune, bars, more);
        assert_eq!(fills(&tune, &heard, 0), want, "{what}");
    }
}

/// A Stop comes after a fill, or after a crash in the last bar or a little early for the next one.
/// The song that comes then knows nothing of either.
#[test]
fn a_stop_forgets_what_was_heard() {
    let first = song(8, 0..=8);
    for (what, strokes_of_the_first) in [
        ("a fill", (8..=8, PAIR)),
        ("a crash in the last bar", (8..=8, &[(CRASH, 0, 84)])),
        ("a crash before the Stop", (9..=9, &[(CRASH, 0, 84)][..])),
    ] {
        let mut tune = first.clone();
        tune.clock(&[0xFC]);
        (1..=9).for_each(|bar| tune.bar(bar));
        let mut heard = strokes(&tune, 1..=9, &[strokes_of_the_first]);
        let stop = 9 * tune.bar_time();
        heard.retain(|(at, _)| *at <= stop);
        heard.iter_mut().for_each(|(at, _)| *at -= 3 * MILLISECOND);
        let again = strokes(&tune, 1..=9, &[(8..=8, &[(CRASH, 0, 84), (SNARE, 6, 84)])]);
        heard.extend(
            again
                .into_iter()
                .map(|(at, stroke)| (at + stop - tune.bar_time(), stroke)),
        );
        // Bar 1 of the second song is the 10th one.
        assert_eq!(fills(&tune, &heard, 0), [16], "{what}");
    }
}

/// The drums have the time that the last notes of the bass had. All Notes Off still comes, a tick
/// later than the first stroke there.
#[test]
fn all_notes_off_after_a_note_that_was_left_out() {
    let tune = song(8, 0..=9);
    let heard = strokes(&tune, 1..=9, &[(8..=8, PAIR)]);
    let story = play(&tune, &heard, 0);
    let begin = 8 * tune.bar_time();
    let in_bar_8 =
        image::messages(&story).filter(|(at, _)| (begin..begin + tune.bar_time()).contains(at));
    let off: Vec<Time> = in_bar_8
        .filter(|(_, message)| message[0] == 0xB1)
        .map(|(at, _)| (at - begin) / tune.interval)
        .collect();
    assert_eq!(off, [85]);
}
