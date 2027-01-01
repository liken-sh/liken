//! What the patterns of the image have to be, as music.

use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::Path;

use bass::{Ears, Pattern, Player, load_patterns};
use chord::Chord;
use clock::room::{Room, Script};
use clock::{LoopBar, LoopChord, MILLISECOND, Time};
use drums::notation::parse;

/// The time between two ticks.
const INTERVAL: Time = 20 * MILLISECOND;

/// The open E string of a bass, and a D sharp on its G string.
const LOWEST: u8 = 28;
const HIGHEST: u8 = 51;

fn ours() -> Vec<Pattern> {
    load_patterns(&Path::new(env!("CARGO_MANIFEST_DIR")).join("patterns")).unwrap()
}

/// Loads one pattern, for a player that has no other.
fn only(program: usize) -> Vec<Pattern> {
    ours()
        .into_iter()
        .filter(|pattern| pattern.label.program == program)
        .collect()
}

fn ticks_of(pattern: &Pattern) -> i64 {
    96 * pattern.beats / pattern.unit
}

fn bar(script: &mut Script, number: i64, pattern: &Pattern) {
    script.bar(number, pattern.beats as u8, pattern.unit as u8);
}

/// Plays a script, and returns the notes: when each one began, and its key. It checks that
/// one note sounds at a time, and that none is left.
fn line(pattern: &Pattern, script: Script, has_keyboard: bool) -> Vec<(Time, u8)> {
    let name = &pattern.label.name;
    let room = Room::new(script);
    let ears = Ears {
        keyboard: has_keyboard,
        ..Ears::NONE
    };
    let patterns = only(pattern.label.program);
    let player = Player::new(patterns, Vec::new(), ears, Box::new(|_: usize| 0)).unwrap();
    let story = room.clone().follow(player, 2);
    assert!(!story.contains("\n= "), "{name}: {story}");
    let (mut sounds, mut notes) = (None, Vec::new());
    for (at, data) in room.writes() {
        for message in data.chunks(3) {
            match *message {
                [0x91, key, _] => {
                    assert_eq!(sounds.replace(key), None, "{name} plays two notes at {at}");
                    assert!((LOWEST..=HIGHEST).contains(&key), "{name} plays {key}");
                    notes.push((at, key));
                }
                [0x81, key, 0] => {
                    assert_eq!(sounds.take(), Some(key), "{name} ends another note at {at}")
                }
                [0xB1, 123, 0] => assert_eq!(sounds, None, "{name} cuts a note at {at}"),
                _ => panic!("{name} sent {message:?}"),
            }
        }
    }
    assert_eq!(sounds, None, "{name} left a note on");
    notes
}

/// The chord changes in the middle of each beat of the pattern, on each root in turn.
#[test]
fn each_pattern_under_every_chord() {
    let kinds: [&[u8]; 11] = [
        &[0, 4, 7],
        &[0, 3, 7],
        &[0, 3, 6],
        &[0, 4, 8],
        &[0, 2, 7],
        &[0, 5, 7],
        &[0, 4, 7, 10],
        &[0, 4, 7, 11],
        &[0, 3, 7, 10],
        &[0, 3, 6, 9],
        &[0, 4, 7, 9],
    ];
    for pattern in ours() {
        let mut script = Script::default();
        bar(&mut script, 1, &pattern);
        for (index, kind) in kinds.iter().flat_map(|kind| [*kind; 12]).enumerate() {
            let keys = kind
                .iter()
                .map(|interval| 60 + (index % 12) as u8 + interval);
            let down: Vec<u8> = keys.clone().flat_map(|key| [0x90, key, 90]).collect();
            let up: Vec<u8> = keys.flat_map(|key| [0x80, key, 0]).collect();
            // Two and a half beats, so each chord begins at another place.
            script.ticks(3, INTERVAL);
            script.other("chords", &down);
            script.other("chords", &up);
            script.ticks(57, INTERVAL);
        }
        let notes = line(&pattern, script, true);
        assert!(
            notes.len() >= kinds.len() * 12 / 2,
            "{} began {} notes",
            pattern.label.name,
            notes.len()
        );
    }
}

/// Every pattern on every kind of chord, with each other root after it.
#[test]
fn each_pattern_leads_to_every_chord() {
    let kinds = [
        "", "m", "5", "7", "m7", "maj7", "6", "sus4", "sus2", "dim7", "m7b5", "aug",
    ];
    let roots = [
        "C", "Db", "D", "Eb", "E", "F", "F#", "G", "Ab", "A", "Bb", "B",
    ];
    let chord = |at: usize| {
        let name = format!("{}{}", roots[at * (1 + at / 12 % 11) % 12], kinds[at % 12]);
        name.parse::<Chord>().unwrap().numbers()
    };
    for pattern in ours() {
        let (length, name) = (pattern.bars.len(), &pattern.label.name);
        let said = |number: usize| LoopBar {
            bar: number as i64,
            place: ((number - 1) % length + 1) as i64,
            length: length as i64,
            round: ((number - 1) / length % 128) as i64,
            taught: false,
            chords: [
                LoopChord {
                    beat: 1,
                    numbers: chord(number - 1),
                },
                LoopChord::default(),
            ],
        };
        let mut script = Script::default();
        script.clock(&said(1).message());
        script.clock(&said(2).message());
        for number in 1..=12 * 12 * length {
            bar(&mut script, number as i64, &pattern);
            script.ticks(1, INTERVAL);
            script.clock(&said(number + 2).message());
            script.ticks(ticks_of(&pattern) - 1, INTERVAL);
        }
        let notes = line(&pattern, script, false);
        let bar_time = ticks_of(&pattern) * INTERVAL;
        for number in 1..=12 * 12 * length {
            let (from, points) = (
                (number - 1) as Time * bar_time,
                &pattern.bars[(number - 1) % length],
            );
            let played: Vec<u8> = notes
                .iter()
                .filter(|(at, _)| (from..from + bar_time).contains(at))
                .map(|(_, key)| *key)
                .collect();
            let root = |number: usize| LOWEST + (12 + chord(number - 1)[1] - LOWEST % 12) % 12;
            if points[0].step == Some(bass::Step::Root) {
                assert_eq!(
                    played[0],
                    root(number),
                    "{name} begins bar {number} with another note"
                );
            }
            let leads = points
                .iter()
                .rfind(|point| point.step.is_some())
                .is_some_and(|point| point.leads);
            if leads && root(number) != root(number + 1) {
                let gap = played.last().unwrap().abs_diff(root(number + 1));
                assert_eq!(
                    gap, 1,
                    "{name} doesn't lead from bar {number} to the next root"
                );
            }
        }
    }
}

/// Somebody plays along with the loop, a new chord each 110 ms.
#[test]
fn a_hand_changes_no_note_of_a_loop() {
    let hands: [[u8; 3]; 3] = [[60, 64, 67], [60, 65, 69], [60, 64, 69]];
    for pattern in ours() {
        let bars = pattern.bars.len() as i64;
        let (mut script, mut keys) = (Script::default(), Vec::new());
        for step in 0..ticks_of(&pattern) * (bars + 1) * 2 / 11 {
            let (keys_of_the_chord, begins) = (hands[step as usize % 3], step * 11);
            keys.push((
                begins + 1,
                keys_of_the_chord.map(|key| [0x90, key, 100]).concat(),
            ));
            keys.push((
                begins + 10,
                keys_of_the_chord.map(|key| [0x80, key, 0]).concat(),
            ));
        }
        let mut keys = keys.into_iter().peekable();
        // Half a tick is 10 ms, and so the hand is between the ticks too.
        for number in 0..=bars {
            let next = number + 1;
            let chords = [["Am", "F", "C", "E"], ["", "", "G", ""]]
                .map(|names| names[number as usize % 4].parse::<Chord>().ok());
            let [first, second] = chords.map(|chord| chord.map(|chord| chord.numbers()));
            let said = LoopBar {
                bar: next,
                place: number % 4 + 1,
                length: 4,
                chords: [
                    LoopChord {
                        beat: 1,
                        numbers: first.unwrap(),
                    },
                    second
                        .map(|numbers| LoopChord { beat: 3, numbers })
                        .unwrap_or_default(),
                ],
                ..LoopBar::default()
            };
            script.clock(&said.message());
            bar(&mut script, number, &pattern);
            for half in 0..2 * ticks_of(&pattern) {
                if half % 2 == 0 {
                    script.clock(&[0xF8]);
                }
                let now = number * 2 * ticks_of(&pattern) + half;
                while let Some((_, data)) = keys.next_if(|(at, _)| *at <= now) {
                    script.other("chords", &data);
                }
                script.wait(INTERVAL / 2);
            }
        }
        let alone = line(&pattern, script.clone(), false);
        assert!(!alone.is_empty(), "{}", pattern.label.name);
        assert_eq!(
            line(&pattern, script, true),
            alone,
            "{}",
            pattern.label.name
        );
    }
}

fn texts(of: &str) -> HashMap<String, String> {
    let directory = Path::new(env!("CARGO_MANIFEST_DIR")).join(of);
    let files = grid::files_below(&directory).unwrap();
    let texts = files.into_iter().filter(|file| file.ends_with(".txt"));
    texts
        .map(|file| {
            (
                file.clone(),
                fs::read_to_string(directory.join(file)).unwrap(),
            )
        })
        .collect()
}

/// The line that says how a pattern swings, or the one that a line of triplets means.
fn swing_of(text: &str) -> String {
    let lines = || {
        text.lines()
            .map(|line| line.split('#').next().unwrap_or_default())
    };
    if let Some(line) = lines().find(|line| line.starts_with("swing ")) {
        return line.trim().into();
    }
    let triplets = lines().any(|line| {
        let mut words = line.split_whitespace();
        let first = words.next();
        let steps = words.map(str::len).sum::<usize>();
        !matches!(first, Some("like" | "time"))
            && !text.contains("/8")
            && (steps == 12 && !text.contains("3/4") || steps == 9)
    });
    if triplets {
        "swing 8 66.67".into()
    } else {
        String::new()
    }
}

/// So one name on both is a rhythm section.
#[test]
fn the_bass_and_the_drums_have_the_same_patterns() {
    let (drums, bass) = (texts("../drums/patterns"), texts("patterns"));
    assert_eq!(
        drums.keys().collect::<HashSet<_>>(),
        bass.keys().collect::<HashSet<_>>()
    );
    for pattern in ours() {
        let label = &pattern.label;
        let name = format!("{}/{:03}-{}.txt", label.style, label.program, label.name);
        let file = parse(&drums[&name]).unwrap();
        assert_eq!(
            (file.beats, file.unit, file.quarter_notes_per_minute),
            (
                pattern.beats,
                pattern.unit,
                pattern.quarter_notes_per_minute as f64
            ),
            "{name}"
        );
        assert_eq!(swing_of(&bass[&name]), swing_of(&drums[&name]), "{name}");
    }
}

/// These five have a kick with a rhythm of its own, and the bass belongs there. The test
/// leaves out the other patterns, because a bass isn't wrong when it's off the kick: a
/// walking bass has a note on each beat, punk rock has eighths, and a son clave has no kick.
#[test]
fn the_bass_meets_the_kick() {
    const KICK: u8 = 36;
    let drums = texts("../drums/patterns");
    for name in [
        "boogaloo",
        "linear-funk",
        "cowbell-funk",
        "tom-groove",
        "swung-funk",
    ] {
        let pattern = ours()
            .into_iter()
            .find(|pattern| pattern.label.name == name)
            .unwrap();
        let (_, text) = drums
            .iter()
            .find(|(file, _)| file.ends_with(&format!("-{name}.txt")))
            .unwrap();
        let file = parse(text).unwrap();
        let tick = file.ticks_per_quarter_note / clock::TICKS_PER_QUARTER_NOTE;
        let kicks: HashSet<i64> = file
            .notes
            .iter()
            .filter(|note| note.key == KICK)
            .map(|note| note.start / tick)
            .collect();
        let notes = (0..file.bars()).flat_map(|bar| {
            let points = pattern.bars[bar as usize % pattern.bars.len()].iter();
            points
                .filter(|point| point.step.is_some())
                .map(move |point| (bar, point.tick))
        });
        let (on, off): (Vec<_>, Vec<_>) =
            notes.partition(|(bar, at)| kicks.contains(&(bar * ticks_of(&pattern) + at)));
        assert!(
            on.len() > off.len(),
            "{name}: {} on the kick and {} off it",
            on.len(),
            off.len()
        );
    }
}
