//! The messages of a chord loop, and which bar of a pattern plays in it.

use clock::room::bytes;
use clock::{LoopBar, LoopChord};
use serde_json::Value;

/// A line of testdata/loop-messages.jsonl. The conductor's tests in recording-operator read
/// a copy of the list.
struct Example {
    what: String,
    bar: LoopBar,
    message: Vec<u8>,
}

fn examples() -> Vec<Example> {
    let lines = include_str!("../testdata/loop-messages.jsonl").lines();
    lines
        .map(|line| example(&serde_json::from_str(line).unwrap()))
        .collect()
}

fn example(line: &Value) -> Example {
    let number = |key: &str| line[key].as_i64().unwrap();
    let mut chords = [LoopChord::default(); 2];
    for (chord, said) in chords.iter_mut().zip(line["chords"].as_array().unwrap()) {
        let said: Vec<u8> = said
            .as_array()
            .unwrap()
            .iter()
            .map(|n| n.as_u64().unwrap() as u8)
            .collect();
        *chord = LoopChord {
            beat: said[0],
            numbers: said[1..].try_into().unwrap(),
        };
    }
    Example {
        what: line["what"].as_str().unwrap().into(),
        bar: LoopBar {
            bar: number("bar"),
            place: number("place"),
            length: number("length"),
            round: number("round"),
            taught: line["taught"].as_bool().unwrap(),
            chords,
        },
        message: bytes(line["bytes"].as_str().unwrap()),
    }
}

#[test]
fn the_message_of_a_loop() {
    for Example { what, bar, message } in examples() {
        assert_eq!(bar.message(), message, "{what}");
        assert_eq!(LoopBar::read(&message), Some(bar), "{what}");
    }
}

#[test]
fn a_message_that_is_none_of_a_loop() {
    let good = examples().remove(0).message;
    let change = |at: usize, to: u8| {
        let mut message = good.clone();
        message[at] = to;
        message
    };
    for (name, message) in [
        ("too short", good[..23].to_vec()),
        ("too long", [&good[..], &[0xF7]].concat()),
        ("another maker", change(1, 0x7E)),
        ("other letters", change(2, 0)),
        ("another version", change(4, 2)),
        ("a place after the end", change(7, 5)),
        ("no place", change(7, 0)),
        ("a root that is no note", change(12, 12)),
        ("a bass that is no note", change(13, 12)),
        ("nothing", Vec::new()),
    ] {
        assert_eq!(LoopBar::read(&message), None, "{name}");
    }
}

/// A sender can write a third, a fifth, or a seventh that no chord has. The follower keeps
/// what the message says.
#[test]
fn numbers_that_no_chord_has() {
    let mut message = examples().remove(0).message;
    message[14..17].copy_from_slice(&[99, 1, 127]);
    let read = LoopBar::read(&message).unwrap();
    assert_eq!(read.chords[0].numbers, [9, 9, 99, 1, 127]);
    assert_eq!(read.message(), message);
}

#[test]
fn the_bar_of_a_pattern() {
    for (name, length, bars, rounds, want) in [
        ("as long as the pattern", 4, 4, 2, "1234 1234"),
        ("one bar", 1, 4, 8, "1 2 3 4 1 2 3 4"),
        ("half as long", 2, 4, 4, "12 34 12 34"),
        ("three bars", 3, 4, 4, "121 234 121 234"),
        ("five bars", 5, 4, 2, "11234 11234"),
        ("seven bars", 7, 4, 1, "1231234"),
        ("twelve bars", 12, 4, 1, "123412341234"),
        (
            "three bars and a pattern of eight",
            3,
            8,
            4,
            "123 412 345 678",
        ),
        ("a pattern of one bar", 3, 1, 1, "111"),
        ("a pattern of two bars", 3, 2, 2, "112 112"),
    ] {
        let bar = |place, round| {
            LoopBar {
                place,
                length,
                round,
                ..LoopBar::default()
            }
            .pattern_bar(bars)
                + 1
        };
        let round = |round| {
            (1..=length)
                .map(|place| bar(place, round).to_string())
                .collect::<String>()
        };
        let played: Vec<String> = (0..rounds).map(round).collect();
        assert_eq!(played.join(" "), want, "{name}");
    }
}

/// The last bar of a loop leads back, whatever the lengths are, and never the first one of
/// a loop that is longer than the pattern. The rounds go on after 127 with 0.
#[test]
fn the_pattern_ends_with_the_loop() {
    let sizes = (1..=32).flat_map(|length| (1..=16).map(move |bars| (length, bars)));
    for (length, bars) in sizes {
        let bar = |at: i64| LoopBar {
            place: at % length + 1,
            length,
            round: at / length % 128,
            ..LoopBar::default()
        };
        let played: Vec<i64> = (0..256 * length)
            .map(|at| bar(at).pattern_bar(bars))
            .collect();
        for (at, pair) in played.windows(2).enumerate() {
            let next = at as i64 + 1;
            let what = format!("a loop of {length} and a pattern of {bars}, bar {next}");
            assert!(pair[1] == pair[0] + 1 || pair[1] == 0, "{what}: {pair:?}");
            let last = pair[0] == bars - 1;
            assert!(!last || pair[1] == 0, "{what}: {pair:?}");
            assert!(
                !(last && length % bars == 0) || next % bars == 0,
                "{what}: the last bar is early"
            );
        }
        assert!(
            length < bars || played[length as usize - 1] == bars - 1,
            "a loop of {length} and a pattern of {bars}"
        );
    }
}
