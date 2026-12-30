//! What the followers hear about a chord loop, and when.

use super::*;

use crate::conductor::cable::BUFFER_BYTES;
use crate::conductor::chords::{Begins, Chord, Learn, LoopBar};

const AM: Chord = [9, 9, 3, 7, 0];
const F: Chord = [5, 5, 4, 7, 0];
const C: Chord = [0, 0, 4, 7, 0];
const G: Chord = [7, 7, 4, 7, 0];
const E: Chord = [4, 4, 4, 7, 0];

fn four() -> Loop {
    Loop {
        bars: vec![vec![AM], vec![F], vec![C, G], vec![]],
        ..Loop::default()
    }
}

/// What went out about the chords, with the bar and the tick of the bar after
/// which it came.
#[derive(Clone, Debug, PartialEq)]
struct Said {
    after: (i32, u32),
    of: LoopBar,
}

/// The place in the loop, and the chords with their beats.
fn short(said: &Said) -> String {
    let chords = said.of.chords.iter().filter(|(beat, _)| *beat != 0);
    let chords: Vec<_> = chords.map(|(beat, c)| format!("{}@{beat}", c[0])).collect();
    let (bar, tick) = said.after;
    let of = &said.of;
    format!(
        "{bar}:{tick} bar {} {}/{} round {}{} {}",
        of.bar,
        of.place,
        of.length,
        of.round,
        if of.is_taught { " taught" } else { "" },
        chords.join(" ")
    )
    .trim_end()
    .to_owned()
}

fn read(bytes: &[u8]) -> LoopBar {
    let chord = |at: usize| (bytes[at], bytes[at + 1..at + 6].try_into().unwrap());
    LoopBar {
        bar: i32::from(bytes[5]) | i32::from(bytes[6]) << 7,
        place: bytes[7],
        length: bytes[8],
        round: bytes[9],
        is_taught: bytes[10] == 1,
        chords: [chord(11), chord(17)],
    }
}

fn is_of_a_loop(bytes: &[u8]) -> bool {
    bytes.len() == 24 && bytes.starts_with(&[0xF0, 0x7D])
}

impl Studio {
    /// The messages about the chords. Each has a write of its own.
    fn said(&self) -> Vec<Said> {
        let (mut bar, mut tick, mut said) = (-1, 0, Vec::new());
        let mut next = None;
        for (_, bytes) in self.sent.lock().unwrap().iter() {
            if is_of_a_loop(bytes) {
                said.push(Said {
                    after: (bar, tick),
                    of: read(bytes),
                });
                continue;
            }
            if bytes[0] == TICK {
                match next.take() {
                    Some(number) => (bar, tick) = (number, 0),
                    None => tick += 1,
                }
            }
            if let Some(marker) = bytes.windows(5).position(|m| m[1..] == [0x7F, 0x7F, 3, 1]) {
                let number = &bytes[marker + 5..];
                next = Some(i32::from(number[0]) | i32::from(number[1]) << 7);
            }
        }
        said
    }

    fn heard(&self) -> Vec<String> {
        self.said().iter().map(short).collect()
    }

    /// What went out after this many messages.
    fn heard_after(&self, count: usize) -> Vec<String> {
        self.heard().split_off(count)
    }

    /// Lets the time pass until this many ticks of the bar that plays went out.
    fn play_ticks(&mut self, ticks: usize) {
        let before = self.ticks().len();
        while self.ticks().len() < before + ticks {
            self.play(0.001);
        }
    }

    fn change_loop(&mut self, act: impl FnOnce(&mut Loop)) {
        let mut chords = self.desk.chords.clone();
        act(&mut chords);
        self.command(Command::Loop(chords));
    }
}

fn studio(chords: Loop, tempo: Tempo) -> Studio {
    let mut studio = Studio::new(256);
    studio.command(Command::Loop(chords));
    studio.start("r1", tempo);
    studio
}

#[test]
fn each_bar_is_said_at_the_last_beat_before_it_and_half_a_beat_after_the_one_before() {
    let mut studio = studio(four(), tempo(120.0, 4, 4));
    studio.play_to(4);
    let want = [
        "0:72 bar 1 1/4 round 0 9@1",
        "0:84 bar 2 2/4 round 0 5@1",
        "1:72 bar 2 2/4 round 0 5@1",
        "1:84 bar 3 3/4 round 0 0@1 7@3",
        "2:72 bar 3 3/4 round 0 0@1 7@3",
        "2:84 bar 4 4/4 round 0 7@1",
        "3:72 bar 4 4/4 round 0 7@1",
        "3:84 bar 5 1/4 round 1 9@1",
    ];
    assert_eq!(studio.heard(), want);
}

#[test]
fn the_other_bytes_are_the_same_with_a_loop_and_without_one() {
    let tempos = [
        tempo(120.0, 4, 4),
        tempo(480.0, 1, 4),
        tempo(480.0, 1, 2),
        tempo(480.0, 1, 16),
        tempo(97.0, 5, 4),
        tempo(180.0, 6, 8),
    ];
    for tempo in tempos {
        let (mut with, mut without) = (studio(four(), tempo), Studio::new(256));
        without.start("r1", tempo);
        // The state that the loop publishes takes no time here.
        with.play(20.0);
        without.play(20.0);
        let mut sent = with.sent.lock().unwrap().clone();
        sent.retain(|(_, bytes)| !is_of_a_loop(bytes));
        assert!(sent == *without.sent.lock().unwrap(), "{tempo:?}");
        assert!(with.said().len() > 10);
        assert!(without.said().is_empty());
    }
}

#[test]
fn a_meter_moves_the_second_chord_also_when_its_bar_was_said_already() {
    let chords = Loop {
        bars: vec![vec![C, G]],
        ..Loop::default()
    };
    let mut studio = studio(chords, tempo(120.0, 4, 4));
    studio.play_to(1);
    studio.play_ticks(80);
    let before = studio.said().len();
    studio.command(Command::Change {
        tempo: tempo(180.0, 6, 8),
    });
    studio.play_to(2);
    studio.play_ticks(1);
    let want = [
        "1:81 bar 2 1/1 round 1 0@1 7@4",
        "1:84 bar 3 1/1 round 2 0@1 7@4",
    ];
    assert_eq!(studio.heard_after(before), want);
}

#[test]
fn a_correction_comes_at_the_next_tick_for_each_bar_that_was_said() {
    let correct = |chords: &mut Loop| {
        chords.bars[1] = vec![E];
        chords.bars[2] = vec![E, G];
    };
    // At the end of bar 1, the bars 2 and 3 were said, and at its beginning only 2.
    let cases: [(i32, usize, &[&str]); 3] = [
        // After the last tick of bar 1, the first one of bar 2 has room for it.
        (
            1,
            95,
            &["2:0 bar 2 2/4 round 0 4@1", "2:1 bar 3 3/4 round 0 4@1 7@3"],
        ),
        (
            2,
            1,
            &["2:2 bar 2 2/4 round 0 4@1", "2:3 bar 3 3/4 round 0 4@1 7@3"],
        ),
        (1, 10, &["1:11 bar 2 2/4 round 0 4@1"]),
    ];
    for (bar, ticks, want) in cases {
        let mut studio = studio(four(), tempo(120.0, 4, 4));
        studio.play_to(bar);
        studio.play_ticks(ticks);
        let before = studio.said().len();
        studio.change_loop(correct);
        studio.play_ticks(5);
        assert_eq!(studio.heard_after(before), want, "{bar} {ticks}");
        // The same loop again, as after a restart of follow-clock, says nothing.
        studio.change_loop(|_| ());
        studio.play_ticks(5);
        assert_eq!(studio.heard_after(before).len(), want.len());
    }
}

#[test]
fn a_loop_that_goes_away_takes_back_what_was_said_and_one_that_comes_back_is_there() {
    let mut studio = studio(four(), tempo(120.0, 4, 4));
    studio.play_to(1);
    studio.play_ticks(90);
    let before = studio.said().len();
    studio.command(Command::Loop(Loop::default()));
    studio.play_to(4);
    assert_eq!(
        studio.heard_after(before),
        [
            "1:91 bar 1 0/0 round 0",
            "1:92 bar 2 0/0 round 0",
            "1:93 bar 3 0/0 round 0"
        ]
    );
    let before = studio.said().len();
    studio.command(Command::Loop(four()));
    studio.play_ticks(5);
    assert_eq!(
        studio.heard_after(before),
        [
            "4:1 bar 4 4/4 round 0 7@1",
            "4:2 bar 5 1/4 round 1 9@1",
            "4:3 bar 6 2/4 round 1 5@1"
        ]
    );
}

#[test]
fn a_longer_loop_keeps_the_place_of_the_bar_that_plays() {
    let mut studio = studio(four(), tempo(120.0, 4, 4));
    studio.play_to(6);
    studio.play_ticks(10);
    let before = studio.said().len();
    // Bar 6 has the place 2 of the second time around.
    studio.change_loop(|chords| {
        chords.bars.push(vec![E]);
        chords.begins = Some(Begins {
            run: "r1".into(),
            bar: 5,
        });
    });
    studio.play_ticks(65);
    assert_eq!(
        studio.heard_after(before),
        [
            "6:11 bar 6 2/5 round 0 5@1",
            "6:12 bar 7 3/5 round 0 0@1 7@3",
            "6:72 bar 7 3/5 round 0 0@1 7@3"
        ]
    );
}

#[test]
fn the_next_start_has_the_loop_from_bar_1_and_a_stop_says_nothing_about_later_bars() {
    let mut chords = four();
    chords.begins = Some(Begins {
        run: "r1".into(),
        bar: 3,
    });
    let mut studio = studio(chords, tempo(120.0, 4, 4));
    assert!(studio.state().has_loop);
    studio.play_to(2);
    studio.play_ticks(10);
    studio.command(Command::Stop { now: false });
    studio.play(3.0);
    assert_eq!(
        studio.heard(),
        ["1:84 bar 3 1/4 round 0 9@1"],
        "before bar 3 there is no loop"
    );
    let before = studio.said().len();
    studio.start("r2", tempo(120.0, 4, 4));
    assert!(studio.state().has_loop);
    studio.play_to(1);
    assert_eq!(
        studio.heard_after(before),
        ["0:72 bar 1 1/4 round 0 9@1", "0:84 bar 2 2/4 round 0 5@1"]
    );
    studio.command(Command::Loop(Loop::default()));
    assert!(!studio.state().has_loop);
}

#[test]
fn a_loop_that_somebody_teaches_plays_from_the_next_bar_on() {
    let mut studio = studio(four(), tempo(120.0, 4, 4));
    studio.play_to(2);
    studio.play_ticks(10);
    let mut before = studio.said().len();
    let heard = |heard: Vec<Vec<Chord>>| {
        move |chords: &mut Loop| {
            chords.learn = Some(Learn {
                run: "r1".into(),
                bar: 3,
                length: 2,
                heard,
            });
        }
    };
    studio.change_loop(heard(vec![]));
    studio.play_to(3);
    assert_eq!(
        studio.heard_after(before)[..2],
        [
            "2:11 bar 3 1/2 round 0 taught",
            "2:72 bar 3 1/2 round 0 taught"
        ]
    );
    studio.play_ticks(60);
    studio.change_loop(heard(vec![vec![AM]]));
    studio.play_to(4);
    studio.play_ticks(60);
    before = studio.said().len();
    studio.change_loop(heard(vec![vec![AM], vec![E]]));
    studio.play_to(5);
    assert_eq!(
        studio.heard_after(before),
        [
            "4:61 bar 4 2/2 round 0 taught 4@1",
            "4:72 bar 5 1/2 round 1 9@1",
            "4:84 bar 6 2/2 round 1 4@1"
        ]
    );
    before = studio.said().len();
    studio.command(Command::Loop(Loop {
        bars: vec![vec![AM], vec![E]],
        begins: Some(Begins {
            run: "r1".into(),
            bar: 3,
        }),
        learn: None,
    }));
    studio.play_ticks(60);
    assert_eq!(studio.heard_after(before), Vec::<String>::new());
}

#[test]
fn a_bar_without_a_number_has_no_message() {
    let mut studio = Studio::new(8192);
    studio.command(Command::Loop(four()));
    studio.start("r1", tempo(480.0, 1, 8));
    studio.play_to(8_193);
    let last = studio.said().pop().unwrap();
    assert_eq!((last.of.bar, last.after.0), (8_190, 8_189));
}

/// How long each byte takes on a MIDI cable, in nanoseconds.
const BYTE: u64 = 320_000;

#[test]
fn two_long_messages_never_come_close_together_and_leave_room_for_the_next_tick() {
    for tempo in [
        tempo(40.0, 4, 4),
        tempo(120.0, 4, 4),
        tempo(300.0, 4, 4),
        tempo(480.0, 1, 8),
        tempo(480.0, 3, 4),
        tempo(480.0, 1, 2),
    ] {
        let mut studio = studio(four(), tempo);
        for bar in 1..40 {
            studio.play_to(bar);
            // Somebody changes the loop all the time.
            studio.play_ticks(3);
            studio.change_loop(|chords| chords.bars.rotate_left(1));
        }
        let sent = studio.sent.lock().unwrap().clone();
        let long: Vec<_> = sent.iter().filter(|(_, bytes)| bytes.len() > 2).collect();
        for pair in long[1..].windows(2) {
            let (first, second) = (pair[0], pair[1]);
            let room = second.0 - first.0;
            assert!(
                room > (first.1.len() as u64) * BYTE,
                "{tempo:?}: {} ms after {} bytes",
                room as f64 / 1e6,
                first.1.len()
            );
        }
        let tick = 60.0 / tempo.beats_per_minute / f64::from(tempo.ticks()) * 1e3;
        // From here on, a MIDI cable is slower than the ticks.
        if tick > 9.0 {
            for pair in sent.windows(2).filter(|pair| is_of_a_loop(&pair[0].1)) {
                assert!(pair[1].0 - pair[0].0 > 24 * BYTE, "{tempo:?}");
            }
        }
    }
}

#[test]
fn a_change_at_any_tick_of_a_bar_leaves_room_for_the_next_bar() {
    for ticks in 1..96 {
        let mut studio = studio(four(), tempo(480.0, 4, 4));
        studio.play_to(2);
        studio.play_ticks(ticks);
        let before = studio.sent.lock().unwrap().len();
        studio.change_loop(|chords| chords.bars.rotate_left(1));
        studio.play_ticks(110);
        let sent = studio.sent.lock().unwrap().split_off(before);
        let long: Vec<_> = sent.iter().filter(|(_, bytes)| bytes.len() > 2).collect();
        for pair in long.windows(2).filter(|pair| is_of_a_loop(&pair[0].1)) {
            let room = pair[1].0 - pair[0].0;
            assert!(room > 24 * BYTE, "{ticks}: {} ms", room as f64 / 1e6);
        }
    }
}

/// How long the clock runs on when its reader stands still, at the worst tick of a
/// bar, in nanoseconds.
fn patience(chords: &Loop, tempo: Tempo, buffer: usize) -> u64 {
    let ticks = u32::from(tempo.beats) * tempo.ticks();
    let of_one = |tick| {
        let mut studio = studio(chords.clone(), tempo);
        studio.play_to(2);
        studio.play_ticks(tick);
        *studio.free.lock().unwrap() = Some(buffer);
        let began = studio.now();
        while studio.state().reason != Some(Reason::DeviceFull) {
            studio.play(0.001);
        }
        studio.now() - began
    };
    (0..ticks as usize).map(of_one).min().unwrap()
}

/// The loop's messages take room in the device. It still has to last as long as 128
/// bytes do without a loop, which is about four quarter notes.
#[test]
fn a_loop_ends_the_clock_no_sooner_when_its_reader_stands_still() {
    for (beats, unit) in [(4, 4), (3, 4), (2, 4), (5, 4), (6, 8), (2, 2)] {
        let tempo = tempo(120.0, beats, unit);
        let with = patience(&four(), tempo, BUFFER_BYTES);
        let without = patience(&Loop::default(), tempo, 128);
        assert!(
            with >= without,
            "{beats}/{unit}: {} ms with a loop, and {} without one",
            with / 1_000_000,
            without / 1_000_000
        );
    }
}

#[test]
fn no_message_comes_between_the_ticks_that_are_late() {
    let mut studio = studio(four(), tempo(120.0, 4, 4));
    studio.play_to(1);
    studio.play_ticks(60);
    let before = studio.sent.lock().unwrap().len();
    // The stall takes 19 ticks, and two messages were due in it.
    studio.now.fetch_add(400_000_000, Ordering::Relaxed);
    studio.play_ticks(30);
    let sent = studio.sent.lock().unwrap().split_off(before);
    let at = sent[0].0;
    let burst: Vec<_> = sent.iter().take_while(|(time, _)| *time == at).collect();
    assert!(burst.len() > 15);
    let mut chords = burst.iter().rev().skip(1).filter(|(_, b)| is_of_a_loop(b));
    assert_eq!(chords.next(), None);
    let bars: Vec<_> = sent
        .iter()
        .filter(|(_, bytes)| is_of_a_loop(bytes))
        .collect();
    assert_eq!(bars.len(), 2, "both bars are said after it");
}
