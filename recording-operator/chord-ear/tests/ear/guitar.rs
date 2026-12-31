//! Somebody plays a guitar alone, and reads the names at once.

use chord_ear::{MOST_HEARD, SECOND, State, Third};

use super::band::{Band, add, hertz, louder};
use super::guitarist::{Guitarist, Held, Strike};
use super::*;

const AM: Held = [0, 45, 52, 57, 60, 64];
const F_MAJOR: Held = [41, 48, 53, 57, 60, 65];
const C_MAJOR: Held = [0, 48, 52, 55, 60, 64];
const G_MAJOR: Held = [43, 47, 50, 55, 59, 67];

/// How well the ear heard a guitar, in hundredths of a second.
#[derive(Debug, Default)]
struct Marks {
    changes: usize,
    /// The new chords whose root was there within 0.35 s.
    soon: usize,
    /// From 0.35 s after a new chord on.
    looks: usize,
    root_right: usize,
    sure: usize,
    sure_wrong: usize,
    /// While one note sounds alone, from 0.25 s after it on.
    alone: usize,
    alone_named: usize,
    alone_sure: usize,
}

fn percent(part: usize, of: usize) -> usize {
    100 * part / of.max(1)
}

impl Marks {
    /// Plays some made-up guitars to the ear at a level, and marks what it reads.
    fn of(guitars: u64, decibels: f64, play: impl Fn(&mut Guitarist)) -> Self {
        let mut marks = Self::default();
        for seed in 0..guitars {
            let mut guitarist = Guitarist::new(2000 + seed);
            play(&mut guitarist);
            marks.follow(&louder(&guitarist.sound(), decibels), &guitarist.struck);
        }
        marks
    }

    fn follow(&mut self, sound: &[f32], struck: &[Strike]) {
        let (mut ear, mut state) = (listens(), State::default());
        let mut left = strikes(struck).peekable();
        let mut now_struck: Option<(Strike, bool)> = None;
        let end = struck.last().map_or(0.0, |end| end.at);
        for look in sound.as_chunks::<{ RATE / 100 }>().0 {
            ear.hear(look);
            ear.at(ear.heard(), &mut state);
            let now = ear.heard() as f64 / SECOND as f64;
            while let Some(strike) = left.next_if(|strike| strike.at <= now) {
                self.changes += usize::from(strike.chord.is_some());
                now_struck = Some((strike, false));
            }
            let Some((strike, found)) = now_struck.as_mut().filter(|_| now < end) else {
                continue;
            };
            let since = now - strike.at;
            let sure = state.now.is_some_and(|now| now.sure);
            let Some(chord) = strike.chord else {
                self.alone += usize::from(since > 0.25);
                self.alone_named += usize::from(since > 0.25 && state.now.is_some());
                self.alone_sure += usize::from(since > 0.25 && sure);
                continue;
            };
            let root = state
                .now
                .is_some_and(|now| usize::from(now.chord.root) == chord % 12);
            if root && !*found {
                *found = true;
                self.soon += usize::from(since <= 0.355);
            }
            if since < 0.35 {
                continue;
            }
            self.looks += 1;
            self.root_right += usize::from(root);
            self.sure += usize::from(sure);
            let other = if chord >= 12 {
                Third::Major
            } else {
                Third::Minor
            };
            self.sure_wrong += usize::from(
                sure && (!root || state.now.is_some_and(|now| now.chord.third == other)),
            );
        }
    }
}

/// All strikes but the end.
fn strikes(struck: &[Strike]) -> impl Iterator<Item = Strike> {
    struck[..struck.len() - 1].iter().copied()
}

/// Whoever strums sees the new chord while the strum is still in the ear, at any level.
#[track_caller]
fn has_its_name_soon(picked: bool, decibels: f64, soon: usize, right: usize, lie: usize) {
    let marks = Marks::of(4, decibels, |guitarist| guitarist.chords(10, picked));
    assert!(
        percent(marks.soon, marks.changes) >= soon,
        "{marks:?}, want {soon}% of the changes soon"
    );
    assert!(
        percent(marks.root_right, marks.looks) >= right,
        "{marks:?}, want {right}% of the roots right"
    );
    assert!(
        percent(marks.sure_wrong, marks.sure) <= lie,
        "{marks:?}, want {lie}% of the sure ones wrong at most"
    );
}

#[test]
fn a_strummed_chord_has_its_name_soon() {
    has_its_name_soon(false, 0.0, 85, 90, 6);
}

#[test]
fn a_loud_strummed_chord_has_its_name_soon() {
    has_its_name_soon(false, 20.0, 85, 90, 6);
}

#[test]
fn a_soft_strummed_chord_has_its_name_soon() {
    has_its_name_soon(false, -20.0, 85, 90, 6);
}

#[test]
fn a_picked_chord_has_its_name_soon() {
    has_its_name_soon(true, 0.0, 70, 75, 10);
}

#[test]
fn a_soft_picked_chord_has_its_name_soon() {
    has_its_name_soon(true, -20.0, 70, 75, 10);
}

/// A melody, or a string that somebody tunes, belongs to the tuner.
#[test]
fn one_note_at_a_time_is_no_chord() {
    for decibels in [0.0, 20.0, -20.0] {
        let marks = Marks::of(4, decibels, |guitarist| guitarist.melody(40));
        let (named, sure) = (
            percent(marks.alone_named, marks.alone),
            percent(marks.alone_sure, marks.alone),
        );
        assert!(named <= 20 && sure <= 1, "at {decibels} dB {marks:?}");
    }
}

#[test]
fn a_chord_after_a_melody_is_there_at_once() {
    let marks = Marks::of(20, 0.0, Guitarist::chord_after_melody);
    assert!(percent(marks.soon, marks.changes) >= 75, "{marks:?}");
}

/// From the name of the next chord on, the chord before it is over, and has an end.
#[test]
fn a_chord_that_a_strike_ended_has_an_end() {
    let mut guitarist = Guitarist::new(5);
    guitarist.strum(AM, 0.5, 3.5, false);
    guitarist.strum(F_MAJOR, 3.5, 6.5, false);
    let mut ear = listens();
    for sound in guitarist.sound().as_chunks::<{ RATE / 20 }>().0 {
        ear.hear(sound);
        let state = known(&ear, 0);
        assert!(
            state.past.iter().all(|past| past.to > past.from),
            "at {} there's {state:?}",
            ear.heard()
        );
    }
}

/// Four chords go around. Once the ear knows them, a strike doesn't take away what comes next before
/// the filter has its chord. It's away only for the moment in which it becomes the one of now.
#[test]
fn a_strike_keeps_the_next_chord() {
    let mut guitarist = Guitarist::new(5);
    for i in 0..32 {
        let at = 0.5 + 2.0 * i as f64;
        guitarist.strum([AM, F_MAJOR, C_MAJOR, G_MAJOR][i % 4], at, at + 2.0, false);
    }
    let mut ear = listens();
    let (mut without, mut same) = (0, 0);
    for sound in guitarist.sound().as_chunks::<{ RATE / 20 }>().0 {
        ear.hear(sound);
        let state = known(&ear, 0);
        if !(40 * SECOND..64 * SECOND).contains(&ear.heard()) {
            continue;
        }
        let root = |heard: Option<chord_ear::Heard>| heard.map(|heard| heard.chord.root);
        without += usize::from(state.next.is_none());
        same += usize::from(state.next.is_some() && root(state.next) == root(state.now));
    }
    assert!(
        without <= 12 * 3 && same == 0,
        "{without} looks have no next chord, and {same} the one of now"
    );
}

/// In a band, a drum or a voice is often what was struck, over a chord that stays. After some of
/// these, their strikes don't make the name jump any more.
#[test]
fn what_is_struck_over_a_chord_does_not_make_the_name_jump() {
    let mut band = Band::new(5);
    let samples = 40 * RATE;
    let chord: Vec<f64> = (0..samples)
        .map(|i| {
            let turn = std::f64::consts::TAU * i as f64 / RATE as f64;
            [48.0, 60.0, 64.0, 67.0]
                .map(|note| (turn * hertz(note)).sin())
                .iter()
                .sum()
        })
        .collect();
    let mut struck = vec![0.0; samples];
    for strike in 0..47 {
        let root = band.pick(&[50.0, 53.0, 54.0, 56.0, 58.0]);
        for note in [root, root + 7.0, root + 12.0] {
            let sound = band.pluck(note, RATE * 3 / 10, 0.99, 0.6);
            add(&mut struck, &sound, RATE + strike * RATE * 4 / 5, 1.0);
        }
    }
    let mut ear = listens();
    let (mut looks, mut others) = (0, 0);
    for sound in band.mix(&[&chord, &struck]).as_chunks::<{ RATE / 50 }>().0 {
        ear.hear(sound);
        if ear.heard() > 10 * SECOND {
            looks += 1;
            others += usize::from(known(&ear, 0).now.is_some_and(|now| now.chord.root != 0));
        }
    }
    assert!(
        others * 20 <= looks,
        "another root than C in {others} of {looks} looks"
    );
}

/// The state never has more chords of the past than its space, also when a strike adds one.
#[test]
fn the_past_has_its_limit() {
    let mut guitarist = Guitarist::new(8);
    for i in 0..40 {
        let at = 0.5 + 0.7 * i as f64;
        guitarist.strum([AM, F_MAJOR, C_MAJOR, G_MAJOR][i % 4], at, at + 0.7, false);
    }
    let mut ear = listens();
    let mut most = 0;
    for sound in guitarist.sound().as_chunks::<{ RATE / 50 }>().0 {
        ear.hear(sound);
        most = most.max(known(&ear, 0).past.len());
    }
    assert_eq!(most, MOST_HEARD);
}
