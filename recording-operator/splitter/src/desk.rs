//! The song between the phone and the player: what has arrived, what is
//! split, and what has been played.
//!
//! Two threads use it. The feeder adds what arrives and takes what goes out,
//! and must never wait long. The thread that splits has a lower priority. So
//! each lock lasts for a small piece of audio, and never for a step.

use std::collections::VecDeque;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use crate::gains::Ramp;
use crate::song::Tape;
use crate::timing::{Step, Timing};

/// How many of the last steps say how long the next one can take.
const STEPS: usize = 8;

/// The most frames that move under one lock. The machine can stop the thread
/// that splits at any moment, also while it has the lock, and the feeder then
/// waits. The less time it has the lock, the less often that happens.
const PIECE: usize = 256;

/// A small difference between the delay and the one that the steps need
/// isn't worth a change.
const CLOSE_ENOUGH: Duration = Duration::from_millis(50);

/// What the state says about the song.
#[derive(Clone, Debug, PartialEq)]
pub struct Look {
    pub model: Loading,
    /// How far the player is behind the phone, in seconds. `None` until the
    /// first sound was played, and while it waits.
    pub delay: Option<f64>,
    /// How far the player has to be behind with the last steps.
    pub expected: f64,
    /// A step took too long, and the player waits for it.
    pub late: Option<Late>,
    /// There is sound that hasn't been played yet.
    pub coming: bool,
    /// People hear the phone itself, and the splitter rests.
    pub direct: bool,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Loading {
    Loading,
    Loaded,
    Failed(String),
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Late {
    /// The song goes on where it stopped.
    Waiting,
    /// A part of the song is lost, because too much of it was waiting.
    Skipped,
}

pub struct Live {
    timing: Timing,
    parts: usize,
    /// The highest sample that counts as silence.
    silence: f32,
    song: Tape,
    split: Tape,
    /// The end of what has arrived, in frames since the start.
    heard: u64,
    /// The start of the first piece. No step before it computed its frames.
    split_from: u64,
    /// The end of what is split.
    split_to: u64,
    /// The end of what has been played.
    played: u64,
    /// The end of the last sound that arrived.
    sound_to: u64,
    /// The frames without a sound that were played last.
    quiet: usize,
    waiting: bool,
    /// Fades the song out before it has to wait, and in after that.
    fade: Ramp,
    late: Option<Late>,
    model: Loading,
    steps: VecDeque<Duration>,
    /// People hear the phone itself. Nothing that arrives is split or played.
    direct: bool,
    /// The last frames of a song that ended because of that, faded out. They are
    /// apart from the song, so another one can begin before they are played.
    ending: VecDeque<f32>,
}

impl Live {
    /// `window` is how many seconds the model hears.
    fn new(rate: u32, window: f64, parts: usize, silence: f32) -> Self {
        let timing = Timing::new(rate, window);
        // A step reads the music before the piece that it splits.
        let frames = timing.most_behind + timing.window + timing.longest_hop;
        Self {
            timing,
            parts,
            silence,
            song: Tape::new(2, frames),
            split: Tape::new(2 * parts, frames),
            heard: 0,
            split_from: 0,
            split_to: 0,
            played: 0,
            sound_to: 0,
            quiet: 0,
            waiting: true,
            fade: Ramp { now: 0.0, to: 0.0 },
            late: None,
            model: Loading::Loading,
            steps: VecDeque::new(),
            direct: false,
            ending: VecDeque::new(),
        }
    }

    /// Adds what arrived: the left and the right sample of each frame.
    pub fn hear(&mut self, samples: &[f32]) {
        self.song.write(self.heard, samples);
        if let Some(last) = samples
            .iter()
            .rposition(|sample| sample.abs() > self.silence)
        {
            self.sound_to = self.heard + last as u64 / 2 + 1;
        }
        self.heard += samples.len() as u64 / 2;
        // Without a model, what is split already can still play to its end.
        let is_playing = !self.waiting && self.played < self.split_to;
        if self.direct || self.model != Loading::Loaded && !is_playing {
            self.start_over();
        } else if self.heard - self.played > self.timing.most_behind as u64 {
            self.start_over();
            self.late = Some(Late::Skipped);
        }
    }

    /// Drops what waits, and goes on with what arrives from now on.
    fn start_over(&mut self) {
        (self.split_from, self.split_to, self.played) = (self.heard, self.heard, self.heard);
        self.waiting = true;
    }

    /// Ends the song with a fade, or begins with what arrives from now on.
    fn set_direct(&mut self, direct: bool) {
        if direct == self.direct {
            return;
        }
        self.direct = direct;
        if !self.waiting {
            // The song fades out before the end of what is split.
            let ready = (self.split_to - self.played).min(self.timing.fade as u64);
            self.split_to = self.played + ready;
            let mut ending = Vec::new();
            self.play(ready as usize, &mut ending);
            self.ending = ending.into();
        }
        self.start_over();
        self.late = None;
    }

    /// How far behind the player has to be for the last steps.
    fn delay(&self) -> usize {
        let slowest = self.steps.iter().max().copied().unwrap_or_default();
        self.timing.delay(slowest)
    }

    /// Appends the next frames to `all`: the song, and then each part, with
    /// a left and a right sample each. What isn't split yet is silence.
    pub fn play(&mut self, frames: usize, all: &mut Vec<f32>) {
        let width = 2 + 2 * self.parts;
        let start = all.len();
        all.resize(start + frames * width, 0.0);
        let behind = (self.heard - self.played) as usize;
        let ready = (self.split_to - self.played) as usize;
        if self.waiting && behind >= self.delay() && ready >= self.timing.hop {
            self.waiting = false;
            self.late = None;
        }
        if self.waiting {
            self.fade.now = 0.0;
        }
        if self.waiting || self.hold() {
            self.quiet += frames;
            let count = self.ending.len().min(frames * width);
            for (sample, last) in all[start..].iter_mut().zip(self.ending.drain(..count)) {
                *sample = last;
            }
            return;
        }

        let ready = (self.split_to - self.played) as usize;
        let count = frames.min(ready);
        let all = &mut all[start..];
        self.song.visit(self.played, count, |done, part| {
            let frames = all[done * width..].chunks_exact_mut(width);
            for (frame, sample) in frames.zip(part.as_chunks::<2>().0) {
                frame[..2].copy_from_slice(sample);
            }
        });
        self.split.visit(self.played, count, |done, part| {
            let frames = all[done * width..].chunks_exact_mut(width);
            for (frame, sample) in frames.zip(part.chunks_exact(width - 2)) {
                frame[2..].copy_from_slice(sample);
            }
        });
        self.fade(&mut all[..count * width], ready);
        let end = &all[..count * width];
        let sound = end
            .chunks_exact(width)
            .rposition(|frame| frame[..2].iter().any(|sample| sample.abs() > self.silence));
        self.quiet = match sound {
            Some(last) => count - 1 - last,
            None => self.quiet + count,
        };
        self.played += count as u64;
        if count < frames {
            self.waiting = true;
            self.late = Some(Late::Waiting);
        }
    }

    /// Fades the song out over the last frames that are ready, and in when it
    /// goes on. `ready` is how many frames there are from the first one on.
    fn fade(&mut self, all: &mut [f32], ready: usize) {
        // The first and the last frame aren't quite silent, so no frame of
        // the song is lost.
        let slope = 1.0 / (self.timing.fade + 1) as f32;
        for (index, frame) in all.chunks_exact_mut(2 + 2 * self.parts).enumerate() {
            let is_ending = ready - index <= self.timing.fade;
            self.fade.to = if is_ending { 0.0 } else { 1.0 };
            self.fade.advance(slope);
            if self.fade.now < 1.0 {
                for sample in frame {
                    *sample *= self.fade.now;
                }
            }
        }
    }

    /// Moves the delay to what the steps need, while the song is silent.
    /// Returns whether to play silence and stay where the song is.
    fn hold(&mut self) -> bool {
        let ready = (self.split_to - self.played) as usize;
        let next = self.song.quiet(self.played, ready, self.silence);
        if next == 0 || self.quiet + next < self.timing.pause {
            return false;
        }
        let behind = (self.heard - self.played) as usize;
        let want = self.delay();
        let close = self.timing.frames(CLOSE_ENOUGH);
        if behind > want + close {
            let skipped = (behind - want).min(next);
            self.played += skipped as u64;
            self.quiet += skipped;
        }
        behind + close < want
    }

    /// Whether a step is the one that the song waits for. It isn't when the
    /// song went on without it.
    fn is_current(&self, step: &Step) -> bool {
        step.timing == self.timing && step.from == self.split_to
    }
}

/// The song, shared by its two threads.
#[derive(Clone)]
pub struct Desk(Arc<Shared>);

struct Shared {
    live: Mutex<Live>,
    /// More of the song arrived.
    arrived: Condvar,
    window: f64,
    silence: f32,
}

impl Desk {
    /// `window` is how many seconds the model hears, and `silence` the
    /// highest sample that counts as silence.
    pub fn new(rate: u32, window: f64, parts: usize, silence: f32) -> Self {
        Self(Arc::new(Shared {
            live: Mutex::new(Live::new(rate, window, parts, silence)),
            arrived: Condvar::new(),
            window,
            silence,
        }))
    }

    fn lock(&self) -> MutexGuard<'_, Live> {
        self.0.live.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Starts over with another rate of PipeWire's clock.
    pub fn change_rate(&self, rate: u32) {
        let mut live = self.lock();
        if live.timing.rate != rate {
            let mut new = Live::new(rate, self.0.window, live.parts, self.0.silence);
            new.model = live.model.clone();
            new.steps = std::mem::take(&mut live.steps);
            new.direct = live.direct;
            *live = new;
        }
    }

    /// The highest sample that counts as silence.
    pub fn silence(&self) -> f32 {
        self.0.silence
    }

    /// Drops the old song, when what arrives now has nothing to do with it.
    pub fn start_over(&self) {
        let mut live = self.lock();
        live.start_over();
        live.late = None;
        live.ending.clear();
    }

    /// Says whether people hear the phone itself. While they do, nothing plays
    /// and no step runs. After that, the song begins with what arrives from this
    /// moment on.
    pub fn set_direct(&self, direct: bool) {
        self.lock().set_direct(direct);
    }

    pub fn hear(&self, samples: &[f32]) {
        self.lock().hear(samples);
        self.0.arrived.notify_all();
    }

    pub fn play(&self, frames: usize, all: &mut Vec<f32>) {
        self.lock().play(frames, all);
    }

    pub fn look(&self) -> Look {
        let live = self.lock();
        Look {
            model: live.model.clone(),
            delay: (!live.waiting).then(|| live.timing.seconds(live.heard - live.played)),
            expected: live.timing.seconds(live.delay() as u64),
            late: live.late,
            coming: live.sound_to > live.played,
            direct: live.direct,
        }
    }

    /// Says that the model is ready, and how long its first step took.
    pub fn loaded(&self, step: Duration) {
        let mut live = self.lock();
        live.model = Loading::Loaded;
        live.steps = [step].into();
        live.late = None;
        live.start_over();
    }

    pub fn set_model(&self, model: Loading) {
        self.lock().model = model;
    }

    /// Returns the next step, or `None` when there's none within `limit`.
    pub fn next_step(&self, limit: Duration) -> Option<Step> {
        let next = |live: &Live| match live.model {
            Loading::Loaded => live.timing.next(live.split_to, live.heard),
            _ => None,
        };
        let (live, _) = self
            .0
            .arrived
            .wait_timeout_while(self.lock(), limit, |live| next(live).is_none())
            .unwrap_or_else(PoisonError::into_inner);
        next(&live)
    }

    /// Copies what the model hears in a step: the whole left channel, and
    /// then the right one. There is silence before the start of the song.
    pub fn window(&self, step: &Step, window: &mut [f32]) {
        let (left, right) = window.split_at_mut(step.timing.window);
        let from = step.until() as i64 - step.timing.window as i64;
        let missing = from.min(0).unsigned_abs() as usize;
        left[..missing].fill(0.0);
        right[..missing].fill(0.0);
        let mut done = missing;
        while done < step.timing.window {
            let count = PIECE.min(step.timing.window - done);
            let live = self.lock();
            live.song
                .visit((from + done as i64) as u64, count, |before, part| {
                    let at = done + before;
                    for (index, frame) in part.as_chunks::<2>().0.iter().enumerate() {
                        left[at + index] = frame[0];
                        right[at + index] = frame[1];
                    }
                });
            drop(live);
            done += count;
        }
    }

    /// Whether the song is silent where a step splits it, so that the parts
    /// are silent too.
    pub fn is_silent(&self, step: &Step) -> bool {
        let mut from = step.from.saturating_sub(step.timing.fade as u64);
        while from < step.until() {
            let count = PIECE.min((step.until() - from) as usize);
            if self.lock().song.quiet(from, count, self.0.silence) < count {
                return false;
            }
            from += count as u64;
        }
        true
    }

    /// Saves what a step computed, and lets it be played. `parts` has the
    /// frames of the step, with a left and a right sample of each part.
    /// `None` is silence.
    pub fn finish(&self, step: &Step, parts: Option<&[f32]>, took: Option<Duration>) {
        let fade = step.timing.fade;
        let width = 2 * self.lock().parts;
        let mut done = 0;
        while done < step.frames() {
            let count = PIECE.min(step.frames() - done);
            let mut live = self.lock();
            if !live.is_current(step) {
                return;
            }
            let is_first = step.from == live.split_from;
            let at = step.from + done as u64;
            live.split.change(at, count, |before, samples| {
                for (index, frame) in samples.chunks_exact_mut(width).enumerate() {
                    let position = done + before + index;
                    let new = parts.map(|parts| &parts[position * width..][..width]);
                    // The step before computed the first frames too.
                    let share = if is_first {
                        1.0
                    } else {
                        (position as f32 / fade as f32).min(1.0)
                    };
                    for (channel, sample) in frame.iter_mut().enumerate() {
                        let new = new.map_or(0.0, |new| new[channel]);
                        *sample = if share < 1.0 {
                            *sample * (1.0 - share) + new * share
                        } else {
                            new
                        };
                    }
                }
            });
            drop(live);
            done += count;
        }
        let mut live = self.lock();
        if live.is_current(step) {
            live.split_to += step.hop as u64;
        }
        if let Some(took) = took {
            if live.steps.len() == STEPS {
                live.steps.pop_front();
            }
            live.steps.push_back(took);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::work::{Worker, tests::Shares};

    const RATE: u32 = 1_000;
    const BLOCK: usize = 20;

    /// The song and its player on a clock of their own: a turn is one block
    /// of audio. A step takes as long as the test says.
    struct Rig {
        desk: Desk,
        worker: Worker<Shares>,
        now: usize,
        /// The step that runs, when it ends, and how long it takes.
        running: Option<(Step, usize, Option<Duration>)>,
        input: Vec<f32>,
        output: Vec<f32>,
    }

    fn seconds(seconds: f64) -> usize {
        (seconds * f64::from(RATE)) as usize
    }

    fn rig() -> Rig {
        let desk = Desk::new(RATE, 7.8, 2, 1e-3);
        desk.loaded(Duration::from_secs(2));
        Rig {
            worker: Worker::new(desk.clone(), Shares::new(RATE, 7_800), (RATE, 7_800), 2),
            desk,
            now: 0,
            running: None,
            input: Vec::new(),
            output: Vec::new(),
        }
    }

    impl Rig {
        /// Plays for a time. `song` gives the sample of a frame, and `step`
        /// how many seconds a step takes that starts now.
        fn run(&mut self, time: f64, song: impl Fn(usize) -> f32, step: f64) {
            for _ in 0..seconds(time) / BLOCK {
                let block: Vec<f32> = (self.now..self.now + BLOCK)
                    .flat_map(|frame| [song(frame), -song(frame)])
                    .collect();
                self.input.extend(block.iter().step_by(2));
                self.desk.hear(&block);
                self.now += BLOCK;
                if let Some((running, until, took)) = self.running
                    && self.now >= until
                {
                    let parts = self.worker.split(&running).unwrap();
                    self.desk.finish(&running, parts.as_deref(), took);
                    self.running = None;
                }
                if self.running.is_none()
                    && let Some(next) = self.desk.next_step(Duration::ZERO)
                {
                    let silent = self.desk.is_silent(&next);
                    let step = if silent { 0.0 } else { step };
                    let took = (!silent).then(|| Duration::from_secs_f64(step));
                    self.running = Some((next, self.now + seconds(step), took));
                }
                let mut all = Vec::new();
                self.desk.play(BLOCK, &mut all);
                self.output
                    .extend(all.as_chunks::<6>().0.iter().map(|frame| {
                        // The fake's parts are 0.5 and 0.25 of the song.
                        let (song, half, quarter) = (frame[0], frame[2], frame[4]);
                        // Silence isn't split.
                        let off = if song.abs() <= 1e-3 { 1e-3 } else { 1e-6 };
                        assert!((half - song * 0.5).abs() < off, "{half} of {song}");
                        assert!((quarter - song * 0.25).abs() < off);
                        assert_eq!(frame[1], -frame[0]);
                        song
                    }));
            }
        }

        fn delay(&self) -> Option<f64> {
            self.desk.look().delay
        }

        /// Compares the end of the output with the song, `delay` earlier.
        fn assert_played(&self, time: f64, delay: f64) {
            let from = self.output.len() - seconds(time);
            let input = &self.input[from - seconds(delay)..][..seconds(time)];
            assert_eq!(self.output[from..], *input);
        }
    }

    /// Every frame is another sample, so a wrong one is found.
    fn music(frame: usize) -> f32 {
        0.1 + 0.8 * ((frame * 7_919) % 10_007) as f32 / 10_007.0
    }

    fn silence(_: usize) -> f32 {
        0.0
    }

    #[test]
    fn the_song_goes_out_complete_after_the_delay() {
        let mut rig = rig();
        rig.run(30.0, music, 2.0);
        let delay = rig.delay().unwrap();
        assert!((delay - 6.36).abs() < 0.03, "a delay of {delay}");
        rig.assert_played(23.0, delay);
        assert_eq!(rig.desk.look().late, None);
    }

    #[test]
    fn a_song_after_a_long_silence_loses_nothing_and_has_the_same_delay() {
        let mut rig = rig();
        rig.run(60.0, silence, 2.0);
        assert!(!rig.desk.look().coming);
        rig.run(5.0, music, 2.0);
        assert!(rig.desk.look().coming);
        rig.run(15.0, music, 2.0);
        let delay = rig.delay().unwrap();
        assert!((delay - 6.36).abs() < 0.06, "a delay of {delay}");
        rig.assert_played(19.0, delay);
    }

    #[test]
    fn after_a_slow_step_the_song_waits_and_goes_on_where_it_stopped() {
        let mut rig = rig();
        rig.run(20.0, music, 2.0);
        let before = rig.delay().unwrap();
        rig.run(3.0, music, 4.5);
        rig.run(4.0, music, 2.0);
        assert_eq!(rig.desk.look().late, Some(Late::Waiting));
        rig.run(13.0, music, 2.0);
        let after = rig.delay().unwrap();
        assert!(after > before + 2.0, "from {before} to {after}");
        assert_eq!(rig.desk.look().late, None);
        rig.assert_played(5.0, after);
        // Not one frame is missing. Three fades changed 50 frames each: at
        // the start, before the wait, and after it.
        let played: Vec<f32> = rig.output.iter().copied().filter(|s| *s != 0.0).collect();
        let pairs = || played.iter().zip(&rig.input);
        assert!(pairs().all(|(played, input)| played <= input));
        assert_eq!(
            pairs().filter(|(played, input)| played != input).count(),
            150
        );
    }

    #[test]
    fn the_delay_shrinks_again_in_the_next_silence() {
        let mut rig = rig();
        rig.run(20.0, music, 2.0);
        rig.run(3.0, music, 4.5);
        rig.run(40.0, music, 2.0);
        assert!(rig.delay().unwrap() > 8.0);
        // A short rest stays as long as it is.
        rig.run(1.0, silence, 2.0);
        rig.run(20.0, music, 2.0);
        assert!(rig.delay().unwrap() > 8.0);
        rig.run(12.0, silence, 2.0);
        rig.run(12.0, music, 2.0);
        let delay = rig.delay().unwrap();
        assert!((delay - 6.36).abs() < 0.08, "a delay of {delay}");
        rig.assert_played(5.0, delay);
    }

    #[test]
    fn a_silence_makes_space_for_steps_that_became_slower() {
        let mut rig = rig();
        rig.run(20.0, music, 2.0);
        rig.run(10.0, music, 2.25);
        assert_eq!(rig.desk.look().late, None);
        rig.run(12.0, silence, 2.25);
        let delay = rig.delay().unwrap();
        assert!((delay - 6.6).abs() < 0.08, "a delay of {delay}");
    }

    #[test]
    fn a_machine_that_is_too_slow_skips_a_part_and_does_not_fall_behind_forever() {
        let mut rig = rig();
        let mut skipped = false;
        for _ in 0..200 {
            rig.run(1.0, music, 9.0);
            skipped |= rig.desk.look().late == Some(Late::Skipped);
            let live = rig.desk.lock();
            assert!(live.heard - live.played <= seconds(20.0) as u64);
        }
        assert!(skipped);
        rig.run(60.0, music, 2.0);
        assert_eq!(rig.desk.look().late, None);
        rig.assert_played(5.0, rig.delay().unwrap());
    }

    #[test]
    fn another_rate_starts_the_song_over_and_keeps_the_model() {
        let mut rig = rig();
        rig.run(8.0, music, 2.0);
        rig.desk.change_rate(RATE);
        assert!(rig.delay().is_some());
        rig.desk.change_rate(2 * RATE);
        let look = rig.desk.look();
        assert_eq!((look.model, look.delay), (Loading::Loaded, None));
        // The step that was running is of the old song.
        let (step, ..) = rig.running.unwrap();
        rig.desk.finish(&step, None, None);
        assert_eq!(rig.desk.lock().split_to, 0);
        rig.desk.set_direct(true);
        rig.desk.change_rate(RATE);
        assert!(rig.desk.look().direct);
    }

    /// The model runs for seconds, and nobody waits for it.
    #[test]
    fn a_step_that_runs_while_the_mode_changes_is_never_heard() {
        let mut rig = rig();
        rig.run(20.0, music, 2.0);
        assert!(rig.running.is_some());
        rig.desk.set_direct(true);
        rig.desk.set_direct(false);
        let from = rig.now;
        let played = rig.output.len();
        rig.run(20.0, |frame| if frame < from { 0.0 } else { 0.3 }, 2.0);
        let mut heard = rig.output[played + 50..]
            .iter()
            .filter(|sample| **sample != 0.0);
        assert!(heard.clone().count() > seconds(10.0));
        assert!(heard.all(|sample| *sample <= 0.3));
    }

    #[test]
    fn nothing_is_split_or_kept_before_the_model_is_loaded() {
        let desk = Desk::new(RATE, 7.8, 2, 1e-3);
        desk.hear(&[0.5; 20_000]);
        assert_eq!(desk.next_step(Duration::ZERO), None);
        desk.loaded(Duration::from_secs(2));
        assert_eq!(desk.next_step(Duration::ZERO), None);
        desk.set_model(Loading::Failed("no".into()));
        assert_eq!(desk.look().model, Loading::Failed("no".into()));
    }

    #[test]
    fn one_very_slow_step_does_not_make_the_next_song_late() {
        for slow in [9.0, 18.0] {
            let mut rig = rig();
            rig.desk.loaded(Duration::from_secs_f64(slow));
            rig.run(60.0, silence, 2.0);
            rig.run(20.0, music, 2.0);
            let delay = rig.delay().unwrap();
            assert!(delay < 9.5, "a delay of {delay} after {slow} seconds");
            rig.assert_played(5.0, delay);
        }
    }

    /// The largest difference between two samples in a row.
    fn largest_edge(samples: &[f32]) -> f32 {
        let edges = samples.windows(2).map(|pair| (pair[0] - pair[1]).abs());
        edges.fold(0.0, f32::max)
    }

    #[test]
    fn a_song_that_has_to_wait_fades_out_and_in() {
        let mut rig = rig();
        rig.run(20.0, |_| 0.8, 2.0);
        rig.run(3.0, |_| 0.8, 4.5);
        rig.run(20.0, |_| 0.8, 2.0);
        assert!(rig.output[10_000..].contains(&0.0), "it never waited");
        // One step of a fade of 50 frames.
        let edge = largest_edge(&rig.output);
        assert!(edge < 0.8 / 50.0 + 1e-6, "an edge of {edge}");
    }

    #[test]
    fn when_the_model_fails_the_song_fades_out() {
        let mut rig = rig();
        rig.run(20.0, |_| 0.8, 2.0);
        rig.desk.set_model(Loading::Failed("no".into()));
        rig.run(10.0, |_| 0.8, 2.0);
        assert_eq!(rig.output.last(), Some(&0.0));
        assert!(largest_edge(&rig.output) < 0.8 / 50.0 + 1e-6);
        rig.desk.loaded(Duration::from_secs(2));
        assert_eq!(rig.desk.look().late, None);
    }

    #[test]
    fn the_noise_of_an_input_is_silence() {
        let noise = |frame: usize| if frame.is_multiple_of(7) { 9e-4 } else { -4e-4 };
        let mut rig = rig();
        rig.run(20.0, music, 2.0);
        rig.run(3.0, music, 4.5);
        rig.run(40.0, music, 2.0);
        assert!(rig.delay().unwrap() > 8.0);
        rig.run(20.0, noise, 2.0);
        assert!(!rig.desk.look().coming);
        assert!((rig.delay().unwrap() - 6.36).abs() < 0.08);
        rig.desk.hear(&[9e-4; 10_000]);
        let step = rig.desk.next_step(Duration::ZERO).unwrap();
        assert!(rig.desk.is_silent(&step));
        rig.desk.finish(&step, None, None);
        rig.desk.hear(&[2e-3; 10_000]);
        let step = rig.desk.next_step(Duration::ZERO).unwrap();
        assert!(!rig.desk.is_silent(&step));
    }
}
