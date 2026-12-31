//! The answers to many hands and names. A Go package with the same job wrote the files in
//! testdata/ before this crate took its place. Each file says at its top what its lines are.
//! After a change that you want, correct the lines that differ.

use std::collections::HashMap;

use chord::{Chord, Keys, Pitch, begins};

const HELD: &str = include_str!("../testdata/held-keys.txt");
const TYPED: &str = include_str!("../testdata/typed.txt");
const WRITTEN: &str = include_str!("../testdata/written.txt");

fn lines(file: &str) -> impl Iterator<Item = &str> {
    file.lines()
        .filter(|line| !line.is_empty() && !line.starts_with('#'))
}

fn numbers(text: &str) -> Vec<u8> {
    text.split_whitespace()
        .map(|each| each.parse().unwrap())
        .collect()
}

fn chord(text: &str) -> Chord {
    Chord::from_numbers(numbers(text).try_into().unwrap()).unwrap()
}

/// Fails with the first of the wrong answers, and says how many there are.
fn expect_none(wrong: Vec<String>) {
    let first = wrong[..wrong.len().min(20)].join("\n");
    assert!(wrong.is_empty(), "{} wrong answers:\n{first}", wrong.len());
}

const MIDDLE_C: u8 = 60;

/// The highest place of the lowest key.
const LAST: u8 = MIDDLE_C + 11;

/// The answers to the sets of keys, by their half steps above the lowest key.
#[derive(Default)]
struct Held {
    /// The chord of each letter, on C as the lowest key.
    letters: HashMap<char, Chord>,
    /// A letter for each number of keys below middle C.
    below: Vec<(Vec<u8>, Vec<char>)>,
    /// A letter for each place of the lowest key, up to [`LAST`].
    places: HashMap<Vec<u8>, Vec<char>>,
}

fn held() -> Held {
    let mut held = Held::default();
    for line in lines(HELD) {
        if let Some((letter, answer)) = line.split_once(" = ") {
            held.letters.insert(letter.parse().unwrap(), chord(answer));
        } else if let Some((keys, places)) = line.split_once("@ ") {
            held.places.insert(numbers(keys), places.chars().collect());
        } else {
            let (others, words) = line.split_once(':').unwrap();
            let others = numbers(others);
            let next = others.last().map_or(0, |key| key + 1);
            for (highest, word) in (next..).zip(words.split_whitespace()) {
                let keys = [others.as_slice(), &[highest]].concat();
                held.below.push((keys, word.chars().collect()));
            }
        }
    }
    held
}

impl Held {
    /// The answer to the keys, with the lowest one at a place.
    fn want(&self, keys: &[u8], below: &[char], lowest: u8) -> Option<Chord> {
        let letter = match self.places.get(keys) {
            Some(places) => places[places.len() - 1 - usize::from(LAST - lowest)],
            None => below[keys.iter().filter(|&key| lowest + key < MIDDLE_C).count()],
        };
        let on_c = self.letters.get(&letter)?;
        Some(Chord {
            root: on_c.root.up(lowest),
            bass: on_c.bass.up(lowest),
            ..*on_c
        })
    }
}

#[test]
fn held_keys_have_the_same_chords() {
    let held = held();
    let mut wrong = Vec::new();
    for (keys, below) in &held.below {
        assert_eq!(below.len(), keys.len() + 1, "the word of {keys:?}");
        let first = MIDDLE_C - 12 - keys[keys.len() - 1];
        for lowest in first..=LAST {
            let notes: Vec<u8> = keys.iter().map(|key| lowest + key).collect();
            let got = Keys::from_iter(notes.iter().copied()).chord();
            let want = held.want(keys, below, lowest);
            if got != want {
                wrong.push(format!("the notes {notes:?} are {got:?}, want {want:?}"));
            }
        }
    }
    expect_none(wrong);
    assert!(
        held.below.len() > 28_000,
        "the file has only {} sets",
        held.below.len()
    );
}

/// Each line of the file has a text with which a name can begin. All texts that are one
/// character longer are on a line too, or no name begins with them.
#[test]
fn typed_names_are_the_same_chords() {
    let or_none = |text: &'static str| (text != ".").then_some(text);
    let tried = (0..128).map(char::from).chain("♯♭é°Δ".chars());
    let tried: Vec<char> = tried.collect();
    let mut wrong = Vec::new();
    for line in lines(TYPED) {
        let columns: Vec<_> = line.split('\t').collect();
        let [text, found, written, next] = columns[..] else {
            panic!("{line:?} hasn't four columns");
        };
        let got: Option<Chord> = text.parse().ok();
        if got != or_none(found).map(chord) {
            wrong.push(format!("{text:?} is {got:?}, want {found}"));
        }
        let got = got.map(|chord| chord.to_string());
        if got.as_deref() != or_none(written) {
            wrong.push(format!("{text:?} is written {got:?}, want {written}"));
        }
        for each in &tried {
            let longer = format!("{text}{each}");
            let want = or_none(next).is_some_and(|next| next.contains(*each));
            if begins(&longer) != want {
                wrong.push(format!("{longer:?} begins a name: want {want}"));
            }
            if !want && longer.parse::<Chord>().is_ok() {
                wrong.push(format!("{longer:?} is a chord, and begins none"));
            }
        }
    }
    expect_none(wrong);
}

#[test]
fn chords_are_written_the_same() {
    let mut wrong = Vec::new();
    for line in lines(WRITTEN) {
        let (steps, names) = line.split_once(": ").unwrap();
        let [root, third, fifth, seventh] = numbers(steps)[..] else {
            panic!("{line:?} hasn't a root and three steps");
        };
        for (bass, want) in Pitch::all().zip(names.split(' ')) {
            let numbers = [root, bass.half_steps(), third, fifth, seventh];
            let got = Chord::from_numbers(numbers).unwrap().to_string();
            if got != want {
                wrong.push(format!("{numbers:?} is written {got}, want {want}"));
            }
        }
        assert_eq!(names.split(' ').count(), 12, "{line}");
    }
    expect_none(wrong);
}
