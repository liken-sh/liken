//! What the drums play with a form.

mod image;

use std::collections::{BTreeMap, BTreeSet};

use clock::log::quoted;
use drums::{Dice, Named, Pattern, Player};
use grid::form::letters;
use image::{Note, Tune, as_written};

const KICK: u8 = 36;
const SNARE: u8 = 38;
const HAT: u8 = 42;
const PEDAL: u8 = 44;
const OPEN: u8 = 46;
const CRASH: u8 = 49;
const RIDE: u8 = 51;

/// The bars 1 to a number, on a loop of some bars.
fn song(pattern: &Pattern, form: Option<u8>, length: i64, bars: i64) -> Tune {
    let mut tune = Tune::of(pattern, length);
    form.into_iter().for_each(|form| tune.form(form));
    (1..=bars).for_each(|bar| tune.bar(bar));
    tune
}

fn player(pattern: &Pattern, forms: &[Named], pick: usize) -> Player {
    Player::new(vec![pattern.clone()], forms.to_vec(), as_written(pick)).unwrap()
}

fn number(forms: &[Named], name: &str) -> u8 {
    forms.iter().find(|form| form.name == name).unwrap().number as u8
}

/// Reads a bar such as "hat:7.5. kick:8...".
fn read_bar(line: &str) -> BTreeSet<Note> {
    let keys = BTreeMap::from([
        ("kick", 36),
        ("snare", 38),
        ("floor-tom", 41),
        ("hat", 42),
        ("pedal", 44),
        ("open", 46),
        ("crash", 49),
        ("high-tom", 50),
        ("ride", 51),
        ("cowbell", 56),
    ]);
    let voices = line.split(' ').map(|voice| voice.split_once(':').unwrap());
    voices
        .flat_map(|(voice, steps)| {
            let key = keys[voice];
            let strokes = (0..).zip(steps.bytes()).filter(|(_, step)| *step != b'.');
            strokes.map(move |(step, digit)| Note {
                step,
                key,
                velocity: 14 * (digit - b'0'),
            })
        })
        .collect()
}

#[test]
fn the_forms_play_what_the_prototype_played() {
    let (patterns, forms) = image::whole();
    let text = include_str!("../testdata/prototype.txt");
    let cases: Vec<&str> = text.split("@ ").skip(1).collect();
    assert_eq!(cases.len(), 9);
    for case in cases {
        let (name, lines) = case.split_once('\n').unwrap();
        let [form, file, pick] = name.split(' ').collect::<Vec<_>>()[..] else {
            panic!("the case {name}");
        };
        let pattern = image::find(&patterns, file.split_once('-').unwrap().1);
        let pick = pick.parse().unwrap();
        // The prototype had a loop of 8 bars for two of them, and of 4 bars for the funk.
        for length in [0, 4, 8] {
            let tune = song(&pattern, Some(number(&forms, form)), length, 49);
            let bars = tune.bars(player(&pattern, &forms, pick));
            let mut want = vec![BTreeSet::new(); 49];
            for line in lines.lines() {
                let (bar, notes) = line
                    .trim_start_matches(['+', '*', ' '])
                    .split_once(' ')
                    .unwrap();
                want[bar.parse::<usize>().unwrap() - 1].extend(read_bar(notes));
            }
            for (bar, (played, want)) in (1..).zip(bars.into_iter().zip(want)) {
                let count = played.len();
                let played: BTreeSet<Note> = played.into_iter().collect();
                assert_eq!(played, want, "bar {bar} of {name} on a loop of {length}");
                assert_eq!(count, want.len(), "bar {bar} of {name} has a note twice");
            }
        }
    }
}

/// One line for each form and loop: its bars until it begins again. A script that has the rule
/// of plan 07 and not this code made the file.
#[test]
fn the_picture_of_each_form_on_each_loop() {
    let (_, forms) = image::whole();
    let mut now = String::new();
    for Named { name, form, .. } in forms.iter().filter(|each| !each.form.is_plain()) {
        for length in 1..=32 {
            now += &format!("{name} {length} {}\n", letters(form, length));
        }
    }
    assert_eq!(now, include_str!("../testdata/forms.txt"));
}

/// A `Sequencer` without `spec.form` gets the form of the style.
#[test]
fn a_style_has_its_form() {
    let (patterns, forms) = image::whole();
    for (name, form) in [
        ("straight-eighths", "signpost"),
        ("sixteenth-funk", "hold-the-one"),
        ("laid-back-soul", "trading"),
    ] {
        let pattern = image::find(&patterns, name);
        let play = |form| song(&pattern, form, 8, 34).bars(player(&pattern, &forms, 0));
        assert_eq!(play(None), play(Some(number(&forms, form))), "{name}");
        assert_eq!(play(Some(0)), play(None), "{name}");
        assert_ne!(play(None), play(Some(1)), "{name}");
    }
}

#[test]
fn another_form_begins_with_the_next_bar() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let [plain, signpost] =
        [1, 2].map(|form| song(&pattern, Some(form), 8, 16).bars(player(&pattern, &forms, 0)));
    let mut tune = Tune::of(&pattern, 8);
    let after = |tune: &mut Tune, bytes: &[u8]| tune.script.clock(bytes);
    (1..=8).for_each(|bar| tune.bar(bar));
    after(&mut tune, &[0xB9, 3, 1]);
    (9..=15).for_each(|bar| tune.bar(bar));
    // A form that isn't there, another channel, and another controller change nothing.
    after(&mut tune, &[0xB9, 3, 99, 0xB0, 3, 2, 0xB9, 7, 2]);
    tune.bar(16);
    after(&mut tune, &[0xB9, 3, 0]);
    (17..=24).for_each(|bar| tune.bar(bar));
    let bars = tune.bars(player(&pattern, &forms, 0));
    assert_eq!(bars[..8], signpost[..8]);
    assert_eq!(bars[8..16], plain[8..16]);
    // It goes on where the song is, with the ride, and without a crash for a turn that it
    // didn't play.
    let keys: BTreeSet<u8> = bars[16].iter().map(|note| note.key).collect();
    assert_eq!(keys, BTreeSet::from([KICK, SNARE, PEDAL, RIDE]));
}

/// Nothing but the place of the bar says what plays, so a pod that starts in the middle agrees
/// with the others. Only the crash is missing when it didn't play the turn before it.
#[test]
fn drums_that_start_late() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    for length in [0, 5, 12] {
        let whole = song(&pattern, None, length, 70).bars(player(&pattern, &forms, 1));
        for first in [2, 8, 9, 16, 17, 24, 25, 33, 40, 49] {
            let mut tune = Tune::of(&pattern, length);
            (first..=70).for_each(|bar| tune.bar(bar));
            let late = tune.bars(player(&pattern, &forms, 1));
            let first = first as usize;
            assert_eq!(
                late[1..],
                whole[first..],
                "from bar {first} on a loop of {length}"
            );
            assert!(!late[0].iter().any(|note| note.key == CRASH));
        }
    }
}

/// The crash belongs to the turn and not to the form that comes next.
#[test]
fn a_crash_comes_after_a_turn_that_the_drums_played() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let crash_after = |before: &dyn Fn(&mut Tune)| {
        let mut tune = Tune::of(&pattern, 8);
        (25..=32).for_each(|bar| tune.bar(bar));
        before(&mut tune);
        tune.bar(33);
        let bars = tune.bars(player(&pattern, &forms, 0));
        bars.last().unwrap().iter().any(|note| note.key == CRASH)
    };
    assert!(crash_after(&|_| {}));
    assert!(crash_after(&|tune| tune.form(5)));
    assert!(!crash_after(&|tune| tune.form(1)), "plain adds nothing");
    let stop = |tune: &mut Tune| tune.script.clock(&[0xFC]);
    assert!(!crash_after(&stop), "the song begins anew");
}

#[test]
fn the_drums_play_plain_while_somebody_teaches_a_loop() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let teach = |form| {
        let mut tune = Tune::of(&pattern, 8);
        tune.form(form);
        (1..=8).for_each(|bar| tune.said_bar(bar, true));
        (9..=16).for_each(|bar| tune.bar(bar));
        tune.bars(player(&pattern, &forms, 0))
    };
    let (plain, signpost) = (teach(1), teach(2));
    assert_eq!(signpost[..8], plain[..8]);
    assert_ne!(signpost[15], plain[15]);
}

/// The fill of these patterns would come every 4 bars.
#[test]
fn a_form_leaves_the_fill_of_the_pattern_out() {
    let (patterns, forms) = image::whole();
    for name in [
        "four-on-the-floor",
        "big-chorus",
        "punk-rock",
        "linear-funk",
        "cowbell-funk",
        "four-on-the-snare",
    ] {
        let pattern = image::find(&patterns, name);
        let breath = number(&forms, "breath");
        let bars = song(&pattern, Some(breath), 8, 8).bars(player(&pattern, &forms, 0));
        assert_eq!(bars[3], bars[1], "{name}");
        let plain = song(&pattern, Some(1), 8, 8).bars(player(&pattern, &forms, 0));
        assert_ne!(plain[3], plain[1], "{name}");
    }
}

/// Where the pattern has the drum already that a form changes to, the hi-hat takes the time.
#[test]
fn what_keeps_the_time_after_16_bars() {
    let (patterns, forms) = image::whole();
    for (name, form, before, after) in [
        ("straight-eighths", "signpost", HAT, RIDE),
        ("half-time", "signpost", RIDE, HAT),
        ("tom-groove", "signpost", 41, RIDE),
        ("cowbell-funk", "hold-the-one", 56, HAT),
        ("boogaloo", "trading", RIDE, HAT),
    ] {
        let pattern = image::find(&patterns, name);
        let tune = song(&pattern, Some(number(&forms, form)), 8, 18);
        let bars = tune.bars(player(&pattern, &forms, 0));
        let strokes = |bar: usize, key| bars[bar].iter().filter(|note| note.key == key).count();
        assert!(strokes(1, before) >= 4 && strokes(1, after) == 0, "{name}");
        assert!(
            strokes(17, after) >= 4 && strokes(17, before) == 0,
            "{name}"
        );
    }
}

/// Each form with each pattern in its meter, on several loops, with other patterns and forms at
/// some bar lines.
#[test]
fn beat_1_stays_and_an_open_hi_hat_closes() {
    let (patterns, forms) = image::whole();
    let fitting: Vec<&Pattern> = patterns
        .iter()
        .filter(|pattern| (pattern.beats, pattern.unit) == (4, 4))
        .collect();
    for (index, pattern) in fitting.iter().enumerate() {
        for (turn, form) in forms[1..].iter().enumerate() {
            // Each pattern meets each form on one loop, and each form meets each loop often.
            let length = [0, 5, 8, 12][(index + turn) % 4];
            let other = fitting[(index + 7) % fitting.len()];
            let mut tune = Tune::of(pattern, length);
            tune.form(form.number as u8);
            for bar in 1..=70 {
                match bar % 10 {
                    3 => tune.program(other.label.program as u8),
                    6 => tune.form(2 + (bar / 10 + index as i64) as u8 % 4),
                    9 => tune.program(pattern.label.program as u8),
                    _ => {}
                }
                tune.bar(bar);
            }
            let both = vec![(*pattern).clone(), other.clone()];
            let player = Player::new(both.clone(), forms.clone(), as_written(0)).unwrap();
            let (story, plain) = (tune.play(player), tune.play(image::without_forms(both)));
            let (bars, plain) = (tune.bars_of(&story), tune.bars_of(&plain));
            let case = format!(
                "{} with {} on a loop of {length}",
                pattern.label.name, form.name
            );
            assert_eq!(bars.len(), 70, "{case}");
            // A flam has two strokes in 25 ms.
            let strokes = image::messages(&story).filter(|(_, message)| message[0] == 0x99);
            let mut last = BTreeMap::new();
            for (at, message) in strokes {
                let before = last.insert(message[1], at);
                let is_once = before.is_none_or(|before| at - before > 20_000_000);
                assert!(is_once, "{} plays twice at {at} in {case}", message[1]);
            }
            let mut open = None;
            let kick_on_1 =
                |notes: &[Note]| notes.iter().any(|note| (note.step, note.key) == (0, KICK));
            for (bar, (notes, plain)) in (0..).zip(bars.iter().zip(&plain)) {
                assert!(
                    kick_on_1(notes) || !kick_on_1(plain),
                    "no kick on beat 1 of bar {} of {case}",
                    bar + 1
                );
                for note in notes {
                    let at = 16 * bar + note.step;
                    if let (Some(since), HAT | PEDAL | OPEN) = (open, note.key) {
                        assert!(
                            at - since <= 4,
                            "open for {} in bar {} of {case}",
                            at - since,
                            bar + 1
                        );
                    }
                    match note.key {
                        OPEN => open = Some(at),
                        HAT | PEDAL => open = None,
                        _ => {}
                    }
                }
                let end = 16 * (bar + 1);
                assert!(
                    open.is_none_or(|since| end - since <= 4),
                    "open after bar {} of {case}",
                    bar + 1
                );
            }
        }
    }
}

/// Chance leaves ghost notes out and makes a note softer or louder. It moves nothing.
#[test]
fn what_chance_changes() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "sixteenth-funk");
    let tune = song(&pattern, None, 4, 160);
    let written = tune.bars(player(&pattern, &forms, 0));
    // The picks stay the same here, so that the bars can be compared.
    let mut dice = Dice::new(1);
    let chance = move |limit: usize| match limit {
        2 => 0,
        _ => drums::Chance::below(&mut dice, limit),
    };
    let player = Player::new(vec![pattern], forms, Box::new(chance)).unwrap();
    let played = tune.bars(player);
    let (mut ghosts, mut there, mut loudest) = (0, 0, BTreeMap::new());
    for (written, played) in written.iter().zip(&played) {
        let mut played: BTreeMap<_, _> = played
            .iter()
            .map(|note| ((note.step, note.key), note.velocity))
            .collect();
        for note in written {
            let now = played.remove(&(note.step, note.key));
            if note.key == SNARE && note.velocity <= 42 {
                ghosts += 1;
                there += usize::from(now.is_some());
            }
            let Some(now) = now else {
                assert!(note.key == SNARE && note.velocity <= 42, "{note:?} is gone");
                continue;
            };
            let most: &mut u8 = loudest.entry(note.key).or_default();
            *most = (*most).max(now.abs_diff(note.velocity));
        }
        assert!(played.is_empty(), "{played:?} came out of nowhere");
    }
    let share = f64::from(there as u32) / f64::from(ghosts as u32);
    assert!(
        (0.75..0.88).contains(&share),
        "{share} of {ghosts} ghost notes"
    );
    assert_eq!((loudest[&HAT], loudest[&KICK], loudest[&SNARE]), (6, 4, 4));
}

/// The log says which form plays, once for each change.
#[test]
fn the_log_names_the_form() {
    let (patterns, forms) = image::whole();
    let mut tune = song(&image::find(&patterns, "straight-eighths"), None, 0, 3);
    tune.form(5);
    tune.bar(4);
    tune.program(8); // rock-in-three
    tune.bar(5);
    let story = tune.play(Player::new(patterns, forms, as_written(0)).unwrap());
    let form = |line: &str| line.split_once(" form=").map(|(_, form)| form.to_owned());
    let named: Vec<String> = story.lines().filter_map(form).collect();
    assert_eq!(named, ["signpost", "breath", "plain"]);
}

/// The lines that the forms of the image don't have: another pattern, a part in one bar of
/// four, one on top, and no ghost notes.
#[test]
fn the_other_changes() {
    let texts = [
        (
            "rock/101-one",
            "tempo 120\nbars 1 2 3 4\nkick 8...\nsnare .28.\n",
        ),
        ("rock/102-two", "tempo 120\nbar 1\nclap 8.8.\n"),
    ];
    let patterns = image::library(&texts.map(|(name, text)| (name, text.to_owned())));
    let form = |text: &str| {
        let form = grid::form::Form::read(text).unwrap();
        vec![Named {
            number: 2,
            name: "own".into(),
            form,
        }]
    };
    for (text, bars, want) in [
        ("each 4 bars: change pattern to two", 5..=5, "0:39 8:39"),
        ("each 4 bars: change ghosts to none", 5..=5, "0:36 8:38"),
        (
            "each 4 bars: change add push\npart push\nkick 9..9",
            5..=5,
            "0:36 4:38 8:38 12:36",
        ),
        (
            "each 4 bars: change bar 2 of 4 to hole\npart hole from beat 3",
            5..=6,
            "0:36 4:38 8:38 | 0:36 4:38",
        ),
        ("each 4 bars: change time to ride", 5..=5, "0:36 4:38 8:38"),
        (
            "each 2 bars: play a and b\npart a only kick\npart b from beat 4\nrim ...9",
            2..=2,
            "4:38 8:38 12:37",
        ),
    ] {
        let mut tune = Tune::of(&patterns[0], 0);
        tune.form(2);
        (1..=6).for_each(|bar| tune.bar(bar));
        let player = Player::new(patterns.clone(), form(text), as_written(0)).unwrap();
        let played = tune.bars(player);
        let show = |bar: i64| {
            let notes = played[bar as usize - 1].iter();
            let notes = notes.map(|note| format!("{}:{}", note.step, note.key));
            notes.collect::<Vec<_>>().join(" ")
        };
        let shown: Vec<String> = bars.map(show).collect();
        assert_eq!(shown.join(" | "), want, "{text}");
    }
}

/// A part has the swing and the late drums of the pattern.
#[test]
fn a_part_has_the_time_of_the_pattern() {
    let pattern = "tempo 125\nswing 8 60\nlate snare 10\nbar 1\nkick 8...\n";
    let patterns = image::library(&[("rock/101-one", pattern.to_owned())]);
    let form = grid::form::Form::read("each 2 bars: play a\npart a\nsnare .... 99..").unwrap();
    let forms = vec![Named {
        number: 2,
        name: "own".into(),
        form,
    }];
    let mut tune = Tune::of(&patterns[0], 0);
    tune.form(2);
    (1..=2).for_each(|bar| tune.bar(bar));
    let story = tune.play(Player::new(patterns, forms, as_written(0)).unwrap());
    let snares = image::messages(&story).filter(|(_, message)| message[..2] == [0x99, SNARE]);
    let times: Vec<i64> = snares
        .map(|(at, _)| (at - tune.bar_time() + 500_000) / 1_000_000)
        .collect();
    // Beat 3 is at 960 ms. An eighth is 240 ms, and swings to 288 ms.
    assert_eq!(times, [970, 1258], "{}", quoted(&story));
}
