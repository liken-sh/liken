//! What the patterns of the image have to be, as music.

mod image;

use std::collections::HashSet;

use drums::{Pattern, notation::parse};

fn ours() -> Vec<Pattern> {
    let texts = image::texts();
    let texts: Vec<(&str, String)> = texts
        .iter()
        .map(|(name, text)| (&name[..], text.clone()))
        .collect();
    image::library(&texts)
}

/// Twelve for each style, and 97 to 128 for the files that people add.
#[test]
fn each_style_has_its_numbers() {
    let styles = [
        "rock",
        "blues",
        "funk",
        "soul",
        "jazz",
        "country-folk",
        "ballad",
        "latin",
    ];
    for pattern in ours() {
        let label = &pattern.label;
        let place = styles
            .iter()
            .position(|style| *style == label.style)
            .unwrap();
        assert_eq!(
            (label.program - 1) / 12,
            place,
            "{}/{}",
            label.style,
            label.name
        );
    }
}

/// The places of the notes in four bars: the bar, the sixteenth, and the drum.
fn places(pattern: &Pattern) -> HashSet<(usize, i64, u8)> {
    let bars = (0..4).map(|bar| (bar, &pattern.bars[bar % pattern.bars.len()]));
    bars.flat_map(|(bar, hits)| {
        hits.iter()
            .map(move |hit| (bar, (hit.tick + 2) / 6, hit.note))
    })
    .collect()
}

#[test]
fn each_pattern_is_a_pattern_of_its_own() {
    let all = ours();
    for (index, pattern) in all.iter().enumerate() {
        let name = &pattern.label.name;
        assert!(matches!(pattern.bars.len(), 2 | 4), "{name}");
        assert!(
            pattern.bars.iter().all(|bar| bar.len() >= 4),
            "{name} has a bar with few notes"
        );
        let here = places(pattern);
        for other in all[index + 1..]
            .iter()
            .filter(|other| other.label.style == pattern.label.style)
        {
            let there = places(other);
            let share =
                here.intersection(&there).count() as f64 / here.union(&there).count() as f64;
            assert!(
                share <= 0.6,
                "{name} and {} share {share} of their notes",
                other.label.name
            );
        }
    }
}

/// An open hi-hat would ring over the beats after it. The closed one or the pedal ends it,
/// because they are the same cymbals.
#[test]
fn an_open_hi_hat_is_closed_again() {
    const OPEN: u8 = 46;
    let closes = |key: u8| matches!(key, 42 | 44);
    for (name, text) in image::texts() {
        let file = parse(&text).unwrap();
        for (index, open) in file
            .notes
            .iter()
            .enumerate()
            .filter(|(_, note)| note.key == OPEN)
        {
            let mut later = file.notes[index + 1..].iter().chain(&file.notes);
            let next = later
                .find(|note| closes(note.key))
                .map_or(file.length, |note| note.start);
            let wait = (next - open.start).rem_euclid(file.length);
            assert!(
                wait > 0 && wait <= 2 * file.ticks_per_quarter_note,
                "{name} at {}: {wait}",
                open.start
            );
            let both = file
                .notes
                .iter()
                .any(|note| note.start == open.start && closes(note.key));
            assert!(
                !both,
                "{name} opens and closes the hi-hat at {}",
                open.start
            );
        }
    }
}
