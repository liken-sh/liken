//! Writes keys and chords the way the cases of the tests have them.

use chord::{Chord, Keys, Pitch};

const LETTERS: [&str; 12] = [
    "C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B",
];

pub fn letter(pitch: Pitch) -> &'static str {
    LETTERS[usize::from(pitch.half_steps())]
}

/// The keys that a text such as "C3 E3 G3" names. C4 is middle C.
pub fn keys(text: &str) -> Keys {
    let key = |word: &str| {
        let (name, octave) = word.split_at(word.len() - 1);
        let pitch = LETTERS.iter().position(|each| *each == name).unwrap();
        12 * (octave.parse::<u8>().unwrap() + 1) + pitch as u8
    };
    text.split_whitespace().map(key).collect()
}

/// A chord as its root, its steps, and the bass when that isn't the root.
pub fn steps(chord: Chord) -> String {
    let [_, _, third, fifth, seventh] = chord.numbers();
    let steps = format!("{} {third} {fifth} {seventh}", letter(chord.root));
    if chord.bass == chord.root {
        steps
    } else {
        format!("{steps} over {}", letter(chord.bass))
    }
}
