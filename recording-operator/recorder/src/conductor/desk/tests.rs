use super::*;

use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex};

use crate::conductor::message::STOP;
use crate::player::tape::Bell;

mod listening;
mod loops;

const RATE: u32 = 48_000;
const SECOND: u64 = 1_000_000_000;

/// The time of a frame of a card that is 80 millionths too fast.
fn time(frame: u64) -> f64 {
    1e15 + frame as f64 * 1e9 / (f64::from(RATE) * 1.000_08)
}

/// What went out, and when.
type Sent = Arc<Mutex<Vec<(u64, Vec<u8>)>>>;

type Fault = Arc<Mutex<Option<io::ErrorKind>>>;

/// How many bytes still fit into the device when nobody takes them.
type Free = Arc<Mutex<Option<usize>>>;

struct Wire {
    now: Arc<AtomicU64>,
    sent: Sent,
    fault: Fault,
    free: Free,
}

impl Cable for Wire {
    fn send(&mut self, message: &[u8]) -> io::Result<()> {
        if let Some(fault) = *self.fault.lock().unwrap() {
            return Err(fault.into());
        }
        if let Some(free) = self.free.lock().unwrap().as_mut() {
            let left = free.checked_sub(message.len());
            *free = left.ok_or(io::ErrorKind::WouldBlock)?;
        }
        let now = self.now.load(Ordering::Relaxed);
        self.sent.lock().unwrap().push((now, message.to_vec()));
        Ok(())
    }

    fn stop(&mut self) {
        let _ = self.send(&[STOP]);
    }
}

/// A desk with a Sink and a MIDI device, on a clock that the test moves.
struct Studio {
    desk: Desk,
    now: Arc<AtomicU64>,
    /// When the desk wakes up, without a cycle.
    due: u64,
    commands: Inbox,
    readings: rtrb::Producer<Reading>,
    is_open: Arc<AtomicBool>,
    sent: Sent,
    fault: Fault,
    free: Free,
    trouble: Trouble,
    board: Board,
    /// The next cycle.
    frame: u64,
    cycle: u64,
    clock_id: u32,
    rate: u32,
    /// The position of the card's frame 0.
    offset: u64,
    /// The time that the card lost, in nanoseconds.
    lost: u64,
    is_plugged_in: bool,
}

impl Studio {
    fn new(cycle: u64) -> Self {
        let now = Arc::new(AtomicU64::new(time(0) as u64));
        let (sent, fault, free) = (Sent::default(), Fault::default(), Free::default());
        let is_open = Arc::new(AtomicBool::new(false));
        let commands = Inbox::new(Bell::new().unwrap());
        let (readings, heard) = rtrb::RingBuffer::new(1024);
        let (trouble, board) = (Trouble::new("conductor", "fine"), Board::default());
        let desk = Desk::new(Room {
            commands: commands.clone(),
            readings: heard,
            open: Box::new({
                let (now, sent) = (now.clone(), sent.clone());
                let (fault, free) = (Arc::clone(&fault), Arc::clone(&free));
                move || match *fault.lock().unwrap() {
                    Some(fault) => Err(fault.into()),
                    None => Ok(Box::new(Wire {
                        now: now.clone(),
                        sent: sent.clone(),
                        fault: fault.clone(),
                        free: free.clone(),
                    })),
                }
            }),
            stream: Box::new({
                let is_open = Arc::clone(&is_open);
                move |open| is_open.store(open, Ordering::Relaxed)
            }),
            trouble: trouble.clone(),
            board: board.clone(),
            sink: "mixer".into(),
        });
        Self {
            desk,
            now,
            due: 0,
            commands,
            readings,
            is_open,
            sent,
            fault,
            free,
            trouble,
            board,
            frame: 0,
            cycle,
            clock_id: 1,
            rate: RATE,
            offset: 0,
            lost: 0,
            is_plugged_in: true,
        }
    }

    fn now(&self) -> u64 {
        self.now.load(Ordering::Relaxed)
    }

    /// A thread wakes up 50 µs after the time that it asked for.
    fn turn(&mut self) {
        let rest = self.desk.turn(self.now()).min(Duration::from_secs(3_600));
        self.due = self.now() + rest.as_nanos() as u64 + 50_000;
    }

    fn command(&mut self, command: Command) {
        self.commands.send(command);
        self.turn();
    }

    fn start(&mut self, run: &str, tempo: Tempo) {
        let run = run.into();
        let listen = false;
        self.command(Command::Start { run, tempo, listen });
    }

    /// Lets the time pass. The desk wakes up for each cycle too.
    fn play(&mut self, seconds: f64) {
        let end = self.now() + (seconds * 1e9) as u64;
        loop {
            let cycle = time(self.frame) as u64 + self.lost;
            let next = cycle.min(self.due);
            if next > end {
                self.now.store(end, Ordering::Relaxed);
                return;
            }
            self.now.fetch_max(next, Ordering::Relaxed);
            if next == cycle {
                if self.is_plugged_in && self.is_open.load(Ordering::Relaxed) {
                    let reading = Reading {
                        clock_id: self.clock_id,
                        position: self.offset + self.frame * u64::from(self.rate) / u64::from(RATE),
                        rate: self.rate,
                        nanoseconds: cycle,
                        duration: self.cycle,
                        delay: 0,
                    };
                    self.readings.push(reading).unwrap();
                }
                self.frame += self.cycle;
            }
            self.turn();
        }
    }

    fn state(&self) -> State {
        State::clone(&self.board.newest().1)
    }

    /// The list without the ends.
    fn changes(&self) -> Vec<Change> {
        let entries = self.state().changes.into_iter();
        let change = |entry| match entry {
            Entry::Change(change) => Some(change),
            Entry::End(_) => None,
        };
        entries.filter_map(change).collect()
    }

    fn bar(&self) -> Option<i32> {
        self.state().bar.map(|bar| bar.number)
    }

    /// Lets the time pass until a bar begins.
    fn play_to(&mut self, bar: i32) {
        while self.bar() != Some(bar) {
            assert_eq!(self.state().reason, None);
            self.play(0.01);
        }
    }

    fn bytes(&self) -> Vec<u8> {
        let sent = self.sent.lock().unwrap();
        sent.iter().flat_map(|(_, bytes)| bytes.clone()).collect()
    }

    /// The times of the ticks.
    fn ticks(&self) -> Vec<u64> {
        let sent = self.sent.lock().unwrap();
        let ticks = sent.iter().filter(|(_, bytes)| bytes[0] == TICK);
        ticks.map(|(at, _)| *at).collect()
    }
}

fn tempo(beats_per_minute: f64, beats: u8, unit: u8) -> Tempo {
    Tempo {
        beats_per_minute,
        beats,
        unit,
    }
}

/// The frame of each tick that the state promises, which is how the operator
/// reads it: each change counts from its own position.
fn promised(changes: &[Change], count: usize) -> Vec<u64> {
    let mut frames: Vec<u64> = Vec::new();
    for (index, change) in changes.iter().enumerate() {
        let next = changes.get(index + 1).map_or(u64::MAX, |c| c.position);
        let ticks = change.tempo.beats_per_minute * f64::from(change.tempo.ticks());
        let of_change = (0..)
            .map(|tick| tick as f64 * 60.0 * f64::from(RATE) / ticks)
            .map(|frames| change.position + frames.round_ties_even() as u64);
        let left = count - frames.len();
        frames.extend(of_change.take_while(|frame| *frame < next).take(left));
    }
    frames
}

#[test]
fn every_tick_is_at_its_frame_for_a_thousand_bars_and_through_changes() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(97.0, 4, 4));
    for (bar, seconds, next) in [
        (100, 0.9, tempo(98.0, 4, 4)),
        (300, 1.3, tempo(133.7, 4, 4)),
        (500, 0.1, tempo(133.7, 3, 4)),
        (700, 0.7, tempo(200.0, 6, 8)),
        (900, 0.2, tempo(61.0, 4, 4)),
    ] {
        studio.play_to(bar);
        studio.play(seconds);
        studio.command(Command::Change { tempo: next });
    }
    studio.play_to(1_001);
    let state = studio.state();
    let changes = studio.changes();
    let places: Vec<_> = changes.iter().map(|c| (c.bar, c.beat)).collect();
    assert_eq!(
        places,
        [(0, 1), (100, 3), (300, 4), (501, 1), (701, 1), (901, 1)]
    );
    assert_eq!(state.tempo, Some(tempo(61.0, 4, 4)));

    let ticks = studio.ticks();
    let frames = promised(&changes, ticks.len());
    assert_eq!(
        frames.len(),
        101 * 96 + 200 * 96 + 200 * 96 + 200 * 72 + 200 * 72 + 100 * 96 + 1
    );
    let off = |(at, frame): (&u64, &u64)| *at as f64 - time(*frame);
    // The wait ends 50 µs late, the desk's clock is 40 µs behind a card that is
    // too fast, and half a frame takes 10 µs.
    let most = ticks
        .iter()
        .zip(&frames)
        .map(off)
        .fold(0.0, |most, off| off.abs().max(most));
    assert!(most < 101_000.0, "{most}");
}

#[test]
fn the_length_of_a_cycle_does_not_move_the_ticks() {
    for cycle in [64, 1024, 8192] {
        let mut studio = Studio::new(cycle);
        studio.start("r1", tempo(120.0, 4, 4));
        studio.play_to(20);
        let ticks = studio.ticks();
        let frames = promised(&studio.changes(), ticks.len());
        for (at, frame) in ticks.iter().zip(frames) {
            let off = *at as f64 - time(frame);
            assert!(off.abs() < 101_000.0, "cycle {cycle}: {off}");
        }
    }
}

#[test]
fn the_meter_and_the_number_come_before_each_bar_and_start_after_the_count_in() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(120.0, 2, 4));
    studio.play_to(2);
    studio.command(Command::Change {
        tempo: tempo(120.0, 6, 8),
    });
    studio.play_to(3);
    let bar = |number: u8, beats, unit| {
        let meter = [0xF0, 0x7F, 0x7F, 3, 2, 4, beats, unit, 96 >> unit, 8, 0xF7];
        let marker = [0xF0, 0x7F, 0x7F, 3, 1, number, 0, 0xF7];
        [&meter[..], &marker].concat()
    };
    let want = [
        bar(0, 2, 2),
        vec![TICK; 48],
        bar(1, 2, 2),
        vec![START],
        vec![TICK; 48],
        bar(2, 2, 2),
        vec![TICK; 48],
        bar(3, 6, 3),
        vec![TICK],
    ];
    assert_eq!(studio.bytes(), want.concat());
    // The first Bar Marker has a moment before its tick.
    let sent = studio.sent.lock().unwrap();
    assert!((19_000_000..22_000_000).contains(&(sent[1].0 - sent[0].0)));
}

#[test]
fn a_stop_waits_for_the_end_of_the_bar_unless_it_is_now() {
    for (now, bars) in [(false, 3), (true, 2)] {
        let mut studio = Studio::new(256);
        studio.start("r1", tempo(120.0, 4, 4));
        studio.play_to(2);
        studio.play(1.0);
        studio.command(Command::Stop { now });
        let want = if now { Phase::Stopped } else { Phase::Stopping };
        assert_eq!(studio.state().state, want);
        studio.play(3.0);
        let bytes = studio.bytes();
        assert_eq!(bytes.last(), Some(&STOP));
        let ticks = bytes.iter().filter(|byte| **byte == TICK).count();
        assert_eq!(ticks.div_ceil(96), 3);
        assert_eq!(ticks == 96 * bars, !now);
        let state = studio.state();
        assert_eq!((state.state, state.reason), (Phase::Stopped, None));
        assert!(!studio.is_open.load(Ordering::Relaxed));
        // The Stop is where the next bar would begin, and it has no marker.
        let sent = studio.sent.lock().unwrap();
        let end = sent.last().unwrap().0 as f64;
        let line = time(state.bar.unwrap().position + 96_000);
        assert_eq!((end - line).abs() < 100_000.0, !now);
        assert_eq!(sent[sent.len() - 2].1, [TICK]);
        // A reader that counts from the start gets the ticks that went out.
        let [Entry::Change(change), Entry::End(last)] = &state.changes[..] else {
            panic!("want a start and an end: {:?}", state.changes);
        };
        assert_eq!((last.run.as_str(), last.end), ("r1", true));
        assert!((last.nanoseconds as f64 - end).abs() < 100_000.0);
        let counted = (last.position - change.position).div_ceil(1_000);
        assert_eq!(counted as usize, ticks);
        assert_eq!(last.position - change.position == 1_000 * 96 * 3, !now);
    }
}

#[test]
fn a_run_starts_once_and_a_start_while_the_clock_runs_does_nothing() {
    let mut studio = Studio::new(256);
    studio.command(Command::Stop { now: false });
    studio.command(Command::Change {
        tempo: tempo(90.0, 4, 4),
    });
    assert_eq!(studio.state(), State::default());
    studio.start("r1", tempo(120.0, 4, 4));
    assert_eq!(studio.state().state, Phase::Starting);
    studio.command(Command::Change {
        tempo: tempo(90.0, 3, 4),
    });
    studio.play_to(1);
    studio.start("r2", tempo(200.0, 4, 4));
    studio.play_to(2);
    let state = studio.state();
    assert_eq!(state.tempo, Some(tempo(90.0, 3, 4)));
    assert_eq!((state.run.as_deref(), state.changes.len()), (Some("r1"), 1));
    studio.command(Command::Stop { now: true });
    studio.start("r1", tempo(120.0, 4, 4));
    studio.play(1.0);
    assert_eq!(studio.state().state, Phase::Stopped);
    studio.start("r3", tempo(60.0, 4, 4));
    studio.play(1.0);
    let changes = studio.changes();
    let runs: Vec<_> = changes.iter().map(|c| (c.run.as_str(), c.bar)).collect();
    assert_eq!(runs, [("r1", 0), ("r3", 0)]);
}

#[test]
fn a_stop_before_the_first_tick_sends_nothing() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(120.0, 4, 4));
    studio.play(0.1);
    studio.command(Command::Stop { now: false });
    studio.play(1.0);
    assert_eq!(
        (studio.bytes(), studio.state().state),
        (vec![], Phase::Stopped)
    );
    assert_eq!(studio.state().changes, []);
}

#[test]
fn a_start_that_cannot_begin_says_why_and_never_begins_later() {
    let mut studio = Studio::new(256);
    studio.is_plugged_in = false;
    studio.start("r1", tempo(120.0, 4, 4));
    studio.play(5.9);
    assert_eq!(studio.state().state, Phase::Starting);
    studio.play(0.2);
    let state = studio.state();
    assert_eq!(
        (state.state, state.reason),
        (Phase::Stopped, Some(Reason::SinkMissing))
    );
    assert_eq!(
        state.message.unwrap(),
        "The Sink mixer gave no clock for 6 seconds"
    );
    studio.is_plugged_in = true;
    studio.play(5.0);
    assert!(studio.bytes().is_empty());

    studio.is_plugged_in = false;
    studio
        .trouble
        .set(Some("PipeWire has no node named mixer".into()));
    studio.start("r2", tempo(120.0, 4, 4));
    studio.play(7.0);
    let message = studio.state().message;
    assert_eq!(message.unwrap(), "PipeWire has no node named mixer");

    *studio.fault.lock().unwrap() = Some(io::ErrorKind::NotFound);
    studio.start("r3", tempo(120.0, 4, 4));
    let state = studio.state();
    assert_eq!(
        (state.run.as_deref(), state.reason),
        (Some("r3"), Some(Reason::DeviceFailed))
    );
}

#[test]
fn a_fault_ends_the_clock_with_stop_and_says_what_happened() {
    let device = |fault| move |studio: &mut Studio| *studio.fault.lock().unwrap() = Some(fault);
    let gone = device(io::ErrorKind::NotFound);
    let full = device(io::ErrorKind::WouldBlock);
    type Break<'a> = &'a dyn Fn(&mut Studio);
    let faults: [(Break, Reason, bool); 5] = [
        (&gone, Reason::DeviceFailed, false),
        (&full, Reason::DeviceFull, false),
        (
            &|studio| studio.is_plugged_in = false,
            Reason::SinkLost,
            true,
        ),
        (
            &|studio| {
                studio.now.fetch_add(SECOND, Ordering::Relaxed);
            },
            Reason::Late,
            true,
        ),
        (
            &|studio| studio.desk.close(studio.now()),
            Reason::Ending,
            true,
        ),
    ];
    for (fault, reason, is_stopped) in faults {
        let mut studio = Studio::new(256);
        studio.start("r1", tempo(120.0, 4, 4));
        studio.play_to(1);
        fault(&mut studio);
        studio.play(0.55);
        let state = studio.state();
        assert_eq!((state.state, state.reason), (Phase::Stopped, Some(reason)));
        let message = state.message.unwrap();
        assert!(!message.is_empty());
        assert_eq!(message.contains("mixer"), reason == Reason::SinkLost);
        // The end is after each tick, and at the time of the machine.
        let Some(Entry::End(end)) = state.changes.last() else {
            panic!("{reason:?}: the last entry is {:?}", state.changes.last());
        };
        let last = *studio.ticks().last().unwrap() as f64;
        assert!(time(end.position) > last, "{reason:?}");
        assert!((end.nanoseconds as f64 - time(end.position)).abs() < 100_000.0);
        assert_eq!(
            studio.bytes().last() == Some(&STOP),
            is_stopped,
            "{reason:?}"
        );
        assert!(!studio.is_open.load(Ordering::Relaxed));
        // Another start works when the fault is gone.
        *studio.fault.lock().unwrap() = None;
        studio.is_plugged_in = true;
        studio.start("r2", tempo(120.0, 4, 4));
        studio.play(1.0);
        assert_eq!(studio.state().state, Phase::Running, "{reason:?}");
    }
}

/// A break in the sound, the changes that it leaves, and the rate after it.
struct Break {
    act: fn(&mut Studio),
    changes: usize,
    rate: u32,
}

#[test]
fn a_break_in_the_sound_moves_no_tick_and_the_next_beat_counts_from_the_new_clock() {
    let gap = |studio: &mut Studio, seconds| {
        studio.is_plugged_in = false;
        studio.play(seconds);
        studio.is_plugged_in = true;
    };
    let overrun = |studio: &mut Studio| studio.lost += 20_000_000;
    let device = |studio: &mut Studio| (studio.clock_id, studio.offset) = (2, 9_000_000);
    let rate = |studio: &mut Studio| studio.rate = 44_100;
    let breaks = [
        (
            Break {
                act: overrun,
                changes: 2,
                rate: RATE,
            },
            None,
        ),
        (
            Break {
                act: device,
                changes: 2,
                rate: RATE,
            },
            None,
        ),
        (
            Break {
                act: rate,
                changes: 2,
                rate: 44_100,
            },
            None,
        ),
        (
            Break {
                act: device,
                changes: 2,
                rate: RATE,
            },
            Some(0.45),
        ),
        // The same card goes on as if nothing had been.
        (
            Break {
                act: |_| {},
                changes: 1,
                rate: RATE,
            },
            Some(0.45),
        ),
    ];
    for (index, (of, missing)) in breaks.into_iter().enumerate() {
        let mut studio = Studio::new(256);
        studio.start("r1", tempo(120.0, 4, 4));
        studio.play_to(1);
        studio.play(0.13);
        (of.act)(&mut studio);
        if let Some(seconds) = missing {
            gap(&mut studio, seconds);
        }
        studio.play_to(5);

        let ticks = studio.ticks();
        assert_eq!(ticks.len(), 5 * 96 + 1, "break {index}");
        for pair in ticks.windows(2) {
            let off = (pair[1] - pair[0]) as f64 - 1e9 / 48.0;
            assert!(off.abs() < 100_000.0, "break {index}: {off}");
        }
        let state = studio.state();
        let changes = studio.changes();
        assert_eq!(changes.len(), of.changes, "break {index}");
        assert!(!changes[0].new_clock);
        let last = changes.last().unwrap();
        assert_eq!(
            (last.sample_rate, last.tempo),
            (of.rate, tempo(120.0, 4, 4))
        );
        if of.changes == 2 {
            assert!(last.new_clock && last.bar == 1 && last.beat > 1, "{last:?}");
        }
        // The first line of the bar 5 follows from that entry.
        let beats = (5 - last.bar) as u32 * 4 + 1 - last.beat;
        let bar = state.bar.unwrap();
        let expected = last.position + u64::from(beats * of.rate / 2);
        assert!(bar.position.abs_diff(expected) <= 1, "break {index}");
        let frame = (bar.position - studio.offset) * u64::from(RATE) / u64::from(of.rate);
        let off = bar.nanoseconds as f64 - time(frame) - studio.lost as f64;
        assert!(off.abs() < 100_000.0, "break {index}: {off}");
    }
}

#[test]
fn a_new_tempo_and_a_new_clock_can_come_together() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(40.0, 4, 4));
    studio.play_to(1);
    studio.lost = 5_000_000;
    studio.command(Command::Change {
        tempo: tempo(60.0, 4, 4),
    });
    studio.play_to(2);
    let changes = studio.changes();
    let places: Vec<_> = changes
        .iter()
        .map(|c| (c.bar, c.beat, c.new_clock, c.tempo.beats_per_minute))
        .collect();
    assert_eq!(places, [(0, 1, false, 40.0), (1, 2, true, 60.0)]);
}

#[test]
fn a_thread_that_has_a_lock_delays_no_tick_and_the_state_comes_after_it() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(120.0, 4, 4));
    studio.play_to(1);
    let (board, commands) = (studio.board.clone(), studio.commands.clone());
    let before = studio.ticks().len();
    // A bar has 96 ticks and takes 2 seconds.
    board.while_locked(|| studio.play(3.0));
    commands.while_locked(|| studio.play(1.0));
    assert_eq!(studio.ticks().len() - before, 192);
    assert_eq!(studio.bar(), Some(3));

    board.while_locked(|| studio.command(Command::Stop { now: true }));
    assert_eq!(studio.state().state, Phase::Running);
    studio.play(0.02);
    assert_eq!(studio.state().state, Phase::Stopped);
}

#[test]
fn the_last_state_waits_for_the_thread_that_has_the_lock() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(120.0, 4, 4));
    studio.play_to(1);
    let board = studio.board.clone();
    board.while_locked(|| studio.command(Command::Stop { now: true }));
    studio.desk.close(studio.now());
    assert_eq!(studio.state().state, Phase::Stopped);
}

#[test]
fn a_short_stall_loses_no_tick() {
    let mut studio = Studio::new(256);
    studio.start("r1", tempo(480.0, 2, 8));
    studio.play_to(1);
    // 0.39 seconds are more than a bar here.
    studio.now.fetch_add(390_000_000, Ordering::Relaxed);
    studio.play_to(4);
    let ticks = studio.ticks();
    assert_eq!(ticks.len(), 4 * 24 + 1);
    let frames = promised(&studio.changes(), ticks.len());
    assert!((ticks[96] as f64 - time(frames[96])).abs() < 100_000.0);
}

#[test]
fn the_state_keeps_the_last_thousand_changes() {
    let mut studio = Studio::new(1024);
    studio.start("r1", tempo(240.0, 4, 4));
    studio.play(0.5);
    for number in 0..1_005 {
        let next = tempo(200.0 + f64::from(number % 2), 4, 4);
        studio.command(Command::Change { tempo: next });
        studio.play(0.301);
    }
    let changes = studio.changes();
    assert_eq!(changes.len(), 1_000);
    assert_eq!(changes[999].tempo.beats_per_minute, 200.0);
    assert!(changes[0].bar > 0);
}
