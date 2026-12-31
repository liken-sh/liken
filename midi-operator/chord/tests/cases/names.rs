//! The names that people write for chords.

use chord::{Chord, begins};

use crate::spelling::steps;

#[test]
fn a_name_is_read_and_written() {
    let cases = [
        ("C", "C 4 7 0"),
        ("Am", "A 3 7 0"),
        ("F#m7", "F# 3 7 10"),
        ("A5", "A 0 7 0"),
        ("C/E", "C 4 7 0 over E"),
        ("C7/Bb", "C 4 7 10 over A#"),
        ("Bb", "A# 4 7 0"),
        ("Bbmaj7", "A# 4 7 11"),
        ("Bdim", "B 3 6 0"),
        ("Bm7b5", "B 3 6 10"),
        ("G#dim7", "G# 3 6 9"),
        ("Caug", "C 4 8 0"),
        ("E7#5", "E 4 8 10"),
        ("E7b5", "E 4 6 10"),
        ("Dsus4", "D 5 7 0"),
        ("Asus2", "A 2 7 0"),
        ("G7sus4", "G 5 7 10"),
        ("C6", "C 4 7 9"),
        ("Dm6", "D 3 7 9"),
        ("Ammaj7", "A 3 7 11"),
        ("A7no3", "A 0 7 10"),
        ("D/F#", "D 4 7 0 over F#"),
        ("B/D#", "B 4 7 0 over D#"),
        ("Gm/Bb", "G 3 7 0 over A#"),
        ("C#m/G#", "C# 3 7 0 over G#"),
        ("Db/F", "C# 4 7 0 over F"),
    ];
    for (name, want) in cases {
        let found: Chord = name.parse().unwrap();
        assert_eq!(steps(found), want, "{name}");
        assert_eq!(found.to_string(), name);
    }
}

/// People write one chord in several ways, and a ninth that no Sequencer plays.
#[test]
fn a_chord_has_other_names() {
    let cases = [
        ("Amin", "Am"),
        ("AM7", "Amaj7"),
        ("Dsus", "Dsus4"),
        ("G7sus", "G7sus4"),
        ("C+", "Caug"),
        ("Caug7", "C7#5"),
        ("C9", "C7"),
        ("Am9", "Am7"),
        ("Fmaj9", "Fmaj7"),
        ("Cadd9", "C"),
        ("G13", "G7"),
        ("E7#9", "E7"),
        ("Am11/G", "Am7/G"),
        ("A#", "Bb"),
        ("Gbm", "F#m"),
        ("Cb", "B"),
        ("E#", "F"),
        ("C/C", "C"),
    ];
    for (name, want) in cases {
        let found: Chord = name.parse().unwrap();
        assert_eq!(found.to_string(), want, "{name}");
    }
}

#[test]
fn a_text_can_be_no_chord() {
    for text in [
        "", "H", "am", "A minor", "Amm", "C//E", "C/", "/E", "C/e", "A##", "A7b", " A", "Am ",
        "Am\n", "N.C.", "A♯", "é",
    ] {
        let refused = text.parse::<Chord>().unwrap_err().to_string();
        let want = format!("{text:?} isn't a chord: want a letter from A to G,");
        assert!(refused.starts_with(&want), "{refused}");
        assert!(refused.contains("F#m7"), "no example of a chord: {refused}");
    }
}

/// A sender can leave out a note that nobody knows.
#[test]
fn a_chord_without_a_name_gets_the_nearest_one() {
    for (numbers, want) in [
        ([0, 0, 4, 0, 0], "C"),
        ([9, 9, 3, 0, 10], "Am"),
        ([7, 7, 0, 0, 0], "G5"),
        ([4, 4, 0, 8, 11], "E5"),
    ] {
        let chord = Chord::from_numbers(numbers).unwrap();
        assert_eq!(chord.to_string(), want, "{numbers:?}");
    }
}

#[test]
fn a_name_can_begin_with_a_text() {
    for text in [
        "", "A", "Am", "Amaj", "F#m7b", "Bb", "C/", "C/E", "C/Eb", "C7s", "E+",
    ] {
        assert!(begins(text), "{text:?}");
    }
    for text in [
        "H", "a", "Amx", "Ab#", "/", "Ama/", "C/Em", "C/H", "C/E/", " ", "é", "C/é", "C♯",
    ] {
        assert!(!begins(text), "{text:?}");
    }
}
