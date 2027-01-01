//! A count-in that goes on until somebody plays.

use super::*;

use crate::conductor::message::{bar_marker, loop_bar, time_signature};

fn listening(tempo: Tempo) -> Studio {
    let mut studio = Studio::new(256);
    let (run, listen) = ("r1".into(), true);
    studio.command(Command::Start { run, tempo, listen });
    studio
}

fn am() -> Command {
    Command::Loop(Loop {
        bars: vec![vec![[9, 9, 3, 7, 0]]],
        ..Loop::default()
    })
}

impl Studio {
    fn enter(&mut self, beat: u32) {
        let run = "r1".into();
        self.command(Command::Enter { run, beat });
    }

    fn beat(&self) -> Option<u32> {
        self.state().listening.map(|listening| listening.beat)
    }

    fn play_to_beat(&mut self, beat: u32) {
        while self.beat() != Some(beat) {
            assert_eq!(self.state().reason, None);
            self.play(0.01);
        }
    }

    /// What went out without the chords.
    fn clock_bytes(&self) -> Vec<u8> {
        let sent = self.sent.lock().unwrap();
        sent.iter()
            .filter(|(_, bytes)| !bytes.starts_with(&[0xF0, 0x7D]))
            .flat_map(|(_, bytes)| bytes.clone())
            .collect()
    }

    /// Each change as the bar, the beat, the speed, the beats, and whether it's in the
    /// count-in.
    fn places(&self) -> Vec<(i32, u32, f64, u8, bool)> {
        let changes = self.changes().into_iter();
        changes
            .map(|c| {
                (
                    c.bar,
                    c.beat,
                    c.tempo.beats_per_minute,
                    c.tempo.beats,
                    c.listening,
                )
            })
            .collect()
    }
}

/// A bar of the cable: its announcement, and its ticks.
fn bar(number: i32, meter: (u8, u8)) -> Vec<u8> {
    let start = if number == 1 { &[START][..] } else { &[] };
    let ticks = vec![TICK; usize::from(meter.0) * 96 / usize::from(meter.1)];
    [
        &time_signature(meter)[..],
        &bar_marker(number),
        start,
        &ticks,
    ]
    .concat()
}

#[test]
fn each_beat_is_a_bar_of_its_own_until_the_first_chord() {
    for (beat, meter) in [
        (2, (4, 4)),
        (6, (4, 4)),
        (7, (4, 4)),
        (8, (4, 4)),
        (9, (4, 4)),
        (8, (6, 8)),
        (5, (1, 4)),
    ] {
        let mut studio = listening(tempo(120.0, meter.0, meter.1));
        studio.command(am());
        studio.enter(beat);
        studio.play_to_beat(beat - 1);
        let state = studio.state();
        assert_eq!(
            (state.state, state.bar.unwrap().number),
            (Phase::Running, 0)
        );
        assert_eq!(state.tempo, Some(tempo(120.0, meter.0, meter.1)));
        studio.play_to(3);
        assert_eq!(studio.beat(), None);
        let mut want = bar(0, (1, meter.1)).repeat(beat as usize - 1);
        want.extend([bar(1, meter), bar(2, meter), bar(3, meter)].concat());
        let sent = studio.clock_bytes();
        assert_eq!(sent[..], want[..sent.len()], "{beat} in {meter:?}");
        let first = (0, 1, 120.0, 1, true);
        assert_eq!(studio.places(), [first, (1, 1, 120.0, meter.0, false)]);
        let frames = promised(&studio.changes(), studio.ticks().len());
        let off = *studio.ticks().last().unwrap() as f64 - time(*frames.last().unwrap());
        assert!(off.abs() < 101_000.0, "{beat} in {meter:?}: {off}");
    }
}

/// The bytes from the last beat before the bar 1 on are the ones of a usual start.
#[test]
fn the_chords_come_a_beat_before_the_first_bar_and_not_earlier() {
    let mut usual = Studio::new(256);
    usual.command(am());
    usual.start("r1", tempo(120.0, 4, 4));
    usual.play_to(3);
    let mut studio = listening(tempo(120.0, 4, 4));
    studio.command(am());
    studio.play_to_beat(5);
    studio.enter(7);
    studio.play_to(3);
    let chords = |studio: &Studio| {
        let sent = studio.sent.lock().unwrap().clone();
        let first = sent
            .iter()
            .position(|(_, bytes)| bytes[0] == 0xF0 && bytes[1] == 0x7D);
        // The tick before it is the first one of a beat.
        (first.unwrap() - 1, sent)
    };
    let ((from, usual), (of, sent)) = (chords(&usual), chords(&studio));
    let bytes = |sent: &[(u64, Vec<u8>)]| -> Vec<_> {
        sent.iter().map(|(_, bytes)| bytes.clone()).collect()
    };
    assert_eq!(bytes(&sent[of..]), bytes(&usual[from..]));
    let ticks = |sent: &[(u64, Vec<u8>)]| sent.iter().filter(|s| s.1[0] == TICK).count();
    assert_eq!(ticks(&sent[..of]), 5 * 24);
    assert_eq!(sent[of + 1].1[5..9], loop_bar(&studio_bar())[5..9]);
}

/// The first bar of a loop of one.
fn studio_bar() -> crate::conductor::chords::LoopBar {
    crate::conductor::chords::LoopBar {
        bar: 1,
        place: 1,
        length: 1,
        ..Default::default()
    }
}

#[test]
fn a_beat_that_is_over_or_too_near_moves_the_first_bar_by_whole_bars() {
    for (beat, beats, unit, want) in [
        (1, 4, 4, 13),
        (9, 4, 4, 13),
        (10, 4, 4, 14),
        (11, 4, 4, 15),
        (12, 4, 4, 12),
        (11, 3, 4, 14),
        (11, 6, 8, 17),
    ] {
        let mut studio = listening(tempo(120.0, beats, unit));
        studio.play_to_beat(10);
        studio.play(0.1);
        studio.enter(beat);
        // The first one counts.
        studio.enter(30);
        studio.play_to(1);
        let ticks = studio.ticks().len() - 1;
        let played = ticks / (96 / usize::from(unit)) + 1;
        assert_eq!(played, want, "{beat} in {beats}/{unit}");
    }
}

#[test]
fn a_first_chord_can_be_known_before_the_first_tick() {
    let mut studio = listening(tempo(120.0, 4, 4));
    assert_eq!(studio.state().state, Phase::Starting);
    studio.enter(1);
    studio.play_to(1);
    assert_eq!(studio.ticks().len(), 4 * 24 + 1);
}

#[test]
fn an_enter_changes_no_other_start() {
    let mut studio = Studio::new(256);
    studio.enter(3);
    assert_eq!(studio.state(), State::default());
    studio.start("r1", tempo(120.0, 4, 4));
    studio.enter(3);
    studio.play_to(2);
    studio.enter(3);
    studio.play_to(3);
    assert_eq!(studio.ticks().len(), 3 * 96 + 1);

    let mut studio = listening(tempo(120.0, 4, 4));
    let run = "r2".into();
    studio.command(Command::Enter { run, beat: 3 });
    studio.play(5.0);
    assert!(studio.beat() > Some(8));
}

#[test]
fn a_stop_ends_the_count_in_with_the_beat_unless_it_is_now() {
    for now in [false, true] {
        let mut studio = listening(tempo(120.0, 4, 4));
        studio.play_to_beat(5);
        studio.play(0.1);
        studio.command(Command::Stop { now });
        studio.play(1.0);
        let state = studio.state();
        assert_eq!((state.state, state.reason), (Phase::Stopped, None));
        assert_eq!(state.listening, None);
        let ticks = studio.ticks().len();
        assert_eq!((ticks.div_ceil(24), ticks == 5 * 24), (5, !now));
        assert_eq!(studio.bytes().last(), Some(&STOP));
        assert!(matches!(
            state.changes[..],
            [Entry::Change(_), Entry::End(_)]
        ));
    }
}

#[test]
fn another_tempo_counts_from_the_next_beat_and_another_meter_is_for_the_first_bar() {
    let mut studio = listening(tempo(120.0, 4, 4));
    studio.play_to_beat(3);
    studio.command(Command::Change {
        tempo: tempo(90.0, 4, 4),
    });
    studio.play_to_beat(5);
    assert_eq!(studio.state().tempo, Some(tempo(90.0, 4, 4)));
    studio.command(Command::Change {
        tempo: tempo(90.0, 3, 4),
    });
    studio.play_to_beat(7);
    assert_eq!(studio.state().tempo, Some(tempo(90.0, 3, 4)));
    studio.enter(10);
    studio.play_to(2);
    let want = [
        (0, 1, 120.0, 1, true),
        (0, 4, 90.0, 1, true),
        (0, 6, 90.0, 1, true),
        (1, 1, 90.0, 3, false),
    ];
    assert_eq!(studio.places(), want);
    assert_eq!(studio.ticks().len(), (9 + 3) * 24 + 1);
    let marks = [bar(0, (1, 4)).repeat(9), bar(1, (3, 4))].concat();
    assert!(studio.clock_bytes().starts_with(&marks));
    let frames = promised(&studio.changes(), studio.ticks().len());
    for (at, frame) in studio.ticks().iter().zip(frames) {
        assert!((*at as f64 - time(frame)).abs() < 101_000.0);
    }
}

#[test]
fn a_new_clock_of_the_sink_moves_no_beat_of_the_count_in() {
    let mut studio = listening(tempo(120.0, 4, 4));
    studio.play_to_beat(3);
    (studio.clock_id, studio.offset) = (2, 9_000_000);
    studio.play_to_beat(6);
    studio.enter(9);
    studio.play_to(1);
    let changes = studio.changes();
    let clocks: Vec<_> = changes.iter().map(|c| (c.bar, c.new_clock)).collect();
    assert_eq!(clocks, [(0, false), (0, true), (1, false)]);
    for pair in studio.ticks().windows(2) {
        let off = (pair[1] - pair[0]) as f64 - 1e9 / 48.0;
        assert!(off.abs() < 100_000.0, "{off}");
    }
}

#[test]
fn a_clock_that_nobody_plays_to_stops_after_an_hour() {
    let mut studio = listening(tempo(40.0, 4, 4));
    studio.play(3_599.0);
    assert_eq!(studio.state().state, Phase::Running);
    studio.play(3.0);
    let state = studio.state();
    let reason = Some(Reason::NobodyPlayed);
    assert_eq!((state.state, state.reason), (Phase::Stopped, reason));
    assert_eq!(
        state.message.unwrap(),
        "Nobody played the first chord of the loop for an hour"
    );
    assert_eq!(studio.bytes().last(), Some(&STOP));
}
