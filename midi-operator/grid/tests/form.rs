//! What a form says about each bar of a song.

use std::collections::BTreeSet;
use std::fs;
use std::path::Path;

use grid::form::{
    Chance, Change, Dice, Form, Picks, Place, Then, Turn, describe, letters, load, show_command,
};

const TWO_FILLS: &str = "
# Two fills take turns.
default for soul, gospel
each 4 bars:  play lift, 1st of 2
each 8 bars:  play fill-a, fill-b in turn, from either
each 16 bars: change time to ride
each 32 bars: play big, then crash 9, then hard
strength 6
ghosts 80%

part lift from beat 4
snare .... .... .... 7.57
part fill-a
part fill-b
part big from beat 2.5 only snare, kick
snare .... ..7. 7777 7777
";

fn form(text: &str) -> Form {
    Form::read(text).unwrap()
}

/// The names of the parts in each of some bars, or a dash for the partner's turn.
fn turns(form: &Form, length: i64, bars: i64, chance: usize) -> Vec<(i64, String)> {
    let mut picks = Picks::new(form);
    let mut chance = move |limit: usize| chance % limit;
    (1..=bars)
        .filter_map(|bar| {
            let at = Place { bar, length };
            picks.draw(form, at, &mut chance);
            match form.turn(at, &picks) {
                Turn::Groove => None,
                Turn::Left => Some((bar, "-".into())),
                Turn::Plays(parts) => {
                    let names: Vec<&str> = parts
                        .iter()
                        .map(|&part| &form.parts[part].name[..])
                        .collect();
                    Some((bar, names.join("+")))
                }
            }
        })
        .collect()
}

fn named(turns: &[(i64, &str)]) -> Vec<(i64, String)> {
    turns
        .iter()
        .map(|(bar, name)| (*bar, (*name).to_owned()))
        .collect()
}

#[test]
fn what_a_text_says() {
    let form = form(TWO_FILLS);
    assert_eq!(form.default_for, ["soul", "gospel"]);
    assert_eq!(form.meter, Some((4, 4)));
    assert_eq!((form.strength, form.ghosts), (6, 80));
    let parts: Vec<_> = form
        .parts
        .iter()
        .map(|part| {
            (
                &part.name[..],
                part.from,
                part.only.join(" "),
                part.lines.len(),
            )
        })
        .collect();
    assert_eq!(
        parts,
        [
            ("lift", 1440, String::new(), 1),
            ("fill-a", 0, String::new(), 0),
            ("fill-b", 0, String::new(), 0),
            ("big", 720, "snare kick".into(), 1),
        ]
    );
}

#[test]
fn a_form_without_circles_fits_every_meter() {
    let plain = form("# The pattern, and nothing else.\n");
    assert_eq!((plain.meter, plain.is_plain()), (None, true));
}

/// The table of plan 07, and the bars that the script of the plan found for other loops.
#[test]
fn where_a_circle_ends() {
    for (length, circle, want) in [
        (1, 4, vec![4, 8, 12, 16, 20, 24]),
        (2, 8, vec![8, 16, 24]),
        (4, 32, vec![32, 64]),
        (8, 4, vec![4, 8, 12, 16]),
        (8, 16, vec![16, 32]),
        (12, 4, vec![4, 8, 12, 16]),
        (12, 8, vec![12, 24, 36, 48]),
        (12, 16, vec![24, 48]),
        (12, 32, vec![48, 96]),
        (5, 4, vec![5, 10, 15, 20]),
        (5, 8, vec![10, 20, 30, 40]),
        (5, 16, vec![20, 40]),
        (5, 32, vec![40, 80]),
        (10, 4, vec![6, 10, 16, 20]),
        (10, 8, vec![10, 20, 30, 40]),
        (10, 16, vec![20, 40]),
        (10, 32, vec![40, 80]),
        (20, 8, vec![12, 20, 32, 40]),
    ] {
        let last = *want.last().unwrap();
        let ends: Vec<i64> = (1..=last)
            .filter(|&bar| Place { bar, length }.ends(circle))
            .collect();
        assert_eq!(ends, want, "{circle} bars on a loop of {length}");
    }
}

#[test]
fn a_longer_circle_ends_the_shorter_ones_and_ends_with_the_loop() {
    for length in 1..=32 {
        for bar in 1..=128 * length {
            let at = Place { bar, length };
            for circle in [2, 4, 8, 16, 32] {
                assert!(
                    !at.ends(2 * circle) || at.ends(circle),
                    "{circle} bars in bar {bar} on a loop of {length}"
                );
            }
        }
        // The round in the clock's message goes back to 0 here.
        assert!(
            (Place {
                bar: 128 * length,
                length
            })
            .ends(64)
        );
    }
}

#[test]
fn the_longest_circle_counts_and_the_others_take_turns() {
    let form = form(TWO_FILLS);
    for (chance, [first, second]) in [(0, ["fill-a", "fill-b"]), (1, ["fill-b", "fill-a"])] {
        let want = named(&[
            (4, "lift"),
            (8, first),
            (12, "-"),
            (16, second),
            (20, "lift"),
            (24, first),
            (28, "-"),
            (32, "big"),
            (36, "lift"),
            (40, first),
        ]);
        assert_eq!(turns(&form, 8, 40, chance), want);
    }
    let on_twelve = named(&[
        (4, "lift"),
        (8, "-"),
        (12, "fill-a"),
        (16, "lift"),
        (20, "-"),
        (24, "fill-b"),
        (28, "lift"),
        (32, "-"),
        (36, "fill-a"),
        (40, "lift"),
        (44, "-"),
        (48, "big"),
    ]);
    assert_eq!(turns(&form, 12, 48, 0), on_twelve);
}

#[test]
fn a_change_goes_on_until_its_circle_ends_again() {
    let changed = |form: &Form, length, bars| -> Vec<i64> {
        (1..=bars)
            .filter(|&bar| form.changes(Place { bar, length }).count() > 0)
            .collect()
    };
    let with_longer = form(TWO_FILLS);
    assert_eq!(
        changed(&with_longer, 8, 64),
        [17..=32, 49..=64].into_iter().flatten().collect::<Vec<_>>()
    );
    assert_eq!(changed(&with_longer, 12, 48), (25..=48).collect::<Vec<_>>());
    // Nothing is longer than the change here.
    let alone = form("each 4 bars: change time to ride, ghosts to none");
    assert_eq!(changed(&alone, 1, 16), [5, 6, 7, 8, 13, 14, 15, 16]);
}

#[test]
fn what_comes_after_a_turn() {
    let form = form(
        "each 8 bars: play a, then crash 7\neach 16 bars: play b, 1st of 2, change time to ride, then crash 8\n\
         each 64 bars: play c, then hard\npart a\npart b\npart c",
    );
    let after = |bar| form.then(Place { bar, length: 1 });
    let crash = |digit| Then {
        crash: Some(digit),
        hard: false,
    };
    for (bar, want) in [
        (7, Then::default()),
        (8, crash(7)),
        (16, crash(8)),
        (24, crash(7)),
        (32, Then::default()), // The partner played that one.
        (48, crash(8)),
        (
            64,
            Then {
                crash: None,
                hard: true,
            },
        ),
    ] {
        assert_eq!(after(bar), want, "after bar {bar}");
    }
}

/// A program that starts late, and the 128 rounds of the message.
#[test]
fn only_the_place_says_what_plays() {
    let form = form(TWO_FILLS);
    for length in 1..=32 {
        let whole = turns(&form, length, 128 * length, 0);
        let mut picks = Picks::new(&form);
        for (bar, name) in &whole {
            let at = Place { bar: *bar, length };
            picks.draw(&form, at, &mut |_| 0);
            let played = match form.turn(at, &picks) {
                Turn::Plays(parts) => form.parts[parts[0]].name.clone(),
                _ => "-".into(),
            };
            assert_eq!(&played, name, "bar {bar} of a loop of {length}");
        }
    }
}

/// A person recognizes a fill that comes back, so a pick stays until the circle is over.
#[test]
fn a_pick_stays_for_the_longest_circle() {
    let form = form(
        "each 4 bars: play one of a, b, c\neach 16 bars: play d\npart a\npart b\npart c\npart d",
    );
    let mut picks = Picks::new(&form);
    let mut dice = 0;
    let mut chance = |limit: usize| {
        dice += 1;
        dice % limit
    };
    let mut played = Vec::new();
    for bar in 1..=32 {
        let at = Place { bar, length: 4 };
        picks.draw(&form, at, &mut chance);
        if let Turn::Plays(parts) = form.turn(at, &picks) {
            played.push(&form.parts[parts[0]].name[..]);
        }
    }
    assert_eq!(played, ["b", "b", "b", "d", "c", "c", "c", "d"]);
}

#[test]
fn each_change_and_two_parts_at_once() {
    let form = form(
        "each 4 bars: play a and b\n\
         each 8 bars: change pattern to rock-fill, bar 2 of 4 to b, add a, ghosts to none\npart a\npart b from beat 3",
    );
    let changes: Vec<&Change> = form.changes(Place { bar: 9, length: 1 }).collect();
    assert_eq!(
        changes,
        [
            &Change::Pattern("rock-fill".into()),
            &Change::Bar {
                bar: 2,
                of: 4,
                part: 1
            },
            &Change::Add(0),
            &Change::NoGhosts,
        ]
    );
    assert_eq!(turns(&form, 1, 4, 0), named(&[(4, "a+b")]));
}

/// A partner fills after 8 bars. So the bar counts for the longer circle, and the turns of the
/// shorter one go on after it.
#[test]
fn a_turn_that_is_the_pattern() {
    let form = form(
        "each 4 bars: play run, 2nd of 2\neach 8 bars: play the pattern, then hard\n\
         each 32 bars: play big, then hard\npart run\npart big",
    );
    let want = named(&[
        (4, "-"),
        (8, "-"),
        (12, "run"),
        (16, "-"),
        (20, "-"),
        (24, "-"),
        (28, "run"),
        (32, "big"),
    ]);
    assert_eq!(turns(&form, 8, 32, 0), want);
    assert_eq!(letters(&form, 8), "...-...-...R...-...-...-...R...B");
    assert!(
        !form.then(Place { bar: 8, length: 8 }).hard,
        "nothing was played"
    );
}

#[test]
fn an_added_part_in_some_bars() {
    let form = form("each 8 bars: change add push in bars 1 2 3 of 4\npart push");
    assert_eq!(letters(&form, 4), "........ppp.ppp.");
    // The bars of a loop that isn't whole begin with the first ones of a pattern again.
    assert_eq!(letters(&form, 5), "..........pppp.pppp.");
}

/// A part can have other notes for some patterns. It begins in the same place there.
#[test]
fn a_part_for_some_patterns() {
    let form = form(
        "each 8 bars: play a, change pattern to shuffle\npart a from beat 3\nroot 8...\n\
         part a for punk-rock, waltz\nfifth 7...\npart a for disco",
    );
    let [part] = &form.parts[..] else {
        panic!("{:?}", form.parts);
    };
    for (pattern, lines) in [
        ("shuffle", &["root"][..]),
        ("punk-rock", &["fifth"]),
        ("waltz", &["fifth"]),
        ("disco", &[]),
    ] {
        let part = part.on(pattern);
        let names: Vec<&str> = part.lines.iter().map(|line| &line.name[..]).collect();
        assert_eq!((part.from, &names[..]), (960, lines), "{pattern}");
    }
    assert_eq!(form.all_parts().count(), 3);
    let named: Vec<(usize, &str)> = form.all_patterns().collect();
    assert_eq!(
        named,
        [(1, "shuffle"), (4, "punk-rock"), (4, "waltz"), (6, "disco")]
    );
}

#[test]
fn a_mistake_names_its_line_and_what_would_be_right() {
    for (text, want) in [
        (
            "each 8 bars: change add a in bars 1 5 of 4\npart a",
            "line 1: found \"in bars 1 5 of 4\", want bars of 2 or 4, such as in bars 1 2 3 of 4",
        ),
        (
            "each 8 bars: change add a in bars of 4\npart a",
            "line 1: found \"in bars of 4\", want bars of 2 or 4, such as in bars 1 2 3 of 4",
        ),
        (
            "tempo 3",
            "line 1: there's no setting named \"tempo\", want default for, meter, each, strength, ghosts, or part",
        ),
        (
            "default soul",
            "line 1: found \"default soul\", want one or more styles, such as: default for rock, soul",
        ),
        (
            "default for Soul",
            "line 1: the style is \"Soul\", want lowercase letters, digits, and hyphens",
        ),
        (
            "default for rock, rock",
            "line 1: the style \"rock\" is there twice",
        ),
        ("meter 4", "line 1: meter is \"4\", want one such as 3/4"),
        (
            "meter 3/64",
            "line 1: meter is \"3/64\", want one such as 3/4",
        ),
        ("strength 21", "line 1: strength is \"21\", want 0 to 20"),
        ("ghosts some", "line 1: ghosts is \"some\", want 0% to 100%"),
        (
            "each bar: play a",
            "line 1: found \"each bar\", want a circle such as: each 8 bars: play fill",
        ),
        (
            "each 8 bars play a",
            "line 1: found \"each 8 bars play a\", want a circle such as: each 8 bars: play fill",
        ),
        (
            "each 12 bars: play a",
            "line 1: the circle has \"12\" bars, want 2, 4, 8, 16, 32, or 64",
        ),
        (
            "each 8 bars:",
            "line 1: the circle has nothing to do, want play, change, or then",
        ),
        (
            "each 8 bars: crash 8",
            "line 1: found \"crash 8\", want play, change, or then",
        ),
        (
            "each 8 bars: play a\neach 8 bars: play a\npart a",
            "line 2: each 8 bars is there already, in line 1. Write all of it in one line",
        ),
        (
            "each 8 bars: play a, play a\npart a",
            "line 1: play is there twice",
        ),
        (
            "each 8 bars: play",
            "line 1: play has no part, want one such as: play fill",
        ),
        (
            "each 8 bars: play a, b\npart a\npart b",
            "line 1: play has 2 parts, want \"one of a, b\" or \"a, b in turn\"",
        ),
        (
            "each 8 bars: play one of a\npart a",
            "line 1: play one of has 1 part, want 2 or more",
        ),
        (
            "each 8 bars: play a in turn\npart a",
            "line 1: play in turn has 1 part, want 2 or more",
        ),
        (
            "each 8 bars: play one of a, b in turn\npart a\npart b",
            "line 1: play has both one of and in turn, want one of them",
        ),
        (
            "each 8 bars: play one of a, b, from either\npart a\npart b",
            "line 1: from either needs parts that play in turn",
        ),
        (
            "each 8 bars: play a, 3rd of 2\npart a",
            "line 1: found \"3rd of 2\", want a turn such as 1st of 2",
        ),
        (
            "each 8 bars: play a b\npart a",
            "line 1: the part is \"a b\", want the name of one",
        ),
        (
            "each 8 bars: play a\npart a\npart b",
            "line 3: no circle plays the part b. Name it in one, or take it out",
        ),
        (
            "each 8 bars: play a and b\npart a from beat 4\npart b from beat 2",
            "line 1: nobody would hear the part a, because b takes its place. Want parts for other beats or other drums",
        ),
        (
            "each 8 bars: play one of c, a and b\npart a only hat\npart b only snare, hat\npart c",
            "line 1: nobody would hear the part a, because b takes its place. Want parts for other beats or other drums",
        ),
        (
            "each 8 bars: play a\npart b",
            "line 1: there's no part named \"a\", want b",
        ),
        (
            "each 8 bars: play a",
            "line 1: there's no part named \"a\", and the form has none. Begin one with: part a",
        ),
        (
            "each 8 bars: change hat to ride",
            "line 1: found \"hat to ride\", want time to ride, pattern to a name, bar 2 of 4 to a part, add a part, or ghosts to none",
        ),
        (
            "each 8 bars: change bar 5 of 4 to a\npart a",
            "line 1: found \"bar 5 of 4\", want one bar of 2 or 4, such as bar 2 of 4",
        ),
        (
            "each 8 bars: change add a",
            "line 1: there's no part named \"a\", and the form has none. Begin one with: part a",
        ),
        (
            "each 8 bars: then crash 10",
            "line 1: found \"crash 10\", want crash 1 to crash 9, or hard",
        ),
        (
            "part",
            "line 1: the part has no name, want one such as: part lift from beat 4",
        ),
        ("part a\npart a", "line 2: the part \"a\" is there already"),
        (
            "part A",
            "line 1: the part is \"A\", want lowercase letters, digits, and hyphens",
        ),
        (
            "part a from 4",
            "line 1: found \"from 4\", want from beat 4, only snare, for a pattern, or nothing after the name",
        ),
        (
            "part a for rock",
            "line 1: the part \"a\" is there for some patterns only, want a part a for the others before it",
        ),
        (
            "part a\npart a for rock\npart a for waltz, rock",
            "line 3: the part \"a\" is there already for rock",
        ),
        (
            "part a\npart a for ,",
            "line 2: for has no pattern after it",
        ),
        (
            "part a\npart a for Rock",
            "line 2: the pattern is \"Rock\", want lowercase letters, digits, and hyphens",
        ),
        (
            "part a from beat 5",
            "line 1: the beat is \"5\", want 1 to 4, or a place between two such as 4.5",
        ),
        (
            "meter 3/4\npart a from beat 4",
            "line 2: the beat is \"4\", want 1 to 3, or a place between two such as 3.5",
        ),
        ("part a only", "line 1: only has no name after it"),
        ("part a\nsnare", "line 2: snare has no steps"),
        (
            "part a\nstrength 5",
            "line 2: strength has to come before the first part",
        ),
    ] {
        assert_eq!(Form::read(text).unwrap_err(), want, "{text}");
    }
}

#[test]
fn the_files_of_a_directory() {
    let directory = tempfile::tempdir().unwrap();
    let gone = directory.path().join("gone");
    let any = |_: &Form| Ok(());
    assert!(load("drums", &gone, &any).unwrap().is_empty());
    for (name, text) in [
        ("010-late.txt", "default for rock"),
        ("2-early.txt", ""),
        ("3-wrong.txt", "tempo 3"),
        ("128-high.txt", ""),
        ("plain.txt", ""),
        ("4-late.txt", "default for rock"),
    ] {
        fs::write(directory.path().join(name), text).unwrap();
    }
    let error = load("drums", directory.path(), &any).unwrap_err();
    let lines: Vec<&str> = error.lines().collect();
    for (line, want) in lines.iter().zip([
        "the drums can't use these forms in ",
        "128-high.txt: the number is 128, want 1 to 127",
        "3-wrong.txt: line 1: there's no setting named \"tempo\"",
        "4-late.txt: 010-late.txt already has the name \"late\", choose another",
        "4-late.txt: 010-late.txt already is the default for rock, choose another",
        "plain.txt: the file's name isn't <number>-<name>.txt",
    ]) {
        assert!(line.starts_with(want), "{error}");
    }
    assert_eq!(lines.len(), 6);
    for name in ["3-wrong.txt", "128-high.txt", "plain.txt", "4-late.txt"] {
        fs::remove_file(directory.path().join(name)).unwrap();
    }
    let forms = load("drums", directory.path(), &any).unwrap();
    let named: Vec<_> = forms
        .iter()
        .map(|form| (form.number, &form.name[..]))
        .collect();
    assert_eq!(named, [(2, "early"), (10, "late")]);
}

/// The drums and the bass shall not choose the same things, and neither shall two evenings.
#[test]
fn the_dice_of_two_programs_differ() {
    let throw = |mut dice: Dice| (0..20).map(|_| dice.below(6)).collect::<Vec<_>>();
    assert_eq!(throw(Dice::new(7)), throw(Dice::new(7)));
    assert_ne!(
        throw(Dice::from_the_system()),
        throw(Dice::from_the_system())
    );
    let sides: BTreeSet<usize> = throw(Dice::new(0)).into_iter().collect();
    assert_eq!(sides, (0..6).collect());
}

#[test]
fn a_song_that_starts_again_chooses_anew() {
    let form = form("each 2 bars: play one of a, b\npart a\npart b");
    let (mut picks, at) = (Picks::new(&form), Place { bar: 2, length: 1 });
    picks.draw(&form, at, &mut |_| 0);
    picks.draw(&form, at, &mut |_| 1);
    assert_eq!(form.turn(at, &picks), Turn::Plays(&[0]));
    picks.forget();
    picks.draw(&form, at, &mut |_| 1);
    assert_eq!(form.turn(at, &picks), Turn::Plays(&[1]));
}

/// The program checks the names in them, and says the line of a wrong one.
#[test]
fn the_changes_with_their_lines() {
    let form = form("each 8 bars: change pattern to two\n\neach 4 bars: change time to ride");
    let mut all: Vec<_> = form.all_changes().collect();
    all.sort_by_key(|(line, _)| *line);
    let pattern = Change::Pattern("two".into());
    assert_eq!(all, [(1, &pattern), (3, &Change::Time("ride".into()))]);
}

const TRADING: &str = "
default for soul, blues
each 4 bars:  play lift, 1st of 2, then hard
each 8 bars:  play a, b in turn
each 16 bars: change time to ride, then crash 7
each 32 bars: play big and lift
part lift from beat 4
part a
part b
part big";

/// Two forms in a directory, which the commands read.
fn two_forms() -> tempfile::TempDir {
    let directory = tempfile::tempdir().unwrap();
    for (name, text) in [("001-plain.txt", ""), ("4-trading.txt", TRADING)] {
        fs::write(directory.path().join(name), text).unwrap();
    }
    directory
}

fn show(directory: &Path, arguments: &str) -> Result<String, String> {
    let arguments: Vec<String> = arguments.split(' ').map(str::to_owned).collect();
    show_command("drums", directory, &|_| Ok(()), &arguments)
}

#[test]
fn the_list_of_the_forms() {
    let forms = load("drums", two_forms().path(), &|_| Ok(())).unwrap();
    let want = r#"forms:
  - { name: "plain", number: 1 }
  - { name: "trading", number: 4, beats: 4, unit: 4, defaultFor: ["soul", "blues"] }
"#;
    assert_eq!(describe(&forms), want);
    assert_eq!(describe(&[]), "");
}

/// The letter of a play is the first one of its part, unless a shorter circle has that one.
#[test]
fn the_picture_of_a_form() {
    let directory = two_forms();
    let want = "trading on a loop of 4 bars, 32 bars until it begins again

   1  ...L ...A
   9  ...- ...A
  17  rrrL rrrA
  25  rrr- rrrB

  .  the pattern
  L  each 4 bars: play lift, 1st of 2, then hard
  A  each 8 bars: play a, b in turn
  r  after each 16 bars: change time to ride, then crash 7
  B  each 32 bars: play big and lift
  -  a turn for somebody else
";
    assert_eq!(show(directory.path(), "trading --loop 4").unwrap(), want);
    let own = directory.path().join("4-trading.txt").display().to_string();
    let of_a_file = show(directory.path(), &own).unwrap();
    assert!(
        of_a_file.contains(" without a loop, 32 bars until"),
        "{of_a_file}"
    );
    assert!(of_a_file.contains("   1  ...L ...A\n"), "{of_a_file}");
    let plain = show(directory.path(), "plain").unwrap();
    assert_eq!(
        plain,
        "plain without a loop: the pattern, and nothing else\n"
    );
}

#[test]
fn the_picture_of_a_loop_that_a_circle_does_not_divide() {
    let form = form(TRADING);
    let want = ".....L.....A.....-.....ArrrrrLrrrrrArrrrr-rrrrrB";
    assert_eq!(letters(&form, 6), want);
}

#[test]
fn a_picture_of_what_is_not_there() {
    let directory = two_forms();
    let gone = directory.path().join("gone");
    for (from, arguments, want) in [
        (
            directory.path(),
            "polka",
            "there's no form named \"polka\", want plain or trading",
        ),
        (
            directory.path(),
            "gone.txt",
            "reading the form gone.txt: no such file or directory",
        ),
        (
            directory.path(),
            "plain --loop 0",
            "--loop is \"0\", want 1 to 32 bars",
        ),
        (
            directory.path(),
            "plain 8",
            "the arguments after show are [\"plain\" \"8\"], want",
        ),
        (&gone, "plain", "there's no form named \"plain\", "),
    ] {
        let error = show(from, arguments).unwrap_err();
        assert!(error.starts_with(want), "{error}");
    }
}

/// An editor can write a mark before the text. The form knows the line of each style.
#[test]
fn a_mark_at_the_beginning_and_the_lines_of_the_styles() {
    let form = form("\u{feff}default for soul\n\ndefault for blues, jazz");
    let styles: Vec<_> = form.all_defaults().collect();
    assert_eq!(styles, [(1, "soul"), (3, "blues"), (3, "jazz")]);
}

/// Only `from either` leaves the first one to chance. A turn of somebody else's doesn't count.
#[test]
fn parts_in_turn_begin_with_the_first_one() {
    let parts = "each 16 bars: play c\npart a\npart b\npart c";
    let alone = form(&format!("each 2 bars: play a, b in turn\n{parts}"));
    let want = named(&[(2, "a"), (4, "b"), (6, "a"), (8, "b")]);
    assert_eq!(turns(&alone, 1, 8, 1), want);
    let shared = form(&format!(
        "each 2 bars: play a, b in turn, 1st of 2\n{parts}"
    ));
    let mine: Vec<_> = turns(&shared, 1, 8, 1);
    let mine: Vec<_> = mine.iter().filter(|(_, part)| part != "-").collect();
    assert_eq!(mine, [&(2, "a".to_owned()), &(6, "b".to_owned())]);
}

/// The clock counts its bars from 1 again after 128 rounds.
#[test]
fn a_song_of_more_than_128_rounds_chooses_anew() {
    let form = form("each 2 bars: play one of a, b\npart a\npart b");
    let mut picks = Picks::new(&form);
    picks.draw(&form, Place { bar: 1, length: 1 }, &mut |_| 0);
    picks.draw(&form, Place { bar: 1, length: 1 }, &mut |_| 1);
    let at = Place { bar: 2, length: 1 };
    picks.draw(&form, at, &mut |_| 0);
    assert_eq!(form.turn(at, &picks), Turn::Plays(&[1]));
}
