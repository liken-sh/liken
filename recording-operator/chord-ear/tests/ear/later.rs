//! What the ear does with the answers of a net, for a person who hears the sound later. The net here
//! says which chord sounds in each second, whatever it hears, or nothing.

use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering::Relaxed};

use chord_ear::net::{CHANCES, Mix, Model, Net, RATE as NET_RATE, Sure, SureNext};

use super::band::Band;
use super::*;

/// F for two seconds and Am for two.
const F_AND_AM: [usize; 4] = [F, F, A + MINOR, A + MINOR];

#[derive(Clone, Default)]
struct Knowing {
    chords: Vec<usize>,
    mix: Mix,
    sure: Sure,
    /// Every chord is as likely as the others.
    flat: bool,
    sounds: f64,
    end: usize,
    heard: usize,
    /// How many samples it heard and how often it answered, for a test that has given the ear away.
    counts: Arc<(AtomicUsize, AtomicUsize)>,
}

impl Knowing {
    fn of(chords: &[usize]) -> Self {
        Self {
            chords: chords.to_vec(),
            mix: Mix {
                arithmetic: 0.0,
                net: 0.5,
            },
            ..Self::default()
        }
    }
}

impl SecondNet for Knowing {
    fn tune(&mut self, _: f64) {}

    fn hear(&mut self, _: f32) {
        self.heard += 1;
        self.counts.0.fetch_add(1, Relaxed);
    }

    /// It knows all but the last second, as a real one does.
    fn answer(&mut self) {
        self.counts.1.fetch_add(1, Relaxed);
        self.end = (self.heard * 10 / NET_RATE as usize).saturating_sub(10);
    }

    fn chances(&self, step: usize) -> Option<[f32; CHANCES]> {
        if step >= self.end {
            return None;
        }
        if self.flat {
            return Some(std::array::from_fn(|chord| {
                if chord < 24 { 1.0 / 24.0 } else { 0.0 }
            }));
        }
        let now = *self.chords.get(step / 10 % self.chords.len().max(1))?;
        Some(std::array::from_fn(
            |chord| if chord == now { 1.0 } else { 0.0 },
        ))
    }

    fn restart(&mut self) {
        (self.heard, self.end) = (0, 0);
    }

    fn weights(&self) -> Mix {
        self.mix
    }

    fn sounds(&self) -> f64 {
        self.sounds
    }

    fn sure(&self) -> Sure {
        self.sure
    }
}

#[test]
fn a_net_changes_only_what_is_heard_later() {
    let sound = Band::strummed(16.0, &[C, G]);
    let (mut alone, mut ear) = (listens(), listens_with(Knowing::of(&F_AND_AM)));
    alone.hear(&sound);
    ear.hear(&sound);
    assert_eq!(known(&ear, 0), known(&alone, 0));
    let state = known(&ear, SPLITTER_LATE); // 9.5 s after the start
    assert_eq!(names(&state), "F Am F Am F Am");
    for (i, each) in state.past[1..]
        .iter()
        .chain(&state.now)
        .chain(&state.next)
        .enumerate()
    {
        let want = (2 * i as i64 + 2) * SECOND;
        assert!(
            (each.from - want).abs() <= SECOND / 10,
            "{each:?}, want it from {want} on"
        );
    }
}

/// The net is always certain, but nothing is ever as likely as 1.
#[test]
fn a_net_has_its_own_limits_for_what_is_sure() {
    let next = |next| Sure {
        next: Some(next),
        ..Sure::default()
    };
    let usual = SureNext::default();
    for (sure, now_sure, next_sure, name_now) in [
        (Sure::default(), true, true, "F"),
        (
            Sure {
                root: 1.0,
                ..Sure::default()
            },
            false,
            false,
            "F",
        ),
        (
            Sure {
                root: 1.0,
                ..next(SureNext { root: 0.5, ..usual })
            },
            false,
            true,
            "F",
        ),
        (
            Sure {
                root: 1.0,
                ..next(usual)
            },
            false,
            false,
            "F",
        ),
        (
            Sure {
                lately: 1.0,
                ..Sure::default()
            },
            false,
            false,
            "F",
        ),
        (
            Sure {
                longer: 1.0,
                ..Sure::default()
            },
            false,
            false,
            "F",
        ),
        (
            Sure {
                third: 1.0,
                ..Sure::default()
            },
            true,
            true,
            "F5",
        ),
        (next(SureNext { root: 1.0, ..usual }), true, false, "F"),
        (
            next(SureNext {
                longer: 1.0,
                ..usual
            }),
            true,
            false,
            "F",
        ),
        (
            next(SureNext {
                present: 1.0,
                ..usual
            }),
            true,
            false,
            "F",
        ),
        (
            next(SureNext {
                lately: 1.0,
                ..usual
            }),
            true,
            false,
            "F",
        ),
        // The next chord has lasted for 2 s so far, and 6 chords began in 40 s.
        (
            next(SureNext {
                heard: 1.8,
                ..usual
            }),
            true,
            true,
            "F",
        ),
        (
            next(SureNext {
                heard: 2.2,
                ..usual
            }),
            true,
            false,
            "F",
        ),
        (
            next(SureNext {
                changes: 9.0,
                ..usual
            }),
            true,
            true,
            "F",
        ),
        (
            next(SureNext {
                changes: 8.0,
                ..usual
            }),
            true,
            false,
            "F",
        ),
    ] {
        let mut ear = listens_with(Knowing {
            sure,
            ..Knowing::of(&F_AND_AM)
        });
        ear.hear(&Band::strummed(16.0, &[C, G]));
        let state = known(&ear, SPLITTER_LATE);
        let (now, next) = (state.now.unwrap(), state.next.unwrap());
        assert_eq!(
            (now.sure, next.sure, now.chord.name()),
            (now_sure, next_sure, name_now),
            "{sure:?}"
        );
    }
}

/// Drums and speech have no chord, and a net can know that where the arithmetic is sure of one.
#[test]
fn a_net_can_hear_no_chord() {
    let flat = Knowing {
        flat: true,
        ..Knowing::default()
    };
    for (net, want) in [
        (
            Knowing {
                sounds: 0.2,
                ..flat.clone()
            },
            "nothing",
        ),
        (flat.clone(), "C"),
        (
            Knowing {
                sounds: 0.08,
                ..flat
            },
            "C",
        ),
        (
            Knowing {
                sounds: 0.2,
                ..Knowing::of(&[C])
            },
            "C",
        ),
        (
            Knowing {
                sounds: 0.2,
                ..Knowing::default()
            },
            "C",
        ),
    ] {
        let (sounds, flat) = (net.sounds, net.flat);
        let mut ear = listens_with(Knowing {
            mix: Mix {
                arithmetic: 0.2,
                net: 0.3,
            },
            ..net
        });
        ear.hear(&Band::strummed(12.0, &[C]));
        assert_eq!(
            name(known(&ear, SPLITTER_LATE).now),
            want,
            "flat {flat} with the limit {sounds}"
        );
        assert_eq!(name(known(&ear, 0).now), "C");
    }
}

#[test]
fn a_net_that_says_nothing_changes_nothing() {
    let mut ear = listens_with(Knowing::default());
    ear.hear(&Band::strummed(16.0, &[C, A + MINOR, F, G]));
    assert_eq!(names(&known(&ear, SPLITTER_LATE)), "C Am F G C Am");
}

/// The last seconds of a song have no more sound after them. A player hears them later, and the chords
/// that they have heard already keep their names.
#[test]
fn the_end_of_a_song_keeps_the_names_of_the_net() {
    for length in [16.0, 16.5] {
        let mut ear = listens_with(Knowing::of(&F_AND_AM));
        ear.hear(&Band::strummed(length, &[C, G]));
        ear.end();
        for late in [7, 5, 4, 3, 2] {
            let state = known(&ear, late * SECOND);
            for (heard, want) in state
                .past
                .iter()
                .chain(&state.now)
                .zip(["F", "Am"].into_iter().cycle())
            {
                assert_eq!(
                    heard.chord.name(),
                    want,
                    "{length} s of sound, {late} s before their end: {state:?}"
                );
            }
        }
        ear.restart();
        ear.hear(&Band::strummed(8.0, &[C, G]));
        assert_eq!(
            name(known(&ear, SECOND).now),
            "G",
            "in the next song, 1 s back"
        );
    }
}

#[test]
fn an_end_without_a_net_changes_nothing() {
    let mut ear = listens();
    ear.hear(&Band::strummed(8.0, &[C, G]));
    let before = known(&ear, 0);
    ear.end();
    assert_eq!(known(&ear, 0), before);
}

#[test]
fn a_net_hears_its_own_rate_and_only_when_it_is_needed() {
    let net = Knowing::of(&[F]);
    let counts = Arc::clone(&net.counts);
    let mut ear = Ear::with_net(48000, Box::new(net)).unwrap();
    let second = [0.0; 48000];
    ear.hear(&second);
    assert_eq!((counts.0.load(Relaxed), counts.1.load(Relaxed)), (0, 0));
    ear.later(true);
    ear.hear(&second[..4800]); // It begins with the next tenth of a second.
    ear.hear(&second);
    assert!(
        counts.0.load(Relaxed).abs_diff(NET_RATE as usize) <= 10,
        "{counts:?}"
    );
    assert_eq!(counts.1.load(Relaxed), 1);
    ear.later(false);
    ear.hear(&second[..4800]);
    let before = counts.0.load(Relaxed);
    ear.hear(&second);
    assert_eq!(counts.0.load(Relaxed), before);
}

/// Somebody switches from the phone to the split song in the middle of a song. What the net says has
/// to be at the right place then too.
#[test]
fn a_net_can_begin_in_the_middle() {
    let mut ear = listens_with(Knowing::of(&F_AND_AM));
    ear.later(false);
    let sound = Band::strummed(24.0, &[C, G]);
    ear.hear(&sound[..7 * RATE - 10]);
    ear.later(true);
    ear.hear(&sound[7 * RATE - 10..]);
    let state = known(&ear, SPLITTER_LATE); // 17.5 s, or 10.5 s of the net
    let now = state.now.unwrap();
    assert!(
        now.chord.name() == "Am" && (now.from - 17 * SECOND).abs() <= SECOND / 10,
        "{now:?}"
    );
    assert_eq!(
        state.past[0].chord.name(),
        "C",
        "that's what the arithmetic heard"
    );
}

#[test]
fn a_restart_forgets_the_net_too() {
    let mut ear = listens_with(Knowing::of(&F_AND_AM));
    let sound = Band::strummed(12.0, &[C, G]);
    ear.hear(&sound);
    let before = known(&ear, SPLITTER_LATE);
    ear.restart();
    assert_eq!(known(&ear, 0), State::default());
    ear.hear(&sound);
    assert_eq!(known(&ear, SPLITTER_LATE), before);
}

struct Alone(Net);

impl SecondNet for Alone {
    fn tune(&mut self, semitones: f64) {
        self.0.tune(semitones);
    }

    fn hear(&mut self, sample: f32) {
        self.0.hear(sample);
    }

    fn answer(&mut self) {
        self.0.answer();
    }

    fn chances(&self, step: usize) -> Option<[f32; CHANCES]> {
        self.0.chances(step)
    }

    fn restart(&mut self) {
        self.0.restart();
    }

    fn weights(&self) -> Mix {
        Mix {
            arithmetic: 0.0,
            net: 0.3,
        }
    }

    fn sounds(&self) -> f64 {
        self.0.sounds()
    }

    fn sure(&self) -> Sure {
        self.0.sure()
    }
}

/// The net counts alone here, so this fails when its files, its frames, or its tenths of a second are
/// wrong.
#[test]
fn the_net_of_the_program_knows_chords() {
    let mut ear = listens_with(Alone(Net::new(Arc::new(Model::own()))));
    ear.hear(&Band::strummed(18.0, &[C, A + MINOR, F, G]));
    assert_eq!(names(&known(&ear, SPLITTER_LATE)), "C Am F G C Am F");
}
