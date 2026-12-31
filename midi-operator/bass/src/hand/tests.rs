use super::*;

/// The root and the bass note of a chord.
type Root = Option<(u8, u8)>;

const fn on(root: u8) -> Root {
    Some((root, root))
}

/// Plays on a hand without a clock. Each call is at a time of its own, after waiting.
struct Pianist {
    hand: Hand,
    at: Time,
}

impl Pianist {
    /// Holds some keys that went down together.
    fn holding(keys: &[u8]) -> Self {
        let mut pianist = Self {
            hand: Hand::new(None),
            at: 1_000_000 * MILLISECOND,
        };
        pianist.press(keys);
        pianist
    }

    fn wait(&mut self, milliseconds: Time) {
        self.at += milliseconds * MILLISECOND;
    }

    fn press(&mut self, keys: &[u8]) {
        self.send(0x90, keys, 100);
    }

    fn lift(&mut self, keys: &[u8]) {
        self.send(0x80, keys, 0);
    }

    fn send(&mut self, status: u8, keys: &[u8], velocity: u8) {
        for byte in keys.iter().flat_map(|&key| [status, key, velocity]) {
            self.hand.receive(self.at, byte);
        }
    }

    /// The chord now, as the bass would play it.
    fn root(&mut self) -> Root {
        self.hand
            .chord(self.at)
            .map(|[root, bass, ..]| (root, bass))
    }
}

/// The major and minor triads on the white keys, by their root.
const TRIADS: [(u8, [u8; 3]); 6] = [
    (0, [0, 4, 7]),
    (2, [2, 5, 9]),
    (4, [4, 7, 11]),
    (5, [5, 9, 0]),
    (7, [7, 11, 2]),
    (9, [9, 0, 4]),
];

/// All close positions of the triads whose lowest key is in the range, with their root.
fn voicings(from: u8, to: u8) -> Vec<(u8, Vec<u8>)> {
    let lowest = TRIADS
        .iter()
        .flat_map(|triad| (from..=to).map(move |low| (triad, low)));
    lowest
        .filter(|((_, notes), low)| notes.contains(&(low % 12)))
        .map(|((root, notes), low)| {
            (
                *root,
                (low..)
                    .filter(|key| notes.contains(&(key % 12)))
                    .take(3)
                    .collect(),
            )
        })
        .collect()
}

/// Holds the chord, plays two notes above it, and says where the bass left its root.
/// Without a root, the keys alone say which one it is.
fn left(root: Option<u8>, keys: &[u8], first: u8, second: u8, legato: bool) -> Option<String> {
    let mut pianist = Pianist::holding(keys);
    pianist.wait(100);
    let want = pianist.root();
    if root.is_some_and(|root| want != on(root)) {
        return Some(format!("{keys:?} alone is {want:?}"));
    }
    let mut steps = [
        (true, first),
        (false, first),
        (true, second),
        (false, second),
    ];
    if legato && first != second {
        steps.swap(1, 2);
    }
    for (down, key) in steps {
        pianist.wait(200);
        if down {
            pianist.press(&[key])
        } else {
            pianist.lift(&[key])
        }
        pianist.wait(100);
        let got = pianist.root();
        if got != want {
            return Some(format!(
                "{keys:?} with {first} and {second}: {got:?}, want {want:?}"
            ));
        }
    }
    None
}

/// Each melody has two notes, up to 14 half steps above a chord that stays down, with
/// every pair of notes. Some of them name another chord with the keys below.
#[test]
fn a_melody_above_a_held_chord_moves_no_root() {
    let pairs = || (1..=14).flat_map(|first| (1..=14).map(move |second| (first, second)));
    for (from, to, pedal) in [
        (53, 67, None),
        (36, 52, None),
        (55, 66, Some(36)),
        (55, 66, Some(38)),
    ] {
        for (root, triad) in voicings(from, to) {
            let top = triad[2];
            let keys: Vec<u8> = pedal.into_iter().chain(triad).collect();
            // Over the left hand's key, the chord can have another root.
            let root = pedal.is_none().then_some(root);
            let moved: Vec<String> = pairs()
                .flat_map(|pair| [(pair, false), (pair, true)])
                .filter_map(|((first, second), legato)| {
                    left(root, &keys, top + first, top + second, legato)
                })
                .collect();
            assert_eq!(moved, [""; 0]);
        }
    }
}

/// A melody often has a note on the beat, together with the chord. More than a fourth
/// above the chord, it's no part of it.
#[test]
fn a_melody_note_that_comes_with_the_chord() {
    for (root, keys) in voicings(53, 67) {
        for note in keys[2] + 6..=keys[2] + 19 {
            let mut pianist = Pianist::holding(&[&[note], &keys[..]].concat());
            pianist.wait(100);
            assert_eq!(pianist.root(), on(root), "{keys:?} with {note}");
        }
    }
}

/// Up to a fourth above the chord, a melody note that comes with it can be a ninth or an
/// eleventh. These notes make no seventh chord with the triad, which would be another
/// name for the same keys.
#[test]
fn a_melody_note_close_above_the_chord_that_comes_with_it() {
    for (name, keys, root) in [
        ("C on its third, with a D", [64, 67, 72, 74], 0),
        ("C on its third, with an F", [64, 67, 72, 77], 0),
        ("C on its fifth, with an F", [55, 60, 64, 65], 0),
        ("G on its third, with an A", [59, 62, 67, 69], 7),
        ("G on its third, with a C", [59, 62, 67, 72], 7),
        ("F on its fifth, with a B flat", [60, 65, 69, 70], 5),
        ("A minor on its third, with a B", [60, 64, 69, 71], 9),
        ("A minor on its third, with a D", [60, 64, 69, 74], 9),
    ] {
        let mut pianist = Pianist::holding(&keys);
        pianist.wait(100);
        assert_eq!(pianist.root(), on(root), "{name}");
    }
}

/// A chord that somebody rolls up has the root of all its notes. The first three can
/// have a name of their own.
#[test]
fn a_chord_that_is_rolled_up_slowly() {
    let chords = [
        ("G7 on its third", [59, 62, 65, 67], 7),
        ("C7 on its third", [64, 67, 70, 72], 0),
        ("C major 7 on its third", [64, 67, 71, 72], 0),
        ("G7 on its root", [55, 59, 62, 65], 7),
    ];
    for (name, keys, root) in chords {
        for gaps in [[10, 10, 10], [45, 45, 45], [30, 40, 70], [100, 100, 100]] {
            let mut pianist = Pianist::holding(&keys[..1]);
            for (gap, key) in gaps.into_iter().zip(&keys[1..]) {
                pianist.wait(gap);
                pianist.press(&[*key]);
            }
            pianist.wait(100);
            assert_eq!(pianist.root(), on(root), "{name}, {gaps:?} ms apart");
        }
    }
}

/// A melody note above a chord moves no root, also when it comes so soon that it could be
/// the next key of a roll, and nobody has asked for the chord yet.
#[test]
fn a_melody_note_soon_after_the_chord() {
    for (name, gap, after) in [
        ("a chord whose keys go down together", 0, 60),
        ("one whose keys are a little apart", 8, 60),
        ("one whose keys are 17 ms apart", 17, 110),
        ("one whose keys are 25 ms apart", 25, 60),
        ("one whose keys are 35 ms apart", 35, 75),
        ("a quick roll", 45, 110),
        ("a slow roll", 100, ROLLING / MILLISECOND + 10),
    ] {
        for (root, keys) in voicings(53, 67) {
            for note in keys[2] + 1..=keys[2] + 14 {
                let mut pianist = Pianist::holding(&[]);
                for key in &keys {
                    pianist.wait(gap);
                    pianist.press(&[*key]);
                }
                pianist.wait(after);
                pianist.press(&[note]);
                pianist.wait(100);
                assert_eq!(
                    pianist.root(),
                    on(root),
                    "{name}: {keys:?}, and then {note}"
                );
            }
        }
    }
}

/// The hand moves to a chord with one or two fingers, or puts one down after a low key,
/// and a melody follows soon.
#[test]
fn a_melody_note_soon_after_a_move() {
    type Keys = &'static [u8];
    let cases: [(&str, Keys, Keys, Keys); 3] = [
        ("Csus4 to C with one finger", &[55, 60, 65], &[65], &[64]),
        (
            "G to C with two fingers",
            &[55, 59, 62],
            &[59, 62],
            &[60, 64],
        ),
        ("a low E, then C", &[52], &[], &[60, 64, 67]),
    ];
    for (name, held, up, struck) in cases {
        let mut pianist = Pianist::holding(held);
        pianist.wait(125);
        pianist.lift(up);
        pianist.press(struck);
        pianist.wait(110);
        pianist.press(&[69]);
        pianist.wait(100);
        assert_eq!(pianist.root(), on(0), "{name}, and an A");
    }
}

/// What a hand does at once: the keys that go down, the keys that go up, how many
/// milliseconds after the others they do, and the chord half a second later.
type Step = (&'static [u8], &'static [u8], Time, Root);

const C: Root = on(0);
const D: Root = on(2);
const E: Root = on(4);
const F: Root = on(5);
const G: Root = on(7);
const A: Root = on(9);

#[test]
fn the_chord_of_a_hand() {
    let cases: [(&str, &[Step]); 14] = [
        (
            "C to A minor with one finger",
            &[(&[60, 64, 67], &[], 0, C), (&[69], &[67], 60, A)],
        ),
        (
            "C to A minor low in the left hand",
            &[(&[48, 52, 55], &[], 0, C), (&[57], &[55], 60, A)],
        ),
        (
            "C to E minor with one finger",
            &[(&[60, 64, 67], &[], 0, C), (&[59], &[60], 60, E)],
        ),
        (
            "another inversion, and then a melody",
            &[
                (&[60, 64, 67], &[], 0, C),
                (&[64, 67, 72], &[60, 64, 67], 0, C),
                (&[74], &[], 0, C),
            ],
        ),
        (
            "another inversion above the last one, and then a melody",
            &[
                (&[52, 55, 60], &[], 0, C),
                (&[64, 67, 72], &[52, 55, 60], 200, C),
                (&[74], &[], 0, C),
            ],
        ),
        (
            "a chord above the last one, which goes up late",
            &[
                (&[60, 64, 67], &[], 0, C),
                (&[69, 72, 76], &[60, 64, 67], 250, A),
            ],
        ),
        (
            "D minor above C, which goes up late",
            &[
                (&[48, 52, 55], &[], 0, C),
                (&[62, 65, 69], &[48, 52, 55], 250, D),
            ],
        ),
        (
            "C to F with two fingers that leave late",
            &[(&[60, 64, 67], &[], 0, C), (&[65, 69], &[64, 67], 250, F)],
        ),
        (
            "a low note that comes after the chord",
            &[(&[60, 64, 67], &[], 0, C), (&[38], &[], 0, Some((0, 2)))],
        ),
        (
            "a low note that comes after the chord and a melody",
            &[
                (&[64, 67, 72], &[], 0, C),
                (&[83], &[], 0, C),
                (&[38], &[83], 0, Some((0, 2))),
            ],
        ),
        (
            "a melody note together with the chord, and others after it",
            &[(&[64, 67, 72, 83], &[], 0, C), (&[74], &[83], 0, C)],
        ),
        (
            "chords over a low note that stays",
            &[
                (&[36, 60, 64, 67], &[], 0, C),
                (&[65, 69], &[64, 67], 0, Some((5, 0))),
                (&[59, 62, 67], &[60, 65, 69], 0, Some((7, 0))),
            ],
        ),
        (
            "G from its fingers, one after the other",
            &[(&[55], &[], 0, G), (&[59], &[], 0, G), (&[62], &[], 0, G)],
        ),
        (
            "C from its third up, one after the other",
            &[(&[52], &[], 0, E), (&[55], &[], 0, E), (&[60], &[], 0, C)],
        ),
    ];
    for (name, steps) in cases {
        let mut pianist = Pianist::holding(&[]);
        for (down, up, overlap, want) in steps {
            let (before, after): (&[u8], &[u8]) = if *overlap == 0 { (up, &[]) } else { (&[], up) };
            pianist.lift(before);
            pianist.wait(5);
            pianist.press(down);
            pianist.wait(*overlap);
            pianist.lift(after);
            pianist.wait(500);
            assert_eq!(pianist.root(), *want, "{name}: {down:?} down, {up:?} up");
        }
    }
}

/// The chord goes up a moment after a melody key went down, in each order of its fingers.
#[test]
fn a_chord_that_is_let_go_under_a_melody() {
    for note in [74, 76, 77, 79, 81, 83] {
        for order in [[60, 64, 67], [67, 64, 60], [64, 60, 67]] {
            let mut pianist = Pianist::holding(&[60, 64, 67]);
            pianist.wait(2000);
            pianist.press(&[note]);
            for key in order {
                pianist.wait(30);
                pianist.lift(&[key]);
                assert_eq!(
                    pianist.root(),
                    C,
                    "{note} above, and {key} of {order:?} went up"
                );
            }
        }
    }
}
