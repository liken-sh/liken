//! What the bass plays with a form.

mod image;

use std::fmt::Write;

use bass::{Ears, Named, Pattern, Player};
use clock::MILLISECOND;
use clock::room::Room;
use grid::form::letters;
use image::{CHORDS, Note, Tune, number, player, player_with};

/// The bars 1 to a number, on a loop with some chords.
fn song(pattern: &Pattern, form: Option<u8>, chords: &[&'static str], bars: i64) -> Tune {
    let mut tune = Tune::of(pattern, chords);
    form.into_iter().for_each(|form| tune.form(form));
    (1..=bars).for_each(|bar| tune.bar(bar));
    tune
}

fn play(tune: &Tune, player: Player) -> Vec<Vec<Note>> {
    tune.bars_of(&Room::play(tune.script(), player, 2))
}

/// The chords of the prototype's songs, by the names that the file has.
fn chords(names: &str) -> Vec<&'static str> {
    let all = [
        "G", "D", "Em", "C", "Em7", "A7", "F", "Dm7", "Gm7", "C7", "Am7", "Bb",
    ];
    let one = |name| *all.iter().find(|each| **each == name).unwrap();
    names.split(' ').map(one).collect()
}

#[test]
fn the_forms_play_what_the_prototype_played() {
    let (patterns, forms) = image::whole();
    let text = include_str!("../testdata/prototype.txt");
    let cases: Vec<&str> = text.split("@ ").skip(1).collect();
    assert_eq!(cases.len(), 10);
    for case in cases {
        let mut lines = case.lines();
        let (name, loop_of) = (lines.next().unwrap(), lines.next().unwrap());
        let [form, file, pick] = name.split(' ').collect::<Vec<_>>()[..] else {
            panic!("the case {name}");
        };
        let pattern = image::find(&patterns, file.split_once('-').unwrap().1);
        let tune = song(&pattern, Some(number(&forms, form)), &chords(loop_of), 49);
        let bars = play(&tune, player(&pattern, pick.parse().unwrap()));
        for (played, line) in bars.iter().zip(lines) {
            let mut now = String::new();
            for note in played {
                let digit = note.velocity / 14;
                write!(now, " {}:{}:{digit}:{}", note.step, note.key, note.length).unwrap();
            }
            let (bar, want) = line.trim_start_matches("+ ").split_once(' ').unwrap();
            assert_eq!(now.trim_start(), want, "bar {bar} of {name} on {loop_of}");
        }
    }
}

/// One line for each form and loop, as for the drums. In each bar, one of both has the turn, or
/// both play something of their own.
#[test]
fn the_picture_of_each_form_on_each_loop() {
    let (_, forms) = image::whole();
    let mut now = String::new();
    for Named { name, form, .. } in forms.iter().filter(|each| !each.form.is_plain()) {
        for length in 1..=32 {
            writeln!(now, "{name} {length} {}", letters(form, length)).unwrap();
        }
    }
    assert_eq!(now, include_str!("../testdata/forms.txt"));
}

#[test]
fn a_style_has_its_form() {
    let (patterns, forms) = image::whole();
    for (name, form) in [
        ("straight-eighths", "signpost"),
        ("sixteenth-funk", "hold-the-one"),
        ("laid-back-soul", "trading"),
    ] {
        let pattern = image::find(&patterns, name);
        let bars = |form| {
            let tune = song(&pattern, form, &CHORDS[..8], 34);
            play(&tune, player(&pattern, 0))
        };
        assert_eq!(bars(None), bars(Some(number(&forms, form))), "{name}");
        assert_ne!(bars(None), bars(Some(1)), "{name}");
    }
}

/// Parts that begin in the middle of a bar, that take the place of a held note, and a form that
/// changes at each fifth bar. `bars_of` fails for two notes at once, and for an All Notes Off in
/// a note.
#[test]
fn one_note_at_a_time_for_each_pattern_and_form() {
    let (patterns, _) = image::whole();
    for pattern in &patterns {
        for length in [0, 1, 5, 12] {
            let mut tune = Tune::of(pattern, &CHORDS[..length]);
            for bar in 1..=70 {
                if bar % 5 == 0 {
                    tune.form((bar / 5 % 6) as u8);
                }
                if length == 0 {
                    tune.hand(
                        &[59 + bar as u8 % 5, 64, 67],
                        (bar % 4 * 30 - 40) * MILLISECOND,
                    );
                }
                tune.bar(bar);
            }
            let ears = Ears {
                keyboard: length == 0,
                ..Ears::NONE
            };
            let bars = play(&tune, player_with(pattern, ears, 1));
            assert!(bars.iter().skip(2).all(|bar| !bar.is_empty()));
        }
    }
}

/// After the last note of each bar comes All Notes Off, also when that note is from a part. So a
/// form sends as many as the pattern alone.
#[test]
fn a_sweep_in_each_bar() {
    let (patterns, _) = image::whole();
    for pattern in patterns
        .iter()
        .filter(|each| (each.beats, each.unit) == (4, 4))
    {
        for form in 1..=5 {
            let tune = song(pattern, Some(form), &CHORDS[..4], 33);
            let story = Room::play(tune.script(), player(pattern, 0), 2);
            let sweeps = image::messages(&story).filter(|(_, message)| message[0] == 0xB1);
            let name = &pattern.label.name;
            // A last one comes at the end.
            assert!(
                (33..=34).contains(&sweeps.count()),
                "{name} with the form {form}"
            );
        }
    }
}

/// The steps and the keys of a bar, from 1.
fn keys(bars: &[Vec<Note>], bar: usize) -> Vec<(i64, u8)> {
    let notes = bars[bar - 1].iter();
    notes.map(|note| (note.step, note.key)).collect()
}

/// The kick of these two is straight, so nobody pushes into beat 3. Punk rock lives on its eighths,
/// and they go on in its turns.
#[test]
fn signpost_on_a_straight_kick() {
    let (patterns, forms) = image::whole();
    for (name, pushes, eighths) in [
        ("straight-eighths", true, false),
        ("four-on-the-floor", false, false),
        ("punk-rock", false, true),
    ] {
        let pattern = image::find(&patterns, name);
        let tune = song(&pattern, Some(number(&forms, "signpost")), &CHORDS[..8], 32);
        let bars = play(&tune, player(&pattern, 0));
        let in_bars =
            |bars: &[Vec<Note>], step| bars.iter().flatten().any(|note| note.step == step);
        assert_eq!(in_bars(&bars[16..], 7), pushes, "{name}");
        assert!(in_bars(&bars[16..], 15), "{name}");
        let has_eighths =
            |bar: &Vec<Note>| (0..8).all(|eighth| bar.iter().any(|note| note.step == 2 * eighth));
        assert_eq!(bars.iter().all(has_eighths), eighths, "{name}");
    }
}

/// The chords are F, Dm7, Gm7 and C7, C7, and then F again.
#[test]
fn a_push_has_the_next_chord() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let tune = song(&pattern, Some(number(&forms, "signpost")), &CHORDS[..4], 32);
    let bars = play(&tune, player(&pattern, 0));
    for (bar, step, key) in [
        (17, 7, 29),
        (19, 7, 36),
        (17, 15, 38),
        (18, 7, 38),
        (18, 15, 31),
        (19, 15, 36),
    ] {
        assert!(
            keys(&bars, bar).contains(&(step, key)),
            "bar {bar}: {:?}",
            bars[bar - 1]
        );
    }
    // Nobody knows the next chord of a hand, so the push has the one of now.
    let mut tune = Tune::of(&pattern, &[]);
    tune.form(number(&forms, "signpost"));
    for bar in 1..=18 {
        let keys = [[60, 64, 67], [60, 65, 69]][bar as usize % 2];
        tune.hand(&keys, -40 * MILLISECOND);
        tune.bar(bar);
    }
    let ears = Ears {
        keyboard: true,
        ..Ears::NONE
    };
    let bars = play(&tune, player_with(&pattern, ears, 0));
    assert!(keys(&bars, 17).contains(&(15, 29)), "{:?}", bars[16]);
}

/// An approach and the push after it go to the same chord.
#[test]
fn an_approach_before_a_push() {
    let pattern = "tempo 120\nbar 1\nroot 8... .... .... ....\napproach .... .... .... 7...\nnext-root .... .... .... ...7";
    let (patterns, forms) = load("", pattern).unwrap();
    let tune = song(&patterns[0], None, &["C", "F#"], 2);
    let player = Player::new(patterns, forms, Ears::NONE, image::as_written(0)).unwrap();
    assert_eq!(keys(&play(&tune, player), 1), [(0, 36), (12, 29), (15, 30)]);
}

/// A part that is on its fifth or its third when a chord begins in the middle of a bar plays the
/// root, so that the change is heard. The pattern alone stays as it's written.
#[test]
fn a_chord_in_the_middle_of_a_part() {
    let (patterns, forms) = image::whole();
    for (form, name, chord, want) in [
        // The fifth of the walk is on beat 3.
        (
            "breath",
            "straight-eighths",
            "Gm7 C7",
            [(0, 31), (8, 36), (12, 28)],
        ),
        (
            "breath",
            "straight-eighths",
            "C C7",
            [(0, 36), (8, 43), (12, 28)],
        ),
        (
            "breath",
            "straight-eighths",
            "C",
            [(0, 36), (8, 43), (12, 28)],
        ),
    ] {
        let pattern = image::find(&patterns, name);
        let chords = ["F", "F", "F", chord];
        let tune = song(&pattern, Some(number(&forms, form)), &chords, 5);
        let bars = play(&tune, player(&pattern, 0));
        assert_eq!(keys(&bars, 4), want, "{form} on {chord}");
    }
    let pattern = image::find(&patterns, "straight-eighths");
    let chords = ["F", "F", "F", "F", "F", "F", "F", "Gm7 C7"];
    let tune = song(&pattern, Some(number(&forms, "signpost")), &chords, 32);
    let bars = play(&tune, player(&pattern, 0));
    // The climb has the root, the third, and the fifth twice. The first fifth is the root of C7 now.
    assert_eq!(
        keys(&bars, 32),
        [
            (0, 31),
            (2, 31),
            (4, 34),
            (6, 34),
            (8, 36),
            (10, 43),
            (12, 28),
            (14, 28)
        ]
    );
}

/// A hand that comes late corrects the first note of a part as any other.
#[test]
fn a_late_hand_under_a_part() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "laid-back-soul");
    let mut tune = Tune::of(&pattern, &[]);
    tune.form(number(&forms, "breath"));
    for bar in 1..=8 {
        // C, and F from bar 4 on, which comes 35 ms late.
        let (keys, late): (&[u8], _) = if bar < 4 {
            (&[60, 64, 67], -40)
        } else {
            (&[60, 65, 69], 35)
        };
        tune.hand(keys, late * MILLISECOND);
        tune.bar(bar);
    }
    let ears = Ears {
        keyboard: true,
        ..Ears::NONE
    };
    let bars = play(&tune, player_with(&pattern, ears, 0));
    // The C sounds first, and the F takes its place. Without a loop, nobody knows what the last
    // note leads to, so it's the fifth.
    assert_eq!(keys(&bars, 4), [(0, 36), (0, 29), (8, 36), (12, 36)]);
    assert_eq!(keys(&bars, 8), [(0, 29), (12, 36)]);
}

/// Reads an image with one form, which has the number 9, and one pattern.
fn load(form: &str, pattern: &str) -> Result<(Vec<Pattern>, Vec<Named>), String> {
    let root = tempfile::tempdir().unwrap();
    for (path, text) in [
        ("forms/009-own.txt", form),
        ("patterns/rock/001-groove.txt", pattern),
    ] {
        let path = root.path().join(path);
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(path, text).unwrap();
    }
    bass::load(root.path())
}

/// A note of the pattern ends where a part begins, and an added note one tick before the next note
/// of the pattern, as any note does.
#[test]
fn notes_that_a_part_cuts() {
    for (form, pattern, want) in [
        (
            "each 2 bars: play run\npart run from beat 3\nroot .... .... ..8. ....",
            "root 8--- ---- ---- ----",
            [(0, 47), (60, 65)],
        ),
        (
            "each 2 bars: change add run\npart run\nroot .... 8--- ---- ----",
            "root 8... .... 8... ....",
            [(0, 5), (24, 47)],
        ),
    ] {
        let (patterns, forms) = load(form, &format!("tempo 120\nbar 1\n{pattern}")).unwrap();
        let tune = song(&patterns[0], Some(9), &["C"], 4);
        let player = Player::new(patterns, forms, Ears::NONE, image::as_written(0)).unwrap();
        let story = Room::play(tune.script(), player, 2);
        // Bar 4 has both, the turn and the change.
        let notes: Vec<(u8, i64)> = image::messages(&story)
            .filter(|(at, message)| *at >= 3 * tune.bar_time() && message[0] != 0xB1)
            .map(|(at, message)| (message[0], (at - 3 * tune.bar_time()) / tune.interval))
            .collect();
        let want = want
            .map(|(begin, end)| [(0x91, begin), (0x81, end)])
            .concat();
        assert_eq!(notes[..4], want, "{form}");
    }
}

/// The bar after 16 is hard, unless it's a plain one. The one after that is none of them.
#[test]
fn hard_is_only_the_next_bar() {
    let (patterns, forms) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let signpost = number(&forms, "signpost");
    for (between, want) in [(signpost, [126, 112]), (1, [112, 112])] {
        let mut tune = song(&pattern, Some(signpost), &CHORDS[..1], 16);
        tune.form(between);
        tune.bar(17);
        tune.form(signpost);
        tune.bar(18);
        let bars = play(&tune, player(&pattern, 0));
        assert_eq!([16, 17].map(|bar: usize| bars[bar][0].velocity), want);
    }
}

#[test]
fn a_number_without_a_form_changes_nothing() {
    let (patterns, _) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let bars = |more: &[u8]| {
        let mut tune = Tune::of(&pattern, &CHORDS[..8]);
        tune.form(5);
        more.iter().for_each(|number| tune.form(*number));
        (1..=9).for_each(|bar| tune.bar(bar));
        play(&tune, player(&pattern, 0))
    };
    assert_eq!(bars(&[99]), bars(&[]));
    assert_ne!(bars(&[0]), bars(&[]));
}

/// A part swings as the pattern does that it plays with. A pattern that is written in triplets has
/// a swing without saying so.
#[test]
fn a_part_has_the_time_of_the_pattern() {
    for (pattern, want) in [
        ("tempo 120\nbar 1\nroot 8... ....", 12),
        ("tempo 120\nswing 8 62\nbar 1\nroot 8... ....", 15),
        ("tempo 120\nbar 1\nroot 8.. ..7 ... ...", 16),
        ("tempo 120\nswing 8 50\nbar 1\nroot 8.. ..7 ... ...", 12),
    ] {
        let form = "each 2 bars: play run\npart run\nroot 8... .... 8.7. ....";
        let (patterns, forms) = load(form, pattern).unwrap();
        let tune = song(&patterns[0], Some(9), &["C"], 2);
        let player = Player::new(patterns, forms, Ears::NONE, image::as_written(0)).unwrap();
        let story = Room::play(tune.script(), player, 2);
        let begins = image::messages(&story).filter(|(_, message)| message[0] == 0x91);
        // The third note of bar 2, in clock ticks after beat 3.
        let (at, _) = begins.last().unwrap();
        let ticks = (at - tune.bar_time()) as f64 / tune.interval as f64 - 48.0;
        assert!(
            (ticks - f64::from(want)).abs() < 0.5,
            "{pattern}: {ticks} ticks"
        );
    }
}

/// The round in the clock's message goes back to 0 after 128.
#[test]
fn a_form_over_the_end_of_the_rounds() {
    let (patterns, _) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let bars = |first: i64| {
        let mut tune = Tune::of(&pattern, &CHORDS[..1]);
        (first..first + 8).for_each(|bar| tune.bar(bar));
        play(&tune, player(&pattern, 0))
    };
    assert_eq!(bars(125), bars(253));
}

#[test]
fn a_form_rests_while_somebody_teaches() {
    let (patterns, _) = image::whole();
    let pattern = image::find(&patterns, "straight-eighths");
    let mut tune = Tune::of(&pattern, &CHORDS[..4]);
    (1..=8).for_each(|bar| tune.said_bar(bar, true));
    let bars = play(&tune, player(&pattern, 0));
    assert!(bars.iter().all(Vec::is_empty));
}

#[test]
fn a_file_that_the_bass_cannot_use() {
    let pattern = "tempo 100\nbars 1 2\nroot 8--- .... 8... ....\n";
    for (form, pattern, want) in [
        (
            "each 8 bars: change time to ride",
            pattern,
            "line 1: a bass has no drum that keeps the time, want pattern to, bar 2 of 4 to, or add",
        ),
        (
            "each 8 bars: change ghosts to none",
            pattern,
            "line 1: a bass has no ghost notes, want pattern to",
        ),
        (
            "ghosts 50%",
            pattern,
            "a bass has no ghost notes, so leave the line ghosts out",
        ),
        (
            "each 8 bars: play run, then crash 8\npart run\nroot 8...",
            pattern,
            "line 1: a bass has no crash, want then hard",
        ),
        (
            "each 8 bars: play run\npart run only root\nroot 8...",
            pattern,
            "line 2: the part run: a bass plays one note at a time, so a part can't have only. Leave it out",
        ),
        (
            "each 8 bars: play run\npart run from beat 3\nroot 8... .... 8... ....",
            pattern,
            "line 3: root has a note before the part run begins, want dots there",
        ),
        (
            "each 8 bars: play run\npart run\nroot 8--- ....\nfifth .8.. ....",
            pattern,
            "line 2: the part run: fifth begins in bar 1 while root sounds, and a bass plays one note at a time",
        ),
        (
            "each 8 bars: play run\npart run\nsnare 8...",
            pattern,
            "line 3: there's no step or setting named \"snare\"",
        ),
        (
            "each 8 bars: play run\npart run\nroot 8...\npart run for groove, other",
            pattern,
            "the form own: line 4: there's no pattern named \"other\"",
        ),
        (
            "each 8 bars: play run\npart run\nroot 8...\npart run for groove\nsnare 8...",
            pattern,
            "line 5: there's no step or setting named \"snare\"",
        ),
        (
            "each 8 bars: change pattern to other",
            pattern,
            "the form own: line 1: there's no pattern named \"other\"",
        ),
        (
            "meter 3/4\neach 8 bars: change pattern to groove",
            pattern,
            "the form own: line 2: the pattern groove is in 4/4, want one in 3/4",
        ),
        (
            "default for polka\neach 8 bars: play run\npart run\nroot 8...",
            pattern,
            "the form own: no pattern has the style \"polka\", want rock",
        ),
        (
            "strength 3",
            "form other\ntempo 100\nbar 1\nroot 8...",
            "rock/groove: form is \"other\", want own",
        ),
        (
            "strength 3",
            "form\ntempo 100\nbar 1\nroot 8...",
            "line 1: form has no name, want a line such as: form plain",
        ),
        (
            "strength 3",
            "fill 2\ntempo 100\nbars 1 2\nroot 8...",
            "line 1: fill is \"2\", want the bar that goes with a fill and another one to play in its place, such as: fill 4, else 2",
        ),
        (
            "strength 3",
            "fill 4, else 2\ntempo 100\nbars 1 2\nroot 8...",
            "fill is \"4, else 2\", and the last bar of the pattern is 2",
        ),
    ] {
        let error = load(form, pattern).err().unwrap();
        assert!(error.contains(want), "{error}\nwant {want}");
    }
}
