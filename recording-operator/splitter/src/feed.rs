//! Moves the song from the phone to the desk, and from the desk to the two
//! nodes that it goes out to.
//!
//! This thread stays about 80 ms ahead of what goes out. A key is heard
//! after that time, and the thread can be late by most of it.

use std::collections::VecDeque;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, Instant};

use playback::client::Trouble;

use crate::align::{Align, Played};
use crate::desk::{Desk, Late, Loading, Look};
use crate::gains::Gains;
use crate::model::Model;
use crate::ring::{Block, InletReader, OutletWriter};
use crate::state::{Board, Condition, Line, Part, Sides, to_dbfs};
use crate::time::{milliseconds, monotonic};

/// How far the feeder is ahead of the Sink.
pub const CUSHION: Duration = Duration::from_millis(80);

/// How long the splitter plays nothing after its start, unless someone says
/// before that which parts are out. Without this, a restart would let a
/// voice through that a player had turned off.
const SILENT_START: Duration = Duration::from_secs(10);

/// The shortest time between two lines of the state.
const SHORTEST: Duration = Duration::from_millis(50);

/// The longest time between two lines.
pub const LONGEST: Duration = Duration::from_secs(1);

/// How long a song can pause and still count as playing.
const REST: Duration = Duration::from_secs(2);

/// The longest gap in what arrives that becomes silence of the same length.
/// After a longer one, the clock has started again.
const LONGEST_GAP: Duration = Duration::from_secs(1);

/// Which parts are out.
#[derive(Clone)]
pub struct Without {
    names: Arc<[String]>,
    /// `None` until someone has said it.
    out: Arc<Mutex<Option<Vec<bool>>>>,
}

impl Without {
    pub fn new(model: &Model) -> Self {
        Self {
            names: model.parts.iter().map(|part| part.name.clone()).collect(),
            out: Arc::default(),
        }
    }

    /// Takes these parts out, and brings all others back.
    pub fn set(&self, names: &[String]) -> Result<(), String> {
        if let Some(unknown) = names.iter().find(|name| !self.names.contains(name)) {
            return Err(format!(
                "got part {unknown:?}, want some of {}",
                self.names.join(", ")
            ));
        }
        let out = self.names.iter().map(|name| names.contains(name)).collect();
        *self.out.lock().unwrap_or_else(PoisonError::into_inner) = Some(out);
        Ok(())
    }

    fn get(&self) -> Option<Vec<bool>> {
        self.out
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }
}

/// The feeder's ends of the rings.
pub struct Ends {
    pub phone: InletReader,
    /// What a player hears.
    pub sink: OutletWriter,
    /// The whole song and every part, for a recorder.
    pub node: OutletWriter,
    /// What the Sink played.
    pub played: rtrb::Consumer<Played>,
}

/// The highest samples of something that goes out at a time.
struct Peaks {
    /// The end of it, in frames that went out.
    until: u64,
    /// The song's channels, those of what is heard, and then the parts.
    highest: Vec<f32>,
}

pub struct Feeder {
    model: Model,
    ends: Ends,
    desk: Desk,
    without: Without,
    trouble: Trouble,
    board: Board,
    gains: Gains,
    align: Align,
    started: Instant,
    /// The rate of the song and the cushion, in frames.
    rate: u32,
    last: Option<Block>,
    /// The frames that went out.
    sent: u64,
    /// What the player doesn't hear yet, the oldest first.
    coming: VecDeque<Peaks>,
    /// The highest samples since the last line.
    highest: Vec<f32>,
    /// The same for what arrives while people hear the phone itself, which is
    /// then the song.
    arrived: [f32; 2],
    /// When a player last heard a sound, and when one last waited.
    sounded: Option<Instant>,
    waited: Option<Instant>,
    said: Option<(Instant, Line)>,
    /// How many jumps the log has.
    jumps: u64,
}

impl Feeder {
    pub fn new(
        model: Model,
        ends: Ends,
        desk: Desk,
        (without, trouble, board): (Without, Trouble, Board),
        rate: u32,
        now: Instant,
    ) -> Self {
        Self {
            gains: Gains::new(model.parts.len(), rate),
            highest: vec![0.0; 4 + model.parts.len()],
            arrived: [0.0; 2],
            model,
            ends,
            desk,
            without,
            trouble,
            board,
            align: Align::default(),
            started: now,
            rate,
            last: None,
            sent: 0,
            coming: VecDeque::new(),
            sounded: None,
            waited: None,
            said: None,
            jumps: 0,
        }
    }

    /// Runs for as long as the process does.
    pub fn run(mut self) {
        loop {
            self.turn(Instant::now());
            // While no audio arrives, the state still has to.
            self.ends.phone.wait(LONGEST / 2);
        }
    }

    /// Handles everything that has arrived.
    pub fn turn(&mut self, now: Instant) {
        let out = self.without.get();
        if let Some(out) = &out {
            self.gains.take(out);
        }
        let is_open = out.is_some() || now.duration_since(self.started) >= SILENT_START;
        if is_open {
            self.gains.open();
        }
        let mut samples = Vec::new();
        while let Some(block) = self.ends.phone.pop(&mut samples) {
            self.block(&block, &mut samples, now);
        }
        while let Ok(played) = self.ends.played.pop() {
            if let Some(last) = &self.last {
                self.align.observe(played, &last.reading);
            }
        }
        self.say(&out.unwrap_or_default(), is_open, now);
        let jumps = self.ends.sink.jumps();
        if jumps != self.jumps {
            self.jumps = jumps;
            eprintln!(
                "splitter: the sound to the Sink stopped or jumped, {jumps} times since the start: a thread was late, or a clock stood still"
            );
        }
    }

    fn frames(&self, time: Duration) -> u64 {
        (time.as_secs_f64() * f64::from(self.rate)) as u64
    }

    fn block(&mut self, block: &Block, samples: &mut Vec<f32>, now: Instant) {
        let reading = block.reading;
        if reading.rate != self.rate {
            self.rate = reading.rate;
            self.desk.change_rate(self.rate);
            self.gains.change_rate(self.rate);
            self.last = None;
            self.align.reset();
        }
        if let Some(last) = self.last {
            // The time and not the position, which starts again with another
            // clock. A feeder that was late itself sees no gap here.
            let since = reading.nanoseconds.saturating_sub(last.reading.nanoseconds);
            if Duration::from_nanos(since) > LONGEST_GAP {
                self.desk.start_over();
            }
            let expected = last.reading.position + u64::from(last.frames);
            match reading.position.checked_sub(expected) {
                Some(0) if reading.clock_id == last.reading.clock_id => {}
                // Without the missing frames as silence, everything after
                // them would be too early.
                Some(gap)
                    if reading.clock_id == last.reading.clock_id
                        && gap <= self.frames(LONGEST_GAP) =>
                {
                    samples.splice(0..0, std::iter::repeat_n(0.0, 2 * gap as usize));
                }
                _ => self.align.reset(),
            }
        }
        self.last = Some(*block);
        self.desk.hear(samples);
        if self.desk.look().direct {
            for frame in samples.as_chunks::<2>().0 {
                for (highest, sample) in self.arrived.iter_mut().zip(frame) {
                    *highest = highest.max(sample.abs());
                }
            }
        }

        let frames = samples.len() / 2;
        let (mut all, mut heard) = (Vec::new(), Vec::new());
        self.desk.play(frames, &mut all);
        self.gains.mix(&all, &mut heard);
        self.ends.sink.push(self.sent, &heard);
        let end = reading.position + u64::from(block.frames);
        let guess = end + self.frames(CUSHION) - frames as u64;
        let position = self.align.position(self.sent, guess);
        self.ends.node.push(position, &all);

        self.sent += frames as u64;
        self.coming.push_back(Peaks {
            until: self.sent,
            highest: self.measure(&all, &heard),
        });
        let audible = self.sent.saturating_sub(self.frames(CUSHION));
        while let Some(peaks) = self.coming.pop_front_if(|peaks| peaks.until <= audible) {
            for (highest, peak) in self.highest.iter_mut().zip(&peaks.highest) {
                *highest = highest.max(*peak);
            }
            if peaks.highest[0].max(peaks.highest[1]) > self.desk.silence() {
                self.sounded = Some(now);
            }
        }
    }

    fn measure(&self, all: &[f32], heard: &[f32]) -> Vec<f32> {
        let mut highest = vec![0.0f32; self.highest.len()];
        for frame in heard.as_chunks::<2>().0 {
            highest[2] = highest[2].max(frame[0].abs());
            highest[3] = highest[3].max(frame[1].abs());
        }
        for frame in all.chunks_exact(2 + 2 * self.model.parts.len()) {
            highest[0] = highest[0].max(frame[0].abs());
            highest[1] = highest[1].max(frame[1].abs());
            for (highest, part) in highest[4..].iter_mut().zip(frame[2..].as_chunks::<2>().0) {
                *highest = highest.max(part[0].abs()).max(part[1].abs());
            }
        }
        highest
    }

    /// Publishes a line, when it's time for one.
    fn say(&mut self, out: &[bool], is_open: bool, now: Instant) {
        let since = self.said.as_ref().map(|(at, _)| now.duration_since(*at));
        if since.is_some_and(|since| since < SHORTEST) {
            return;
        }
        let look = self.desk.look();
        if look.coming {
            self.waited = Some(now);
        }
        if look.direct {
            // The end of the song is still on the way to the Sink. It isn't news,
            // and it says nothing about the next song.
            self.waited = None;
            self.highest.fill(0.0);
        }
        let (state, message) = self.condition(&look, is_open, now);
        if state == Condition::Direct {
            self.highest[..2].copy_from_slice(&self.arrived);
        }
        let peaks: Vec<Option<f64>> = self.highest.iter().copied().map(to_dbfs).collect();
        let sides = |at: usize| Sides {
            left: peaks[at],
            right: peaks[at + 1],
        };
        let parts = self
            .model
            .parts
            .iter()
            .enumerate()
            .map(|(index, part)| Part {
                name: part.name.clone(),
                key: part.key.clone(),
                peak: peaks[4 + index],
                out: out.get(index).copied().unwrap_or(false),
            });
        let delay = match state {
            Condition::Starting => Some(look.delay.unwrap_or(look.expected)),
            Condition::Playing => look.delay,
            _ => None,
        };
        let line = Line {
            now: milliseconds(monotonic()),
            // The cushion is a part of what a player waits for.
            delay: delay.map(|delay| ((delay + CUSHION.as_secs_f64()) * 10.0).round() / 10.0),
            model: Some(self.model.name.clone()),
            parts: parts.collect(),
            song: sides(0),
            heard: sides(2),
            ..Line::quiet(state, message)
        };
        if let Some((_, last)) = &self.said
            && since.is_some_and(|since| since < LONGEST)
            && line.says_no_more_than(last)
        {
            return;
        }
        self.highest.fill(0.0);
        self.arrived.fill(0.0);
        self.said = Some((now, line.clone()));
        self.board.publish(line);
    }

    fn condition(&self, look: &Look, is_open: bool, now: Instant) -> (Condition, Option<String>) {
        if let Loading::Failed(error) = &look.model {
            return (Condition::Failed, Some(error.clone()));
        }
        if let Some(trouble) = self.trouble.get() {
            return (Condition::Failed, Some(trouble));
        }
        if look.model == Loading::Loading {
            return (Condition::Loading, Some("The model is loading".into()));
        }
        if look.direct {
            return (Condition::Direct, None);
        }
        let is_recent = |at: Option<Instant>| at.is_some_and(|at| now.duration_since(at) < REST);
        // Without a delay, the last sound was of the song before.
        let is_playing = look.delay.is_some() && is_recent(self.sounded);
        let is_coming = is_recent(self.waited);
        if let Some(late) = look.late.filter(|_| is_coming) {
            let message = match late {
                Late::Waiting => "The machine was too slow, and the song waits for the next step",
                Late::Skipped => {
                    "The machine is too slow for the model, and a part of the song is lost"
                }
            };
            return (Condition::Late, Some(message.into()));
        }
        if !is_open && is_coming {
            let message = "The splitter waits to hear which parts are out";
            return (Condition::Starting, Some(message.into()));
        }
        // The step is done, and its sound is still on the way to the Sink.
        if let Some((_, last)) = &self.said
            && last.state == Condition::Late
            && is_coming
            && !is_playing
        {
            return (last.state, last.message.clone());
        }
        match (is_playing, is_coming) {
            (true, _) => (Condition::Playing, None),
            (false, true) => (Condition::Starting, None),
            (false, false) => (Condition::Silent, None),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::model;
    use crate::ring::{self, InletWriter, OutletReader, Reading};
    use crate::work::{Splitter, Worker};

    const RATE: u32 = 8_000;
    const BLOCK: u64 = 160;

    /// A model whose first part is half of the song, and the rest silence.
    struct Half;

    impl Splitter for Half {
        fn split(&mut self, mix: &[f32], parts: &mut [f32]) -> Result<(), String> {
            parts.fill(0.0);
            for (part, mix) in parts.iter_mut().zip(mix) {
                *part = mix * 0.5;
            }
            Ok(())
        }
    }

    /// A Source and a Sink on one card, whose clocks started at different
    /// times. Steps take no time here.
    struct Rig {
        feeder: Feeder,
        worker: Worker<Half>,
        desk: Desk,
        without: Without,
        trouble: Trouble,
        board: Board,
        phone: InletWriter,
        sink: OutletReader,
        node: OutletReader,
        played: rtrb::Producer<Played>,
        now: Instant,
        position: u64,
        clock: u64,
        /// How many steps ran.
        steps: usize,
        heard: Vec<f32>,
        saved: Vec<[f32; 14]>,
    }

    fn rig() -> Rig {
        let mut model = model::tests::example();
        (model.sample_rate, model.window) = (RATE, 62_400);
        let (phone, phone_reader) = ring::inlet(RATE as usize).unwrap();
        let (sink_writer, sink) = ring::outlet(2, RATE as usize);
        let (node_writer, node) = ring::outlet(14, RATE as usize);
        let (played, played_reader) = rtrb::RingBuffer::new(64);
        let ends = Ends {
            phone: phone_reader,
            sink: sink_writer,
            node: node_writer,
            played: played_reader,
        };
        let desk = Desk::new(RATE, model.window_seconds(), 6, 1e-3);
        let (without, trouble) = (Without::new(&model), Trouble::new("splitter", ""));
        let board = Board::default();
        let worker = Worker::new(desk.clone(), Half, (RATE, model.window), 6);
        let now = Instant::now();
        let shared = (without.clone(), trouble.clone(), board.clone());
        Rig {
            feeder: Feeder::new(model, ends, desk.clone(), shared, RATE, now),
            worker,
            desk,
            without,
            trouble,
            board,
            phone,
            sink,
            node,
            played,
            now,
            position: 1_000_000,
            clock: 1_000_000_000,
            steps: 0,
            heard: Vec::new(),
            saved: Vec::new(),
        }
    }

    fn music(frame: u64) -> f32 {
        0.1 + 0.4 * ((frame * 7_919) % 100_003) as f32 / 100_003.0
    }

    impl Rig {
        fn load(&self) {
            self.desk.loaded(Duration::ZERO);
        }

        fn put(&self, names: &[&str]) -> Result<(), String> {
            let names: Vec<String> = names.iter().map(|name| (*name).to_owned()).collect();
            self.without.set(&names)
        }

        fn run(&mut self, seconds: f64, song: impl Fn(u64) -> f32) {
            let blocks = (seconds * f64::from(RATE)) as u64 / BLOCK;
            for _ in 0..blocks {
                self.now += Duration::from_millis(20);
                let reading = Reading {
                    clock_id: 1,
                    position: self.position,
                    rate: RATE,
                    nanoseconds: self.clock,
                    ..Reading::default()
                };
                let left: Vec<f32> = (self.position..self.position + BLOCK).map(&song).collect();
                self.phone.push(reading, &left, &left);
                self.feeder.turn(self.now);
                while let Some(step) = self.desk.next_step(Duration::ZERO) {
                    let parts = self.worker.split(&step).unwrap();
                    self.desk.finish(&step, parts.as_deref(), None);
                    self.steps += 1;
                }
                self.take();
                self.position += BLOCK;
                self.clock += 20_000_000;
            }
        }

        /// The two callbacks of a cycle.
        fn take(&mut self) {
            let mut heard = [0.0; BLOCK as usize];
            let first = self.sink.pull_next(BLOCK as usize, 640, |done, part| {
                for (index, frame) in part.as_chunks::<2>().0.iter().enumerate() {
                    heard[done + index] = frame[0];
                }
            });
            if let Some(frame) = first {
                let nanoseconds = self.clock;
                let _ = self.played.push(Played { frame, nanoseconds });
            }
            self.heard.extend(heard);
            let mut saved = [[0.0; 14]; BLOCK as usize];
            self.node
                .pull_at(self.position, BLOCK as usize, 16_000, |done, part| {
                    for (index, frame) in part.as_chunks::<14>().0.iter().enumerate() {
                        saved[done + index] = *frame;
                    }
                });
            self.saved.extend(saved);
        }

        fn line(&self) -> Line {
            self.board.next(&mut 0, Duration::ZERO).unwrap()
        }

        fn state(&self) -> (Condition, Option<String>) {
            let line = self.line();
            (line.state, line.message)
        }
    }

    #[test]
    fn with_nothing_out_the_player_hears_the_song_and_the_recorder_gets_it_at_that_time() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(20.0, music);
        let last = rig.heard.len() - 40_000;
        let heard = &rig.heard[last..];
        let delay = (0..80_000)
            .find(|delay| heard[0] == music(1_000_000 + last as u64 - delay))
            .unwrap();
        for (index, sample) in heard.iter().enumerate() {
            assert_eq!(
                *sample,
                music(1_000_000 + last as u64 + index as u64 - delay)
            );
            let saved = rig.saved[last + index];
            assert_eq!((saved[0], saved[1]), (*sample, *sample), "frame {index}");
            assert!((saved[2] - sample * 0.5).abs() < 1e-6);
            assert_eq!(saved[4..], [0.0; 10]);
        }
        let line = rig.line();
        let seconds = delay as f64 / f64::from(RATE);
        assert!((line.delay.unwrap() - seconds).abs() < 0.1, "{seconds}");
        assert_eq!(line.state, Condition::Playing);
    }

    #[test]
    fn a_part_that_is_out_is_missing_for_the_player_and_not_for_the_recorder() {
        let mut rig = rig();
        rig.load();
        rig.put(&["drums"]).unwrap();
        rig.run(12.0, |_| 0.5);
        let last = rig.heard.len() - 1;
        assert!((rig.heard[last] - 0.25).abs() < 1e-6);
        assert_eq!((rig.saved[last][0], rig.saved[last][2]), (0.5, 0.25));
        let line = rig.line();
        assert_eq!((line.song.left, line.heard.left), (Some(-6.0), Some(-12.0)));
        let drums = &line.parts[0];
        assert_eq!((drums.peak, drums.out), (Some(-12.0), true));
        assert_eq!((line.parts[1].peak, line.parts[1].out), (None, false));
    }

    #[test]
    fn an_unknown_part_changes_nothing() {
        let rig = rig();
        rig.put(&["vocals"]).unwrap();
        let error = rig.put(&["drums", "Vocals"]).unwrap_err();
        assert!(error.starts_with("got part \"Vocals\", want some of drums, bass"));
        assert_eq!(
            rig.without.get().unwrap(),
            [false, false, false, true, false, false]
        );
    }

    #[test]
    fn nothing_is_heard_until_someone_says_which_parts_are_out_or_for_ten_seconds() {
        let mut rig = rig();
        rig.load();
        rig.run(9.9, |_| 0.5);
        assert!(rig.heard.iter().all(|sample| *sample == 0.0));
        let (state, message) = rig.state();
        assert_eq!(state, Condition::Starting);
        assert!(message.unwrap().contains("which parts are out"));
        rig.run(1.0, |_| 0.5);
        assert_eq!(rig.heard.last(), Some(&0.5));
    }

    #[test]
    fn the_state_follows_the_song() {
        let mut rig = rig();
        rig.put(&[]).unwrap();
        rig.run(1.0, |_| 0.0);
        assert_eq!(rig.state().0, Condition::Loading);
        rig.load();
        rig.run(8.0, |_| 0.0);
        assert_eq!(rig.state(), (Condition::Silent, None));
        rig.run(1.0, |_| 0.5);
        assert_eq!(rig.state(), (Condition::Starting, None));
        rig.run(6.0, |_| 0.5);
        assert_eq!(rig.state(), (Condition::Playing, None));
        rig.run(8.0, |_| 0.0);
        assert_eq!(rig.state(), (Condition::Silent, None));
        rig.trouble.set(Some("PipeWire has no node named x".into()));
        rig.run(0.1, |_| 0.0);
        let want = Some("PipeWire has no node named x".to_owned());
        assert_eq!(rig.state(), (Condition::Failed, want));
        rig.desk
            .set_model(Loading::Failed("reading the model".into()));
        rig.run(0.1, |_| 0.0);
        assert_eq!(
            rig.state(),
            (Condition::Failed, Some("reading the model".into()))
        );
    }

    #[test]
    fn a_song_that_had_to_wait_is_late() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(10.0, music);
        // The thread that splits is stuck.
        for _ in 0..500 {
            rig.now += Duration::from_millis(20);
            let reading = Reading {
                clock_id: 1,
                position: rig.position,
                rate: RATE,
                nanoseconds: rig.clock,
                ..Reading::default()
            };
            rig.phone.push(reading, &[0.5; 160], &[0.5; 160]);
            rig.feeder.turn(rig.now);
            rig.position += BLOCK;
        }
        assert_eq!(rig.state().0, Condition::Late);
        for _ in 0..1_000 {
            rig.position += BLOCK;
            let reading = Reading {
                clock_id: 1,
                position: rig.position,
                rate: RATE,
                nanoseconds: rig.clock,
                ..Reading::default()
            };
            rig.phone.push(reading, &[0.5; 160], &[0.5; 160]);
            rig.feeder.turn(rig.now);
        }
        rig.now += Duration::from_secs(1);
        rig.feeder.turn(rig.now);
        assert!(rig.state().1.unwrap().contains("is lost"));
    }

    impl Rig {
        /// Compares what is heard from a place on with the song from a moment on.
        /// It begins with a fade.
        fn assert_heard(&self, from: usize, moment: u64) {
            let begins = self.heard[from..].iter().position(|sample| *sample != 0.0);
            let heard = &self.heard[from + begins.expect("the song")..];
            for (index, sample) in heard.iter().enumerate() {
                let fade = ((index + 1) as f32 / 401.0).min(1.0);
                let want = music(moment + index as u64) * fade;
                assert!(
                    (sample - want).abs() < 1e-4,
                    "{sample}, not {want}: {index}"
                );
            }
        }
    }

    /// The frames until a request is heard: what the rings have, and a fade.
    const HEARD: usize = 640 + 400 + 2 * BLOCK as usize;

    #[test]
    fn after_the_phone_was_heard_directly_the_song_goes_on_from_that_moment() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(12.0, music);
        assert_eq!(rig.state().0, Condition::Playing);
        let (steps, from) = (rig.steps, rig.heard.len());

        rig.desk.set_direct(true);
        rig.run(7.0, music);
        assert!(
            rig.heard[from + HEARD..]
                .iter()
                .all(|sample| *sample == 0.0)
        );
        assert_eq!(rig.steps, steps);
        let line = rig.line();
        let quiet = Line::quiet(Condition::Direct, None);
        assert_eq!(
            (line.state, line.message, line.delay),
            (quiet.state, None, None)
        );
        assert_eq!(line.heard, quiet.heard);
        assert!(line.parts.iter().all(|part| part.peak.is_none()));

        let (moment, from) = (rig.position, rig.heard.len());
        rig.desk.set_direct(false);
        rig.run(1.0, music);
        assert_eq!(rig.state(), (Condition::Starting, None));
        assert_eq!(rig.line().delay, Some(4.4));
        rig.run(12.0, music);
        assert_eq!(rig.state(), (Condition::Playing, None));
        rig.assert_heard(from, moment);
    }

    #[test]
    fn while_the_phone_is_heard_directly_the_song_has_the_peaks_that_arrive() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(12.0, |_| 0.25);
        rig.desk.set_direct(true);
        let song = |rig: &Rig| (rig.line().song.left, rig.line().song.right);
        rig.run(0.1, |_| 0.5);
        assert_eq!(song(&rig), (Some(-6.0), Some(-6.0)));

        let mut seen = 0;
        rig.board.next(&mut seen, Duration::ZERO);
        let mut lines = |rig: &mut Rig, sample: f32| {
            let before = seen;
            rig.run(3.0, |_| sample);
            rig.board.next(&mut seen, Duration::ZERO);
            seen - before
        };
        // A block is 20 ms long, so a line comes with every third one.
        assert_eq!(lines(&mut rig, 0.5), 50);
        assert!(lines(&mut rig, 0.00005) <= 5);
        assert_eq!(song(&rig), (None, None));
    }

    #[test]
    fn after_the_change_back_the_song_has_no_peak_of_the_phone() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.desk.set_direct(true);
        rig.run(1.0, |_| 0.5);
        let mut seen = 0;
        rig.board.next(&mut seen, Duration::ZERO);
        // The last of these blocks come after the last line.
        rig.run(0.1, |_| 0.5);
        rig.desk.set_direct(false);
        rig.run(1.0, |_| 0.5);
        // This client also missed lines from before the change.
        let line = rig.board.next(&mut seen, Duration::ZERO).unwrap();
        assert_eq!(
            (line.state, line.song),
            (Condition::Starting, Sides::default())
        );
        rig.desk.set_direct(true);
        rig.run(0.02, |_| 0.5);
        rig.desk.set_direct(false);
        for _ in 0..10 {
            rig.run(0.02, |_| 0.5);
            assert_eq!(
                rig.line().state == Condition::Direct,
                rig.line().song.left.is_some()
            );
        }
    }

    #[test]
    fn the_phone_can_be_heard_directly_before_the_model_is_loaded() {
        let mut rig = rig();
        rig.desk.set_direct(true);
        rig.put(&[]).unwrap();
        rig.run(1.0, music);
        assert_eq!(rig.state().0, Condition::Loading);
        rig.load();
        rig.run(12.0, music);
        assert_eq!(rig.state(), (Condition::Direct, None));
        assert_eq!(rig.steps, 0);
        assert!(rig.heard.iter().all(|sample| *sample == 0.0));
        let (moment, from) = (rig.position, rig.heard.len());
        rig.desk.set_direct(false);
        rig.run(10.0, music);
        rig.assert_heard(from, moment);
        rig.desk.set_direct(true);
        rig.trouble.set(Some("PipeWire has no node named x".into()));
        rig.run(0.1, music);
        assert_eq!(rig.state().0, Condition::Failed);
    }

    /// Somebody presses the key again and again. The end of the song still fades out,
    /// and only the last press counts.
    #[test]
    fn a_change_of_mode_that_is_taken_back_at_once_starts_over_and_never_clicks() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(12.0, |_| 0.5);
        let from = rig.heard.len();
        for direct in [true, false, true, false, true, false] {
            rig.desk.set_direct(direct);
            rig.run(0.02, |_| 0.5);
        }
        // Between two blocks of audio, too.
        rig.desk.set_direct(true);
        rig.desk.set_direct(false);
        let moment = rig.position;
        rig.run(0.1, music);
        assert_eq!(rig.state(), (Condition::Starting, None));
        rig.run(12.0, music);
        assert_eq!(rig.state(), (Condition::Playing, None));
        let end = from + HEARD;
        let edges = rig.heard[from..end].windows(2);
        let edge = edges
            .map(|pair| (pair[0] - pair[1]).abs())
            .fold(0.0, f32::max);
        assert!(edge < 0.5 / 400.0 + 1e-6, "an edge of {edge}");
        rig.assert_heard(end, moment);
    }

    #[test]
    fn a_part_that_goes_out_while_the_phone_is_heard_directly_is_never_heard() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(12.0, |_| 0.5);
        rig.desk.set_direct(true);
        rig.run(1.0, |_| 0.5);
        rig.put(&["drums"]).unwrap();
        rig.run(1.0, |_| 0.5);
        let parts = rig.line().parts;
        assert_eq!((parts[0].out, parts[1].out), (true, false));
        let from = rig.heard.len();
        rig.desk.set_direct(false);
        rig.run(10.0, |_| 0.5);
        let loudest = rig.heard[from..].iter().copied().fold(0.0, f32::max);
        assert!((loudest - 0.25).abs() < 1e-6, "{loudest}");
        assert!((rig.heard.last().unwrap() - 0.25).abs() < 1e-6);
    }

    /// `control` says the mode again after each new connection.
    #[test]
    fn the_same_mode_again_changes_nothing() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        let moment = rig.position;
        rig.run(8.0, music);
        rig.desk.set_direct(false);
        rig.run(8.0, music);
        rig.assert_heard(0, moment);
    }

    #[test]
    fn a_line_comes_every_second_in_silence_and_every_fifty_milliseconds_with_sound() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(5.0, |_| 0.0);
        let lines = |rig: &Rig| {
            let mut seen = 0;
            rig.board.next(&mut seen, Duration::ZERO);
            seen
        };
        let before = lines(&rig);
        rig.run(5.0, |_| 0.0);
        assert!((5..=6).contains(&(lines(&rig) - before)));
        rig.run(10.0, |_| 0.5);
        let before = lines(&rig);
        rig.run(3.0, |_| 0.5);
        // The blocks have 20 ms, so a line comes with every third one.
        assert!((49..=60).contains(&(lines(&rig) - before)));
    }

    #[test]
    fn a_short_gap_becomes_silence_and_another_clock_changes_nothing() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(10.0, music);
        rig.position += 80;
        rig.run(1.0, music);
        assert_eq!(rig.feeder.sent, 88_000 + 80);
        rig.position = 5;
        rig.run(10.0, |_| 0.25);
        assert_eq!(rig.feeder.sent, 168_000 + 80);
        assert_eq!(rig.heard.last(), Some(&0.25));
        assert_eq!(rig.saved.last().unwrap()[0], 0.25);
    }

    #[test]
    fn another_rate_starts_over() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(10.0, music);
        let reading = Reading {
            clock_id: 1,
            position: rig.position,
            rate: 2 * RATE,
            nanoseconds: rig.clock,
            ..Reading::default()
        };
        rig.phone.push(reading, &[0.5; 160], &[0.5; 160]);
        rig.now += Duration::from_secs(3);
        rig.feeder.turn(rig.now);
        assert_eq!(rig.state().0, Condition::Starting);
        // The delay that the song will have: a step takes no time here.
        assert_eq!(rig.line().delay, Some(4.4));
    }

    #[test]
    fn after_the_mixer_was_off_nothing_of_the_old_song_plays() {
        let mut rig = rig();
        rig.load();
        rig.put(&[]).unwrap();
        rig.run(20.0, |_| 0.5);
        rig.now += Duration::from_secs(3_600);
        rig.clock += 3_600_000_000_000;
        rig.position = 5;
        // The rings had 80 ms, which play out while the mixer turns off.
        let from = rig.heard.len() + 640;
        rig.run(20.0, |_| 0.0);
        assert!(rig.heard[from..].iter().all(|sample| *sample == 0.0));
        assert_eq!(rig.state(), (Condition::Silent, None));
    }
}
