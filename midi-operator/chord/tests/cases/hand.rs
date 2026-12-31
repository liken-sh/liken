//! What the keys of a hand mean, in the words of players.

use chord::{Chord, Keys, Pitch};

use crate::spelling::{keys, letter, steps};

#[test]
fn a_hand_holds_a_chord() {
    let cases = [
        ("major", "C3 E3 G3", "C 4 7 0"),
        ("minor", "A3 C4 E4", "A 3 7 0"),
        ("diminished", "B3 D4 F4", "B 3 6 0"),
        ("augmented", "C4 E4 G#4", "C 4 8 0"),
        ("sus2", "D4 E4 A4", "D 0 7 0"),
        ("sus4", "D4 G4 A4", "D 5 7 0"),
        ("seventh", "G3 B3 D4 F4", "G 4 7 10"),
        ("major seventh", "C4 E4 G4 B4", "C 4 7 11"),
        ("minor seventh", "A3 C4 E4 G4", "A 3 7 10"),
        ("minor with a major seventh", "A3 C4 E4 G#4", "A 3 7 11"),
        ("half diminished", "B3 D4 F4 A4", "B 3 6 10"),
        ("diminished seventh", "B3 D4 F4 G#4", "B 3 6 9"),
        ("seventh without its fifth", "C4 E4 A#4", "C 4 7 10"),
        ("minor seventh without its fifth", "D4 F4 C5", "D 3 7 10"),
        ("7sus4", "G3 C4 D4 F4", "G 5 7 10"),
        ("minor sixth", "D4 F4 A4 B4", "D 3 7 9"),
        ("ninth on its root", "C4 E4 G4 A#4 D5", "C 4 7 10"),
        ("an added ninth on its root", "C4 D4 E4 G4", "C 4 7 0"),
        (
            "one that is spread over two hands",
            "C2 G2 E4 C5",
            "C 4 7 0",
        ),
        ("first inversion", "E4 G4 C5", "C 4 7 0"),
        ("second inversion", "G3 C4 E4", "C 4 7 0"),
        ("minor, first inversion", "C4 E4 A4", "A 3 7 0"),
        ("G with the B at the bottom", "B3 D4 G4", "G 4 7 0"),
        ("a seventh at the bottom", "F3 G3 B3 D4", "G 4 7 10"),
        ("minor seventh, turned around", "E4 G4 A4 C5", "A 3 7 10"),
        ("sus4, turned around", "G3 C4 F4", "C 5 7 0"),
        ("C6 with C at the bottom", "C4 E4 G4 A4", "C 4 7 9"),
        (
            "the same keys with A at the bottom",
            "A3 C4 E4 G4",
            "A 3 7 10",
        ),
        ("Csus2", "C4 D4 G4", "C 0 7 0"),
        ("the same keys with G at the bottom", "G3 C4 D4", "G 5 7 0"),
        ("C over D", "D3 C4 E4 G4", "C 4 7 0 over D"),
        ("F over G", "G3 A3 C4 F4", "F 4 7 0 over G"),
        ("G with a left hand on B", "B1 D4 G4 B4", "G 4 7 0 over B"),
        (
            "C7 with a left hand on Bb",
            "A#1 C4 E4 G4",
            "C 4 7 10 over A#",
        ),
        ("no chord, over a left hand", "F2 E4 F#4 G4", "F 0 7 0"),
        ("a fifth", "A2 E3", "A 0 7 0"),
        ("a fourth", "G3 C4", "C 0 7 0"),
        ("a major third", "C3 E3", "C 4 7 0"),
        ("a minor third", "A3 C4", "A 3 7 0"),
        ("a minor sixth", "E3 C4", "C 4 7 0"),
        ("a major sixth", "C3 A3", "A 3 7 0"),
        ("a second", "C3 D3", "C 0 7 0"),
        ("a fifth and its octave", "A2 E3 A3", "A 0 7 0"),
        ("a root under a melody", "F2 C5", "F 0 7 0"),
        ("one low key", "E2", "E 0 7 0"),
        ("an octave", "E2 E3", "E 0 7 0"),
        ("the key below middle C", "B3", "B 0 7 0"),
        ("a chord under a melody", "C3 E3 G3 F4", "C 4 7 0"),
        ("A minor under a high G", "C4 E4 A4 G5", "A 3 7 0"),
        ("C under a high D", "E4 G4 C5 D6", "C 4 7 0"),
        (
            "C under a high B, which adds to it",
            "E4 G4 C5 B5",
            "C 4 7 11",
        ),
        (
            "A minor 7 with its keys together",
            "G3 C4 E4 A4",
            "A 3 7 10",
        ),
        (
            "a chord under a melody of two notes",
            "A2 C3 E3 F4 B4",
            "A 3 7 0",
        ),
        (
            "A minor under a D, which are the keys of C6/9 without its fifth",
            "C3 E3 A3 D4",
            "A 3 7 0",
        ),
        (
            "Gsus4 with D at the bottom, which is a stack of fourths too",
            "D3 G3 C4",
            "G 5 7 0",
        ),
    ];
    for (name, held, want) in cases {
        let found = keys(held).chord().map(steps);
        assert_eq!(found.as_deref(), Some(want), "{name}: {held}");
    }
}

/// The bass plays the root of a chord with a ninth or an eleventh, whichever of its keys is
/// the lowest one. The keys lie from middle C up, because three keys below it are a chord
/// of their own.
#[test]
fn an_extended_chord_keeps_its_root() {
    let cases = [
        ("C with a ninth, on its third", "E4 G4 C5 D5", "C", "C"),
        ("C with a ninth, on its fifth", "G4 C5 D5 E5", "C", "C"),
        (
            "A minor with a ninth, on its third",
            "C4 E4 A4 B4",
            "A",
            "A",
        ),
        ("C9 on its third", "E4 G4 A#4 C5 D5", "C", "C"),
        ("C6/9", "C4 E4 G4 A4 D5", "C", "C"),
        (
            "E7 with a flat ninth, on its third",
            "G#4 B4 D5 E5 F5",
            "E",
            "E",
        ),
        ("A minor 11", "A3 C4 E4 G4 D5", "A", "A"),
        ("C major 7 under an A", "C4 E4 G4 B4 A5", "C", "C"),
        ("C6 under a B", "C4 E4 G4 A4 B5", "C", "C"),
        (
            "C major 7 without its fifth, under an A",
            "C4 E4 B4 A5",
            "C",
            "C",
        ),
        ("B half diminished under an E", "B3 D4 F4 A4 E5", "B", "B"),
        ("D minor over an E flat", "D#2 D3 F3 A3", "D", "D#"),
        ("D minor 11 in fourths", "D4 G4 C5 F5 A5", "D", "D"),
        ("C over D, whose D is a ninth of C", "D4 G4 C5 E5", "C", "D"),
    ];
    for (name, held, root, bass) in cases {
        let found = keys(held).chord().map(|c| (letter(c.root), letter(c.bass)));
        assert_eq!(found, Some((root, bass)), "{name}: {held}");
    }
}

/// Each note of an augmented triad could be its root, and so could each note of a
/// diminished seventh in close position. The lowest key decides, also under a melody.
#[test]
fn a_chord_of_equal_steps_has_its_root_at_the_bottom() {
    let cases = [
        ("E augmented under a G", "E4 G#4 C5 G5", "E 4 8 0"),
        ("the same on its second key", "G#4 C5 E5 B5", "G# 4 8 0"),
        ("the same on its third key", "C4 E4 G#4 D#5", "C 4 8 0"),
        ("under a high F#", "E4 G#4 C5 F#6", "E 4 8 0"),
        ("under one of its own notes", "E4 G#4 C5 G#5", "E 4 8 0"),
        ("under a melody of two notes", "E4 G#4 C5 G5 A5", "E 4 8 0"),
        (
            "under a B, which is no seventh of E",
            "E4 G#4 C5 B5",
            "E 4 8 0",
        ),
        ("under a D, which is one", "E4 G#4 C5 D6", "E 4 8 10"),
        ("with its bass doubled above", "E4 G#4 C5 E5 F#5", "E 4 8 0"),
        ("with its bass doubled below", "E3 E4 G#4 C5 F#5", "E 4 8 0"),
        ("in the left hand", "E3 G#3 C4 G4", "E 4 8 0"),
        (
            "D diminished seventh under an E",
            "D4 F4 G#4 B4 E5",
            "D 3 6 9",
        ),
        ("the same on its second key", "F4 G#4 B4 D5 G5", "F 3 6 9"),
    ];
    for (name, held, want) in cases {
        let found = keys(held).chord().map(steps);
        assert_eq!(found.as_deref(), Some(want), "{name}: {held}");
    }
}

#[test]
fn some_keys_are_no_chord() {
    let cases = [
        ("nothing", ""),
        ("middle C", "C4"),
        ("a melody", "E5"),
        ("a melody in thirds", "C4 E4"),
        ("three keys side by side", "C4 C#4 D4"),
        ("a cluster of the left hand", "C3 C#3 D3 D#3"),
    ];
    for (name, held) in cases {
        assert_eq!(keys(held).chord().map(steps), None, "{name}: {held}");
    }
}

#[test]
fn keys_go_down_and_up() {
    let mut held = Keys::default();
    assert!(held.is_empty());
    for note in [0, 60, 64, 72, 127, 128, 255] {
        held.press(note);
    }
    assert_eq!(held.iter().collect::<Vec<_>>(), [0, 60, 64, 72, 127]);
    assert_eq!(held.notes(), 3, "C, E, and G");
    held.release(64);
    held.release(65);
    held.release(200);
    assert_eq!(held, Keys::from_iter([127, 72, 60, 0]));
    assert!(held.holds(60) && !held.holds(64) && !held.holds(128));
}

#[test]
fn a_pitch_is_a_note_of_an_octave() {
    assert_eq!(Pitch::new(11), Some(Pitch::of(59)));
    assert_eq!(Pitch::new(12), None);
    let (g, d) = (Pitch::of(55), Pitch::of(62));
    assert_eq!((d.above(g), g.above(d)), (7, 5));
    assert_eq!((g.up(7), g.up(255)), (d, Pitch::of(55 + 3)));
}

/// The numbers of a sender are the ones of the loop message in the manual.
#[test]
fn a_chord_has_numbers() {
    let am7_over_g = [9, 7, 3, 7, 10];
    let found = Chord::from_numbers(am7_over_g).unwrap();
    assert_eq!(found.to_string(), "Am7/G");
    assert_eq!(found.numbers(), am7_over_g);
    for wrong in [
        [12, 0, 4, 7, 0],
        [0, 12, 4, 7, 0],
        [0, 0, 1, 7, 0],
        [0, 0, 4, 5, 0],
        [0, 0, 4, 7, 8],
    ] {
        assert_eq!(Chord::from_numbers(wrong), None, "{wrong:?}");
    }
}
