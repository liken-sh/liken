//! What a form leaves to the hands and feet of a drummer: an open hi-hat that closes, a beat 1
//! that somebody played early, and parts that swing with the pattern.

mod image;

use clock::Time;
use drums::{Chance, Dice, Named, Pattern, Player};
use grid::form::Form;
use image::{Note, Tune, as_written, find, whole};
use midifile::File;

const KICK: u8 = 36;
const SNARE: u8 = 38;
const HAT: u8 = 42;
const PEDAL: u8 = 44;
const OPEN: u8 = 46;
const CRASH: u8 = 49;
const RIDE: u8 = 51;

fn own_form(text: &str) -> Vec<Named> {
    let form = Form::read(text).unwrap();
    let name = "own".into();
    vec![Named {
        number: 2,
        name,
        form,
    }]
}

fn own_pattern(text: &str) -> Vec<Pattern> {
    image::library(&[("rock/101-one", text.to_owned())])
}

/// Plays the bars 1 to a number with the form 2.
fn play(patterns: &[Pattern], forms: &[Named], bars: i64) -> (Tune, String) {
    play_by(as_written(0), patterns, forms, bars)
}

fn play_by(
    chance: Box<dyn Chance>,
    patterns: &[Pattern],
    forms: &[Named],
    bars: i64,
) -> (Tune, String) {
    let mut tune = Tune::of(&patterns[0], 0);
    tune.form(2);
    (1..=bars).for_each(|bar| tune.bar(bar));
    let player = Player::new(patterns.to_vec(), forms.to_vec(), chance).unwrap();
    let story = tune.play(player);
    (tune, story)
}

fn steps(bar: &[Note], key: u8) -> Vec<i64> {
    let strokes = bar.iter().filter(|note| note.key == key);
    strokes.map(|note| note.step).collect()
}

/// The hand that goes to the ride has no time for the open hi-hat.
#[test]
fn the_ride_takes_the_open_strokes_too() {
    let (patterns, forms) = whole();
    let (tune, story) = play(&[find(&patterns, "four-on-the-floor")], &forms, 20);
    let bars = tune.bars_of(&story);
    assert_eq!(steps(&bars[1], OPEN), [2, 6, 10, 14]);
    // Bar 17 has the crash on beat 1.
    assert_eq!(steps(&bars[16], RIDE), [2, 4, 6, 8, 10, 12, 14]);
    for bar in &bars[17..20] {
        assert_eq!(steps(bar, RIDE), [0, 2, 4, 6, 8, 10, 12, 14]);
        assert_eq!(steps(bar, OPEN), []);
    }
}

/// A part can open the hi-hat in each place, and the foot closes it on the next beat.
#[test]
fn the_foot_closes_each_open_stroke_of_a_part() {
    let pattern = own_pattern("tempo 120\nbar 1\nkick 8888\nride 8888\n");
    for (open, want) in [
        ("..6. .... .... ....", [vec![4], vec![]]),
        ("..6. ..6. .... ....", [vec![4, 8], vec![]]),
        (".... ..66 .... ....", [vec![8], vec![]]),
        (".... .... .... 6...", [vec![], vec![0]]),
        // The second stroke is on the beat, so there's no time for the foot before it.
        ("..6. 6... .... ....", [vec![8], vec![]]),
    ] {
        let form = own_form(&format!(
            "each 2 bars: play a\npart a\nopen {open}\nkick 8..."
        ));
        let (tune, story) = play(&pattern, &form, 3);
        let bars = tune.bars_of(&story);
        let feet = [1, 2].map(|bar: usize| steps(&bars[bar], PEDAL));
        assert_eq!(feet, want, "{open}");
    }
}

/// The form goes, and its open hi-hat doesn't stay.
#[test]
fn the_foot_closes_the_hi_hat_when_the_form_changes_to_plain() {
    let pattern = own_pattern("tempo 120\nbar 1\nkick 8888\nride 8888\n");
    let mut forms = own_form("each 2 bars: play a\npart a from beat 4\nopen ...6");
    forms.extend(whole().1.into_iter().take(1));
    let mut tune = Tune::of(&pattern[0], 0);
    tune.form(2);
    (1..=2).for_each(|bar| tune.bar(bar));
    tune.form(1);
    (3..=4).for_each(|bar| tune.bar(bar));
    let bars = tune.bars(Player::new(pattern, forms, as_written(0)).unwrap());
    assert_eq!(steps(&bars[2], PEDAL), [0]);
    assert_eq!(steps(&bars[3], PEDAL), []);
}

/// The pattern closes the hi-hat of the form itself on beat 1, and lets its own ring.
#[test]
fn a_plain_bar_after_a_form_gets_no_foot_that_it_does_not_need() {
    let pattern = own_pattern("tempo 120\nbar 1\nkick 8888\nhat 7...\nopen .7..\n");
    let mut forms = own_form("each 2 bars: play a\npart a from beat 4\nopen ...6");
    forms.extend(whole().1.into_iter().take(1));
    let mut tune = Tune::of(&pattern[0], 0);
    tune.form(2);
    (1..=2).for_each(|bar| tune.bar(bar));
    tune.form(1);
    tune.bar(3);
    let bars = tune.bars(Player::new(pattern, forms, as_written(0)).unwrap());
    assert_eq!(steps(&bars[2], PEDAL), []);
}

#[test]
fn a_part_for_one_pattern() {
    let pattern = own_pattern("tempo 120\nbar 1\nkick 8888\n");
    for (name, want) in [("one", 47), ("another", 41)] {
        let text = "each 2 bars: play a\npart a from beat 4\nfloor-tom ...6\npart a for NAME\nmid-tom ...6";
        let forms = own_form(&text.replace("NAME", name));
        let (tune, story) = play(&pattern, &forms, 2);
        let bars = tune.bars_of(&story);
        assert_eq!(steps(&bars[1], want), [12], "{name}: {:?}", bars[1]);
    }
}

/// The stick is on the hi-hat, so the foot holds it closed.
#[test]
fn the_foot_rests_when_the_time_goes_from_the_ride_to_the_hi_hat() {
    let (patterns, forms) = whole();
    let pattern = find(&patterns, "boogaloo");
    let (tune, story) = play(&[pattern], &forms, 18);
    let bars = tune.bars_of(&story);
    assert_eq!(steps(&bars[1], PEDAL), [4, 12]);
    for bar in &bars[16..18] {
        assert_eq!((steps(bar, HAT).len(), steps(bar, PEDAL)), (8, vec![]));
    }
}

/// With the time on the snare, a change would leave the song without a backbeat.
#[test]
fn a_train_stays_on_the_snare() {
    let (patterns, _) = whole();
    let form = own_form("each 2 bars: change time to ride");
    let pattern = find(&patterns, "train-beat");
    let (tune, story) = play(&[pattern], &form, 3);
    let bars = tune.bars_of(&story);
    assert_eq!(steps(&bars[2], SNARE).len(), 16);
    assert_eq!(steps(&bars[2], RIDE), []);
}

/// With every form that we have, an open hi-hat ends within a beat.
#[test]
fn no_hi_hat_stays_open_with_a_form() {
    let (patterns, forms) = whole();
    let mut wrong = Vec::new();
    for pattern in patterns
        .iter()
        .filter(|each| (each.beats, each.unit) == (4, 4))
    {
        for form in &forms[1..] {
            let mut tune = Tune::of(pattern, 0);
            tune.form(form.number as u8);
            (1..=34).for_each(|bar| tune.bar(bar));
            let player = Player::new(vec![pattern.clone()], forms.clone(), as_written(0));
            let mut open = None;
            for (bar, notes) in (0..).zip(&tune.bars(player.unwrap())) {
                for note in notes
                    .iter()
                    .filter(|note| [HAT, PEDAL, OPEN].contains(&note.key))
                {
                    let at = 16 * bar + note.step;
                    if open.is_some_and(|since| at - since > 4) {
                        wrong.push(format!("{} {} bar {bar}", pattern.label.name, form.name));
                    }
                    open = (note.key == OPEN).then_some(at);
                }
            }
            assert!(open.is_none_or(|since| 16 * 34 - since <= 4));
        }
    }
    assert!(wrong.is_empty(), "{wrong:?}");
}

/// A groove that a person played: what is on beat 1 comes 10 ticks early, so the file has it at
/// the end of the bar before.
fn played(keys: &[u8]) -> Vec<Pattern> {
    let early: Vec<(i64, u8)> = keys.iter().map(|&key| (1910, key)).collect();
    played_at(100, &early)
}

/// Four bars with a backbeat, and with other strokes in each one.
fn played_at(tempo: i64, strokes: &[(i64, u8)]) -> Vec<Pattern> {
    let mut all = vec![(480, SNARE), (1440, SNARE)];
    all.extend(strokes);
    all.sort();
    let note = |bar: i64, (at, key): (i64, u8)| midifile::Note {
        start: 1920 * bar + at,
        length: 50,
        channel: 9,
        key,
        velocity: 98,
        open: false,
    };
    let bars = 0..4;
    let notes = bars.flat_map(|bar| all.iter().map(move |&stroke| note(bar, stroke)));
    let file = File {
        ticks_per_quarter_note: 480,
        quarter_notes_per_minute: tempo as f64,
        beats: 4,
        unit: 4,
        length: 4 * 1920,
        notes: notes.collect(),
    };
    let directory = tempfile::tempdir().unwrap();
    std::fs::create_dir(directory.path().join("rock")).unwrap();
    std::fs::write(directory.path().join("rock/101-played.mid"), file.bytes()).unwrap();
    drums::load_patterns(directory.path()).unwrap()
}

/// The strength of each stroke of a drum within 30 ms of the beginning of a bar.
fn on_beat_1(tune: &Tune, story: &str, bar: i64, key: u8) -> Vec<u8> {
    let begin = (bar - 1) * tune.bar_time();
    let near = |at: Time| (at - begin).abs() < 30_000_000;
    let strokes =
        image::messages(story).filter(|(at, message)| near(*at) && message[..2] == [0x99, key]);
    strokes.map(|(_, message)| message[2]).collect()
}

#[test]
fn an_early_beat_1_stays_and_counts_as_beat_1() {
    let form = own_form(
        "each 2 bars: play a, then crash 8, then hard\npart a from beat 3\nsnare .... .... 8888 8888",
    );
    let (tune, story) = play(&played(&[KICK]), &form, 4);
    assert_eq!(on_beat_1(&tune, &story, 2, KICK), [98]);
    assert_eq!(on_beat_1(&tune, &story, 3, KICK), [112], "then hard");
    assert_eq!(on_beat_1(&tune, &story, 3, CRASH), [112], "then crash");
    let (tune, story) = play(&played(&[KICK, CRASH]), &form, 4);
    assert_eq!(on_beat_1(&tune, &story, 3, CRASH), [112], "one crash");
}

/// The form 2 takes beat 4 away in each second bar.
const TURN: &str = "each 2 bars: play a\npart a from beat 4\nrim .... .... .... 8...";

/// People are up to 40 ms early, and that's more ticks in a fast song.
#[test]
fn how_early_beat_1_can_be() {
    for tempo in [70, 100, 140, 180] {
        for milliseconds in [5, 15, 25, 35] {
            let early = milliseconds * tempo * 480 / 60_000;
            let pattern = played_at(tempo, &[(1920 - early, KICK)]);
            let (tune, story) = play(&pattern, &own_form(TURN), 4);
            let kicks = image::messages(&story).filter(|(_, message)| message[..2] == [0x99, KICK]);
            assert_eq!(kicks.count(), 4, "{milliseconds} ms at {tempo}");
            let begin = 2 * tune.bar_time();
            let near = image::messages(&story).any(|(at, message)| {
                message[..2] == [0x99, KICK]
                    && (begin - at - milliseconds * 1_000_000).abs() < 3_000_000
            });
            assert!(near, "{milliseconds} ms at {tempo}");
        }
    }
}

/// The last stroke of a roll, the grace note of a beat 1 that is there, and a late sixteenth with
/// much swing aren't beat 1. They go with the beat that a turn takes away.
#[test]
fn a_last_stroke_of_the_bar_is_not_an_early_beat_1() {
    let roll: Vec<(i64, u8)> = (1..8)
        .map(|step| (1440 + 60 * step + step, SNARE))
        .collect();
    for (what, tempo, strokes, key) in [
        ("a roll", 180, roll, SNARE),
        ("a grace note", 100, vec![(0, KICK), (1905, KICK)], KICK),
        ("a late sixteenth", 100, vec![(1865, KICK)], KICK),
    ] {
        let (tune, story) = play(&played_at(tempo, &strokes), &own_form(TURN), 3);
        let beat = tune.bar_time() / 4;
        let in_beat_4 = |bar: i64| {
            let end = bar * tune.bar_time();
            let of_it = image::messages(&story).filter(|(_, message)| message[..2] == [0x99, key]);
            of_it
                .filter(|(at, _)| (end - beat..end).contains(at))
                .count()
        };
        assert!(in_beat_4(1) > 0, "{what}");
        assert_eq!(in_beat_4(2), 0, "{what}");
    }
}

/// The plain bar before says what came early too.
#[test]
fn a_form_that_comes_on_at_a_turn() {
    let mut forms = own_form("each 2 bars: play a\npart a\nkick 8... .... 8... ....");
    forms.extend(whole().1.into_iter().take(1));
    let pattern = played(&[KICK]);
    let mut tune = Tune::of(&pattern[0], 0);
    tune.form(1);
    tune.bar(1);
    tune.form(2);
    tune.bar(2);
    let story = tune.play(Player::new(pattern, forms, as_written(0)).unwrap());
    assert_eq!(on_beat_1(&tune, &story, 2, KICK), [98]);
}

/// The part has the kick that the bar before played already.
#[test]
fn a_part_after_an_early_beat_1() {
    let form = own_form("each 2 bars: play a\npart a\nkick 8... .... 8... ....");
    let (tune, story) = play(&played(&[KICK]), &form, 4);
    assert_eq!(on_beat_1(&tune, &story, 2, KICK), [98]);
    assert_eq!(on_beat_1(&tune, &story, 3, KICK), [98]);
    assert_eq!(steps(&tune.bars_of(&story)[1], KICK)[..1], [8]);
}

/// Sixteenths against triplets sound wrong, so a part swings on a pattern of triplets. Its own
/// triplets stay as they are.
#[test]
fn a_part_on_a_pattern_of_triplets() {
    let form = own_form(
        "each 2 bars: play a\npart a\nsnare .... .... .... 8888\nrim ... ... ... 888\nkick 8...",
    );
    let at = |text: &str, key: u8| -> Vec<i64> {
        let patterns = own_pattern(text);
        let (tune, story) = play(&patterns, &form, 2);
        let strokes = image::messages(&story).filter(|(_, message)| message[..2] == [0x99, key]);
        let times = strokes
            .map(|(at, _)| at - tune.bar_time())
            .filter(|at| *at >= 0);
        // In ticks of the grid after beat 4.
        times
            .map(|at| (at * 1920 + tune.bar_time() / 2) / tune.bar_time() - 1440)
            .collect()
    };
    let triplets = "tempo 120\nbar 1\nkick 8888\nhat 7.4 6.4 7.4 6.4\n";
    assert_eq!(at(triplets, SNARE), [0, 160, 320, 400]);
    assert_eq!(at(triplets, 37), [0, 160, 320]);
    let straight = "tempo 120\nbar 1\nkick 8888\nhat 7.4. 6.4. 7.4. 6.4.\n";
    assert_eq!(at(straight, SNARE), [0, 120, 240, 360]);
    let with_one_fill =
        "tempo 120\nbars 1 2\nkick 8888\nhat 77777777\nbar 2\nhigh-tom ... ... ... .88\n";
    assert_eq!(at(with_one_fill, SNARE), [0, 120, 240, 360]);
    let with_its_own = "tempo 120\nswing 8 60\nbar 1\nkick 8888\nhat 7.4 6.4 7.4 6.4\n";
    assert_eq!(at(with_its_own, SNARE), [0, 144, 288, 384]);
}

/// A train of soft strokes on the snare is the time, and not decoration.
#[test]
fn the_drum_that_keeps_the_time_has_no_ghost_notes() {
    let (patterns, forms) = whole();
    for name in [
        "train-beat",
        "bluegrass-drive",
        "brushes-ballad",
        "brushes-swing",
        "second-line",
    ] {
        let pattern = find(&patterns, name);
        let count = |chance| {
            let mut tune = Tune::of(&pattern, 0);
            tune.form(5); // breath
            (1..=7).for_each(|bar| tune.bar(bar));
            let player = Player::new(vec![pattern.clone()], forms.clone(), chance).unwrap();
            let bars = tune.bars(player);
            bars.iter().map(|bar| steps(bar, SNARE)).collect::<Vec<_>>()
        };
        assert_eq!(
            count(Box::new(Dice::new(3))),
            count(as_written(0)),
            "{name}"
        );
    }
}

/// So that a form can move it.
#[test]
fn each_pattern_says_what_keeps_its_time() {
    let (patterns, _) = whole();
    let form = own_form("each 2 bars: change time to splash");
    for pattern in patterns
        .iter()
        .filter(|each| (each.beats, each.unit) == (4, 4))
    {
        // A pattern of fills has no time, and a snare keeps it.
        let on_the_snare = [
            "train-beat",
            "bluegrass-drive",
            "brushes-ballad",
            "brushes-swing",
            "second-line",
        ];
        if pattern.label.name.ends_with("-fill") || on_the_snare.contains(&&pattern.label.name[..])
        {
            continue;
        }
        let (tune, story) = play(std::slice::from_ref(pattern), &form, 4);
        let moved = steps(&tune.bars_of(&story)[2], 55);
        assert!(moved.len() >= 4, "{} has {moved:?}", pattern.label.name);
    }
}

/// The dice say no each time. Beat 1 keeps its stroke, and a 4 is a stroke that people hear.
#[test]
fn which_strokes_are_ghost_notes() {
    let patterns = own_pattern("tempo 120\nbar 1\nkick 8888\nsnare 3.3. 4... 2... 1...\n");
    let form =
        own_form("each 2 bars: play a\nghosts 50%\npart a from beat 4\nsnare .... .... .... 3...");
    let never = Box::new(|limit: usize| if limit == 100 { 99 } else { 0 });
    let (tune, story) = play_by(never, &patterns, &form, 2);
    let bars = tune.bars_of(&story);
    assert_eq!(steps(&bars[0], SNARE), [0, 4]);
    assert_eq!(
        steps(&bars[1], SNARE),
        [0, 4, 12],
        "the part's own stroke stays"
    );
}

#[test]
fn two_strokes_at_once_are_as_loud_as_the_louder_one() {
    let patterns = own_pattern("tempo 120\nbar 1\nkick 8...\nsnare .5.8\n");
    let form = own_form("each 2 bars: change add a\npart a\nsnare .8.5");
    let (tune, story) = play(&patterns, &form, 3);
    let bar = &tune.bars_of(&story)[2];
    let strokes = bar.iter().filter(|note| note.key == SNARE);
    let strokes: Vec<_> = strokes.map(|note| (note.step, note.velocity)).collect();
    assert_eq!(strokes, [(4, 112), (12, 112)]);
}

/// The drums are silent there, so nobody waits for the crash any more.
#[test]
fn no_crash_after_a_bar_in_another_meter() {
    let patterns = own_pattern("tempo 120\nbar 1\nkick 8888\n");
    let form = own_form("each 2 bars: play a, then crash 8\npart a\nkick 8...");
    let mut tune = Tune::of(&patterns[0], 0);
    tune.form(2);
    (1..=2).for_each(|bar| tune.bar(bar));
    tune.beats = 3;
    tune.bar(3);
    tune.beats = 4;
    tune.bar(4);
    let story = tune.play(Player::new(patterns, form, as_written(0)).unwrap());
    let crashes = image::messages(&story).filter(|(_, message)| message[..2] == [0x99, CRASH]);
    assert_eq!(crashes.count(), 0);
}

/// The tambourine was late, and the pattern has a ride there.
#[test]
fn two_drums_on_one_step_are_one_stroke_after_the_change() {
    let patterns = own_pattern(
        "tempo 120\nlate tambourine 12\ntime tambourine\nbar 1\ntambourine 3354\nride 5.3.\n",
    );
    let form = own_form("each 2 bars: change time to ride");
    let (tune, story) = play(&patterns, &form, 3);
    let strokes = tune.bars_of(&story)[2].clone();
    let strokes: Vec<_> = strokes
        .iter()
        .map(|note| (note.step, note.velocity))
        .collect();
    assert_eq!(strokes, [(0, 70), (4, 42), (8, 70), (12, 56)]);
}

/// A ride rings, and a cowbell doesn't.
#[test]
fn a_stroke_has_the_length_of_the_drum_that_it_moves_to() {
    let patterns = own_pattern("tempo 120\nbar 1\nkick 8...\nhat 8...\n");
    for (drum, key, milliseconds) in [("ride", RIDE, 979), ("cowbell", 56, 104)] {
        let form = own_form(&format!("each 2 bars: change time to {drum}"));
        let (tune, story) = play(&patterns, &form, 4);
        let of_it = image::messages(&story).filter(|(_, message)| message[1] == key);
        let times: Vec<Time> = of_it.map(|(at, _)| at - 2 * tune.bar_time()).collect();
        assert_eq!(times[0], 0);
        assert!(
            (times[1] / 1_000_000 - milliseconds).abs() < 2,
            "{drum}: {times:?}"
        );
    }
}

/// A number that isn't there doesn't take the form away that somebody chose.
#[test]
fn an_unknown_number_keeps_the_form() {
    let (patterns, forms) = whole();
    let pattern = find(&patterns, "straight-eighths");
    let bars = |numbers: &[u8]| {
        let mut tune = Tune::of(&pattern, 8);
        numbers.iter().for_each(|&number| tune.form(number));
        (1..=8).for_each(|bar| tune.bar(bar));
        tune.bars(Player::new(vec![pattern.clone()], forms.clone(), as_written(0)).unwrap())
    };
    assert_eq!(bars(&[5, 99]), bars(&[5]));
    assert_ne!(bars(&[5]), bars(&[]));
}

/// The clock counts the rounds of a loop to 127, and then from 0.
#[test]
fn a_form_goes_on_after_many_rounds() {
    let (patterns, forms) = whole();
    let pattern = find(&patterns, "straight-eighths");
    for length in [1, 3, 4] {
        let form = || Player::new(vec![pattern.clone()], forms.clone(), as_written(0)).unwrap();
        let around = length * if length == 4 { 8 } else { 32 }; // the longest circle
        let bars = |first: i64| {
            let mut tune = Tune::of(&pattern, length);
            (first..first + around).for_each(|bar| tune.bar(bar));
            tune.bars(form())
        };
        let begin = bars(1);
        for round in [64, 96, 128] {
            let later = bars(round * length + 1);
            assert_eq!(later, begin, "round {round} of a loop of {length}");
        }
    }
}

/// The longest change needs all 128 rounds of a loop that has one bar.
#[test]
fn a_change_after_64_bars() {
    let patterns = own_pattern("tempo 120\nbar 1\nkick 8...\nhat 8888\n");
    let form = own_form("each 64 bars: change time to ride");
    let mut tune = Tune::of(&patterns[0], 1);
    tune.form(2);
    (1..=130).for_each(|bar| tune.bar(bar));
    let bars = tune.bars(Player::new(patterns, form, as_written(0)).unwrap());
    let has_ride = bars.iter().map(|bar| !steps(bar, RIDE).is_empty());
    let has_ride: Vec<bool> = has_ride.collect();
    assert!(has_ride[64..128].iter().all(|ride| *ride));
    assert!(
        !has_ride[..64]
            .iter()
            .chain(&has_ride[128..])
            .any(|ride| *ride)
    );
}

/// After Stop, a song begins with a new pick, and without the hi-hat of the last one.
#[test]
fn stop_forgets_the_pick_and_the_open_hi_hat() {
    let pattern = own_pattern("tempo 120\nbar 1\nkick 8888\nride 8888\n");
    let form = own_form(
        "each 2 bars: play one of a, b\npart a from beat 4\nopen ...6\npart b from beat 4\nsnare ...6",
    );
    let mut picks = 0;
    let chance = move |limit: usize| {
        picks += usize::from(limit == 2);
        if limit == 2 { (picks + 1) % 2 } else { 0 }
    };
    let mut tune = Tune::of(&pattern[0], 0);
    tune.form(2);
    (1..=2).for_each(|bar| tune.bar(bar));
    tune.script.clock(&[0xFC]);
    tune.bar(2);
    let bars = tune.bars(Player::new(pattern, form, Box::new(chance)).unwrap());
    assert_eq!(
        (steps(&bars[1], OPEN), steps(&bars[1], SNARE)),
        (vec![12], vec![])
    );
    assert_eq!(steps(&bars[2], PEDAL), []);
    assert_eq!(
        (steps(&bars[2], OPEN), steps(&bars[2], SNARE)),
        (vec![], vec![12])
    );
}

#[test]
fn a_crash_comes_also_when_the_pattern_changes_after_the_turn() {
    let (patterns, forms) = whole();
    let mut tune = Tune::of(&patterns[0], 0);
    (1..=32).for_each(|bar| tune.bar(bar));
    tune.program(5);
    tune.bar(33);
    let bars = tune.bars(Player::new(patterns, forms, as_written(0)).unwrap());
    assert_eq!(steps(&bars[32], CRASH), [0]);
}

/// Everything that the guide says about its form happens on the pattern that it names.
#[test]
fn the_form_of_the_guide() {
    let guide = include_str!("../../docs/content/docs/guides/write-a-form.md");
    let (_, text) = guide.split_once("```\n# A lift and").unwrap();
    let (text, _) = text.split_once("```").unwrap();
    assert!(guide.contains(" two-halves half-time-shuffle 8\n"));
    let pattern = [find(&whole().0, "half-time-shuffle")];
    let form = own_form(&format!("# {text}"));
    let (tune, story) = play(&pattern, &form, 33);
    let bars = tune.bars_of(&story);
    // The lift and the roll take turns, each with a kick, and then comes a crash.
    let high_tom = [7, 15, 23, 31].map(|bar: usize| steps(&bars[bar], 50).len());
    assert_eq!(high_tom, [0, 2, 0, 2]);
    for turn in [7, 15, 23, 31] {
        assert!(steps(&bars[turn], KICK).contains(&12));
        assert_eq!(steps(&bars[turn + 1], CRASH), [0]);
    }
    assert_eq!(
        (steps(&bars[1], HAT).len(), steps(&bars[1], RIDE).len()),
        (8, 0)
    );
    assert_eq!(
        (steps(&bars[17], HAT).len(), steps(&bars[17], RIDE).len()),
        (0, 8)
    );
    let (_, by_chance) = play_by(Box::new(Dice::new(1)), &pattern, &form, 33);
    let count = |story: &str| image::messages(story).count();
    assert!(
        count(&by_chance) < count(&story),
        "some ghost notes are gone"
    );
}
