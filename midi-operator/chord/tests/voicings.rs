//! The note that the bass plays under each way to hold a chord, compared with release
//! 2026.12.30-002. The bass follows most voicings, and can't follow all of them: a ninth at
//! the bottom is another bass, and some keys have two names. A new rule should lose none
//! that were right, and this test says which ones it loses.

use std::collections::BTreeMap;

use chord::{Keys, Pitch};

/// The chords that people play, by their half steps above the root.
const KINDS: [(&str, &[i32]); 46] = [
    ("major", &[0, 4, 7]),
    ("minor", &[0, 3, 7]),
    ("dim", &[0, 3, 6]),
    ("aug", &[0, 4, 8]),
    ("sus2", &[0, 2, 7]),
    ("sus4", &[0, 5, 7]),
    ("6", &[0, 4, 7, 9]),
    ("m6", &[0, 3, 7, 9]),
    ("7", &[0, 4, 7, 10]),
    ("maj7", &[0, 4, 7, 11]),
    ("m7", &[0, 3, 7, 10]),
    ("m(maj7)", &[0, 3, 7, 11]),
    ("m7b5", &[0, 3, 6, 10]),
    ("dim7", &[0, 3, 6, 9]),
    ("7sus4", &[0, 5, 7, 10]),
    ("7b5", &[0, 4, 6, 10]),
    ("7#5", &[0, 4, 8, 10]),
    ("sus2/4", &[0, 2, 5, 7]),
    ("7-without-5", &[0, 4, 10]),
    ("maj7-without-5", &[0, 4, 11]),
    ("m7-without-5", &[0, 3, 10]),
    ("add9", &[0, 4, 7, 14]),
    ("m(add9)", &[0, 3, 7, 14]),
    ("6/9", &[0, 4, 7, 9, 14]),
    ("m6/9", &[0, 3, 7, 9, 14]),
    ("9", &[0, 4, 7, 10, 14]),
    ("maj9", &[0, 4, 7, 11, 14]),
    ("m9", &[0, 3, 7, 10, 14]),
    ("9sus4", &[0, 5, 7, 10, 14]),
    ("9-without-5", &[0, 4, 10, 14]),
    ("maj9-without-5", &[0, 4, 11, 14]),
    ("m9-without-5", &[0, 3, 10, 14]),
    ("add11", &[0, 4, 7, 17]),
    ("m(add11)", &[0, 3, 7, 17]),
    ("m11", &[0, 3, 7, 10, 17]),
    ("m11-with-9", &[0, 3, 7, 10, 14, 17]),
    ("maj7#11", &[0, 4, 7, 11, 18]),
    ("m7b5-with-11", &[0, 3, 6, 10, 17]),
    ("13", &[0, 4, 7, 10, 21]),
    ("13-without-5", &[0, 4, 10, 21]),
    ("maj13", &[0, 4, 7, 11, 21]),
    ("m13", &[0, 3, 7, 10, 21]),
    ("7b9", &[0, 4, 7, 10, 13]),
    ("7#9", &[0, 4, 7, 10, 15]),
    ("7b13", &[0, 4, 7, 10, 20]),
    ("13b9", &[0, 4, 10, 13, 21]),
];

/// The marks of the release, a group on each line. A plus is a voicing where the bass was
/// right.
const RELEASED: &str = include_str!("../testdata/release-2026.12.30-002.txt");

/// C3 F3 A flat 3 B flat 3 are F minor under a B flat. With a D above middle C, which
/// doesn't count, they'd be B flat 9.
const ACCEPTED: [&str; 4] = [
    "9 drop-2 from key 4, 4 keys below middle C",
    "9sus4 drop-2 from key 4, 4 keys below middle C",
    "m9 drop-2 from key 4, 4 keys below middle C",
    "m11-with-9 drop-3 from key 5, 4 keys below middle C",
];

/// Under a melody, the release took the note of an augmented triad that comes first from
/// C up. So with the root on another key, it was right only where the hand lay well. The
/// lowest key is the root now. The first two are as G sharp, C, and E under a B flat.
const AUGMENTED: [&str; 26] = [
    "7#5 drop-2 from key 1, 1 keys below middle C",
    "7#5 drop-2 from key 1, 4 keys below middle C",
    "aug under-a-melody 6 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 7 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 8 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 8 above, from key 2, 4 keys below middle C",
    "aug under-a-melody 9 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 9 above, from key 2, 4 keys below middle C",
    "aug under-a-melody 10 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 10 above, from key 2, 4 keys below middle C",
    "aug under-a-melody 11 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 11 above, from key 2, 4 keys below middle C",
    "aug under-a-melody 12 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 13 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 14 above, from key 2, 2 keys below middle C",
    "aug under-a-melody 6 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 6 above, from key 3, 4 keys below middle C",
    "aug under-a-melody 7 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 7 above, from key 3, 4 keys below middle C",
    "aug under-a-melody 8 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 9 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 10 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 11 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 12 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 13 above, from key 3, 1 keys below middle C",
    "aug under-a-melody 14 above, from key 3, 1 keys below middle C",
];

const MIDDLE_C: i32 = 60;

/// One way to hold a kind of chord.
struct Voicing {
    name: String,
    /// In half steps above the root, from the lowest one up.
    keys: Vec<i32>,
    /// The note that the bass should play, in half steps above the root.
    want: i32,
}

/// The voicings, in groups of one kind and one layout.
#[derive(Default)]
struct Voicings(BTreeMap<String, Vec<Voicing>>);

impl Voicings {
    fn add(&mut self, group: &str, how: &str, mut keys: Vec<i32>, want: i32) {
        keys.sort_unstable();
        keys.dedup();
        self.0.entry(group.to_owned()).or_default().push(Voicing {
            name: format!("{group}{how}"),
            keys,
            want,
        });
    }

    fn all() -> Self {
        let mut all = Self::default();
        for (kind, notes) in KINDS {
            all.add(&format!("{kind} spelled"), "", notes.to_vec(), 0);
            let mut pitches: Vec<_> = notes.iter().map(|note| note % 12).collect();
            pitches.sort_unstable();
            for turn in 0..pitches.len() {
                let mut keys = pitches[turn..].to_vec();
                keys.extend(pitches[..turn].iter().map(|note| note + 12));
                all.turned(kind, turn + 1, &keys);
            }
        }
        all
    }

    /// Adds what a hand can do with a chord that begins with one of its keys.
    fn turned(&mut self, kind: &str, from: usize, keys: &[i32]) {
        let (lowest, top) = (keys[0], keys[keys.len() - 1]);
        let close = format!(" from key {from}");
        self.add(&format!("{kind} close"), &close, keys.to_vec(), 0);
        for drop in (2..=3).filter(|_| keys.len() > 3) {
            let mut lower = keys.to_vec();
            lower[keys.len() - drop] -= 12;
            self.add(&format!("{kind} drop-{drop}"), &close, lower, 0);
        }
        for below in 7..=14 {
            let how = format!(" {below} below key {from}");
            let keys = [&[lowest - below], keys].concat();
            self.add(&format!("{kind} over-a-bass"), &how, keys, lowest - below);
        }
        for above in (1..=14).filter(|_| keys.len() <= 4) {
            let how = format!(" {above} above, from key {from}");
            let keys = [&[top + above], keys].concat();
            self.add(&format!("{kind} under-a-melody"), &how, keys, 0);
        }
    }
}

impl Voicing {
    /// Whether the bass is right with none of the keys below middle C, and then with one,
    /// two, and so on.
    fn marks(&self) -> impl Iterator<Item = bool> {
        let above_all = self.keys[self.keys.len() - 1] + 1;
        self.keys
            .iter()
            .copied()
            .chain([above_all])
            .map(|at_middle_c| {
                let up = MIDDLE_C - at_middle_c;
                let held: Keys = self.keys.iter().map(|key| (key + up) as u8).collect();
                let want = Pitch::of((self.want + up) as u8);
                held.chord().is_some_and(|found| found.bass == want)
            })
    }
}

#[test]
fn no_voicing_loses_its_root() {
    let all = Voicings::all();
    let (mut right, mut lost) = (0, Vec::new());
    for line in RELEASED.lines() {
        let (before, group) = line.split_once(' ').unwrap();
        let mut before = before.chars();
        for voicing in &all.0[group] {
            for (low, now) in voicing.marks().enumerate() {
                let name = format!("{}, {low} keys below middle C", voicing.name);
                let was = before.next() == Some('+');
                right += usize::from(now);
                let accepted = ACCEPTED.iter().chain(&AUGMENTED).any(|each| *each == name);
                if was && !now && !accepted {
                    lost.push(name);
                }
            }
        }
        assert_eq!(
            before.next(),
            None,
            "{group} has fewer voicings than the release"
        );
    }
    assert!(
        lost.is_empty(),
        "the bass was right, and isn't now: {lost:#?}"
    );
    assert!(right >= 12_007, "only {right} voicings have the right bass");
}
