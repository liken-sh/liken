//! The real drums and the real bass on one clock, with nothing but the notes of the drums
//! between them.

mod image;

use std::fmt::Write;

use bass::{Ears, Pattern, Player};
use clock::room::{Room, Script};
use clock::{MILLISECOND, Time};
use grid::form::{Dice, Named, Place, letters};
use image::{CHORDS, Note, Tune, as_written, find, number};

const FORMS: [&str; 4] = ["signpost", "hold-the-one", "trading", "breath"];

/// How long after the drums played a note the bass hears it. The ticks come on two cables, so a
/// note can also be there before its tick.
const DELAYS: [Time; 4] = [-4 * MILLISECOND, 0, 2 * MILLISECOND, 9 * MILLISECOND];

struct Band {
    drums: (Vec<drums::Pattern>, Vec<Named>),
    bass: (Vec<Pattern>, Vec<Named>),
}

type Notes = Vec<(Time, Vec<u8>)>;

impl Band {
    fn new() -> Self {
        Self {
            drums: drums::load(&image::directory().join("../drums")).unwrap(),
            bass: image::whole(),
        }
    }

    /// The same band with one pattern, and the one that the form trading goes to. A player gets all
    /// of them ready, which takes longer than a song.
    fn with_only(&self, pattern: &Pattern) -> Self {
        let plays = |name: &str| [&pattern.label.name, "four-on-the-snare"].contains(&name);
        let (mut drums, mut bass) = (self.drums.clone(), self.bass.clone());
        drums.0.retain(|each| plays(&each.label.name));
        bass.0.retain(|each| plays(&each.label.name));
        Self { drums, bass }
    }

    /// The patterns of some styles that the forms fit.
    fn patterns(&self, styles: &[&str]) -> Vec<Pattern> {
        let fits = |each: &&Pattern| {
            styles.contains(&&each.label.style[..]) && (each.beats, each.unit) == (4, 4)
        };
        self.bass.0.iter().filter(fits).cloned().collect()
    }

    /// A count-in and some bars of a pattern, with a form for the drums and one for the bass.
    /// The number 0 is the default one of the pattern.
    fn song(&self, pattern: &Pattern, [drums, bass]: [u8; 2], length: usize, bars: i64) -> Tune {
        let mut tune = Tune::of(pattern, &CHORDS[..length]);
        tune.program(pattern.label.program as u8);
        tune.clock(&[0xB9, 3, drums]);
        tune.form(bass);
        (0..=bars).for_each(|bar| tune.bar(bar));
        tune
    }

    /// What the drums play, with their own dice.
    fn drums(&self, tune: &Tune) -> Notes {
        let (patterns, forms) = self.drums.clone();
        let player = drums::Player::new(patterns, forms, Box::new(Dice::new(3))).unwrap();
        let room = Room::new(tune.script());
        room.clone().follow(player, 10);
        room.writes()
    }

    /// The bars of the bass, from the count-in on, when it hears some notes.
    fn bass(&self, tune: &Tune, heard: &Notes, delay: Time) -> Vec<Vec<Note>> {
        let (patterns, forms) = self.bass.clone();
        let player = Player::new(patterns, forms, Ears::NONE, as_written(0)).unwrap();
        let mut script: Script = tune.script();
        script.hear("drums", heard, delay);
        tune.bars_of(&Room::play(script, player, 2))
    }

    /// What the bass does in each bar because of the drums.
    fn reactions(&self, tune: &Tune, heard: &Notes, delay: Time) -> Vec<Reaction> {
        let alone = self.bass(tune, &Vec::new(), 0);
        let played = self.bass(tune, heard, delay);
        let compared = (0..).zip(alone.iter().zip(&played));
        compared
            .filter(|(_, (alone, played))| alone != played)
            .map(|(bar, (alone, played))| Reaction::of(bar, alone, played))
            .collect()
    }
}

/// The steps that the bass left out in a bar, and whether it played beat 1 harder.
#[derive(Debug, PartialEq, Eq)]
struct Reaction {
    bar: i64,
    left_out: Vec<i64>,
    harder: bool,
}

impl Reaction {
    /// Nothing else may be different: no note more, and no other key or length.
    fn of(bar: i64, alone: &[Note], played: &[Note]) -> Self {
        let first = |notes: &[Note]| notes.first().map(|note| (note.step, note.velocity));
        let harder = matches!((first(alone), first(played)), (Some((0, soft)), Some((0, loud))) if loud > soft);
        let same = |one: &Note, other: &Note| {
            (one.step, one.key, one.length) == (other.step, other.key, other.length)
        };
        let is_old = |note: &Note| alone.iter().any(|each| same(each, note));
        assert!(
            played.iter().all(is_old),
            "bar {bar}: {alone:?}, and then {played:?}"
        );
        let gone = alone
            .iter()
            .filter(|note| !played.iter().any(|each| same(each, note)));
        Self {
            bar,
            left_out: gone.map(|note| note.step).collect(),
            harder,
        }
    }
}

fn reaction(bar: i64, left_out: &[i64], harder: bool) -> Reaction {
    Reaction {
        bar,
        left_out: left_out.to_vec(),
        harder,
    }
}

/// The drums play their pattern alone, with its own fills. Any form of the bass shows what it takes
/// for a fill, so each song has another one.
#[test]
fn no_false_alarm_on_a_plain_groove() {
    let band = Band::new();
    let mut count = 0;
    let styles = [
        "rock",
        "funk",
        "soul",
        "blues",
        "latin",
        "country-folk",
        "ballad",
    ];
    for (index, pattern) in band.patterns(&styles).iter().enumerate() {
        let band = band.with_only(pattern);
        // Half of the loops for each pattern, and the other half for the next one.
        for length in (index % 2..=12).step_by(2) {
            let form = 2 + count % 4;
            let tune = band.song(pattern, [1, form as u8], length, 49);
            let heard = band.drums(&tune);
            let delay = DELAYS[count / 4 % 4];
            let found = band.reactions(&tune, &heard, delay);
            let name = &pattern.label.name;
            assert_eq!(
                found,
                [],
                "{name} with the form {form} on {length} bars, {delay} ns"
            );
            count += 1;
        }
    }
    println!("{count} songs, and no false alarm");
}

/// The drums play their default form, where the turns that are more than an open hi-hat and a
/// stroke are every 8 bars, or longer. Such a small turn lacks what the groove of swung-funk has
/// there, so the bass has to remember the one before it too.
#[test]
fn no_false_alarm_on_a_loop_of_any_length() {
    let band = Band::new();
    let mut wrong = Vec::new();
    let with_hold_the_one = |each: &Pattern| each.form.is_none();
    for pattern in band
        .patterns(&["funk"])
        .into_iter()
        .filter(with_hold_the_one)
    {
        let band = band.with_only(&pattern);
        for length in 1..=12 {
            let tune = band.song(&pattern, [0, 0], length, 64);
            let heard = band.drums(&tune);
            for Reaction { bar, left_out, .. } in band.reactions(&tune, &heard, 2 * MILLISECOND) {
                let length = length as i64;
                if !left_out.is_empty() && !(Place { bar, length }).ends(8) {
                    wrong.push((pattern.label.name.clone(), length, bar));
                }
            }
        }
    }
    assert_eq!(wrong, [], "the pattern, the loop, and the bar");
}

/// The bass leaves out the rest of the groove, and not the note in bar 8 that leads to the next
/// chord. In bar 32, both play the big bar of their own form, and bar 33 is hard after it anyway.
/// The lifts of the drums in the bars 4 and 20 change nothing.
#[test]
fn a_fill_makes_room() {
    let band = Band::new();
    for (pattern, left_out) in [
        ("laid-back-soul", [&[][..], &[], &[10]]),
        ("disco", [&[10, 12, 14], &[12, 14], &[10]]),
    ] {
        let tune = band.song(&find(&band.bass.0, pattern), [4, 4], 8, 34);
        let heard = band.drums(&tune);
        let bars = [8, 16, 24].into_iter().zip(left_out);
        let want: Vec<Reaction> = bars
            .flat_map(|(bar, steps)| [reaction(bar, steps, false), reaction(bar + 1, &[], true)])
            .filter(|each| each.harder || !each.left_out.is_empty())
            .collect();
        for delay in DELAYS {
            let found = band.reactions(&tune, &heard, delay);
            assert_eq!(found, want, "{pattern}, {delay} ns");
        }
    }
}

/// The drums fall silent in the middle of bar 7 and are back in the middle of bar 18, as with a
/// mute or a program that was replaced. What they missed is no news for the bass: it needs
/// the end of 4 bars again before it knows a fill.
#[test]
fn a_partner_that_leaves_and_comes_back() {
    let band = Band::new();
    let pattern = find(&band.bass.0, "laid-back-soul");
    let tune = band.song(&pattern, [4, 4], 8, 34);
    let mut heard = band.drums(&tune);
    let (bar, half) = (tune.bar_time(), tune.bar_time() / 2);
    heard.retain(|(at, _)| !(7 * bar + half..18 * bar + half).contains(at));
    let found = band.reactions(&tune, &heard, 2 * MILLISECOND);
    assert_eq!(found, [reaction(24, &[10], false), reaction(25, &[], true)]);
}

/// Without the drums, and with drums that never play, the bass plays its form alone.
#[test]
fn drums_that_say_nothing() {
    let band = Band::new();
    let pattern = find(&band.bass.0, "sixteenth-funk");
    let tune = band.song(&pattern, [3, 3], 4, 33);
    let heard = vec![
        (0, vec![0xF8, 0xFA, 0xC9, 7, 0xB9, 123, 0]),
        (tune.bar_time(), vec![0xFC]),
    ];
    assert_eq!(band.reactions(&tune, &heard, 0), []);
}

/// The bass with the form plain is the bass without forms, whatever the drums do.
#[test]
fn a_plain_bass_listens_to_nothing() {
    let band = Band::new();
    for pattern in band.patterns(&["rock", "funk", "soul"]) {
        let band = band.with_only(&pattern);
        for form in 2..=5 {
            let tune = band.song(&pattern, [form, 1], 8, 33);
            let heard = band.drums(&tune);
            assert_eq!(
                band.reactions(&tune, &heard, 0),
                [],
                "{}",
                pattern.label.name
            );
        }
    }
}

/// The drums can have a channel of their own, and a keyboard on the same cable another one.
#[test]
fn only_the_channel_of_the_drums_counts() {
    let band = Band::new();
    let pattern = find(&band.bass.0, "laid-back-soul");
    let tune = band.song(&pattern, [4, 4], 8, 9);
    let heard = band.drums(&tune);
    for (channel, count) in [(10, 1), (9, 0)] {
        let (patterns, forms) = band.bass.clone();
        let ears = Ears {
            drums: channel,
            ..Ears::NONE
        };
        let player = Player::new(patterns, forms, ears, as_written(0)).unwrap();
        let mut script = tune.script();
        script.hear("drums", &heard, 0);
        let played = tune.bars_of(&Room::play(script, player, 2));
        let alone = band.bass(&tune, &Vec::new(), 0);
        let other = played
            .iter()
            .zip(&alone)
            .filter(|(one, other)| one != other);
        assert_eq!(other.count(), count, "channel {channel}");
    }
}

/// Both get the Program Change at the same bar, which is any of 4.
#[test]
fn another_pattern_is_no_fill() {
    let band = Band::new();
    let patterns = band.patterns(&["rock", "funk", "soul"]);
    let first = find(&band.bass.0, "straight-eighths");
    for pattern in &patterns {
        for change in 9..=12 {
            let mut tune = band.song(&first, [1, 2], 8, change - 1);
            tune.program(pattern.label.program as u8);
            (change..=33).for_each(|bar| tune.bar(bar));
            let heard = band.drums(&tune);
            let name = &pattern.label.name;
            assert_eq!(
                band.reactions(&tune, &heard, 0),
                [],
                "{name} from bar {change} on"
            );
        }
    }
}

/// Prints how the bass reacts to each form of the drums. It hears a fill only in a bar where the
/// drums play a part of their form.
#[test]
fn what_the_bass_hears() {
    let band = Band::new();
    for form in FORMS {
        let theirs = band.drums.1.iter().find(|each| each.name == form).unwrap();
        for pattern in band.patterns(&["rock", "funk", "soul"]) {
            let band = band.with_only(&pattern);
            let ours = number(&band.bass.1, form);
            let tune = band.song(&pattern, [theirs.number as u8, ours], 8, 65);
            let heard = band.drums(&tune);
            let found = band.reactions(&tune, &heard, 2 * MILLISECOND);
            for delay in [DELAYS[0], DELAYS[3]] {
                assert_eq!(band.reactions(&tune, &heard, delay), found, "{delay} ns");
            }
            let turns: Vec<char> = letters(&theirs.form, 8).chars().collect();
            let mut line = format!("{form:13} {:20}", pattern.label.name);
            for Reaction {
                bar,
                left_out,
                harder,
            } in &found
            {
                let of = bar - i64::from(left_out.is_empty());
                assert!(
                    turns[(of as usize - 1) % turns.len()].is_uppercase(),
                    "{line}: bar {of}"
                );
                if *harder && left_out.is_empty() {
                    write!(line, " {bar}!").unwrap();
                } else {
                    write!(line, " {bar}:-{}", left_out.len()).unwrap();
                }
            }
            println!("{line}");
        }
    }
}
