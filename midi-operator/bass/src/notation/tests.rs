//! Reads the texts of testdata/notation.txt, which also has the answers of the Go package
//! that this module replaced.

use clock::log::quoted;
use clock::room::Recording;

use super::*;

fn written(pattern: &Pattern) -> String {
    let point = |p: &Point| {
        let step = p.step.map_or(0, |step| step as u8 + 1);
        format!(
            " {}.{}.{}.{step}.{}.{}.{}",
            p.tick, p.after, p.eighth, p.velocity, p.end, p.leads
        )
    };
    let bars = pattern
        .bars
        .iter()
        .map(|bar| format!(" |{}", bar.iter().map(point).collect::<String>()));
    let (beats, unit, tempo) = (
        pattern.beats,
        pattern.unit,
        pattern.quarter_notes_per_minute,
    );
    format!("{beats}/{unit} {tempo}{}", bars.collect::<String>())
}

#[test]
fn each_text_has_the_same_answer() {
    let all = Recording::read_all(include_str!("../../testdata/notation.txt"));
    assert!(all.len() > 100);
    for case in all {
        let files = case.files();
        let texts = |name: &str| {
            let borrowed = files
                .iter()
                .find(|(file, _)| file.strip_prefix("like-") == Some(name));
            borrowed.map(|(_, text)| &text[..])
        };
        let label = Label {
            style: "rock".into(),
            name: "groove".into(),
            program: 1,
        };
        let answer = match parse(label, &files[0].1, &texts) {
            Ok(pattern) => format!("> {}\n", written(&pattern)),
            Err(error) => format!("= {}\n", quoted(&error)),
        };
        assert_eq!(answer, case.story, "case {}", case.name);
    }
}

/// The steps are the root, the third, the fifth, the low fifth, the seventh, the octave,
/// and the approach.
#[test]
fn the_keys_of_the_steps() {
    use Step::{Approach, Fifth, LowFifth, Octave, Root, Seventh, Third};
    // The root, the bass, the third, the fifth, and the seventh.
    for (name, chord, want) in [
        ("C", [0, 0, 4, 7, 0], [36, 40, 43, 31, 48, 48, 43]),
        (
            "Em7, on the lowest string",
            [4, 4, 3, 7, 10],
            [28, 31, 35, 35, 38, 40, 35],
        ),
        (
            "D sharp, the highest root",
            [3, 3, 4, 7, 11],
            [39, 43, 46, 34, 50, 51, 46],
        ),
        (
            "a power chord on A",
            [9, 9, 0, 7, 0],
            [33, 40, 40, 28, 45, 45, 40],
        ),
        ("Dsus4", [2, 2, 5, 7, 0], [38, 43, 45, 33, 50, 50, 45]),
        ("G6", [7, 7, 4, 7, 9], [31, 35, 38, 38, 40, 43, 38]),
        ("C over E", [0, 4, 4, 7, 0], [28, 40, 31, 31, 40, 40, 31]),
    ] {
        let steps = [Root, Third, Fifth, LowFifth, Seventh, Octave, Approach];
        assert_eq!(steps.map(|step| step.key(chord)), want, "{name}");
    }
}
