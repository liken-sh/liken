//! Hears the sound while somebody reads the state.
//!
//! A new reader after a while without any starts a new stream at once. So the program that
//! reads decides whether the tuner costs anything, and nobody listens to a room without a
//! reader.

use std::io;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use hearing::blocks::Block;
use hearing::listener::Listener;
use hearing::ring::Waker;

use super::ear::Ear;
use super::state::{Input, Last, Line};
use crate::fault::LastFault;

/// The longest time between two lines. A reader can tell a room where nobody plays from a
/// tuner that died.
const LONGEST: Duration = Duration::from_secs(1);

/// How long the wait for a block lasts when no moment changes the state. A change of the link
/// ends it, so its length doesn't matter.
const UNTIL_NEWS: Duration = Duration::from_secs(3600);

/// How long to wait before the client of PipeWire starts again.
const RETRY: Duration = Duration::from_secs(1);

/// Opens the sound.
pub type Open = Arc<dyn Fn() -> io::Result<Listener> + Send + Sync>;

#[derive(Clone)]
pub struct Tuner(Arc<Shared>);

struct Shared {
    source: String,
    inputs: Vec<Input>,
    open: Open,
    state: Mutex<State>,
    changed: Condvar,
}

struct State {
    last: Last,
    /// Counts the news, so that a reader can tell whether it has the last one.
    news: u64,
    readers: usize,
    /// Exists while somebody reads the state.
    sound: Option<Sound>,
    /// Counts the sounds. A thread whose sound isn't the newest one ends.
    sounds: u64,
    closed: bool,
}

struct Sound {
    waker: Option<Waker>,
    thread: JoinHandle<()>,
}

impl Sound {
    /// Waits until the stream is closed. The state must not be locked, and its number must have
    /// changed.
    fn end(self) {
        if let Some(waker) = &self.waker {
            waker.wake();
        }
        let _ = self.thread.join();
    }
}

impl Tuner {
    pub fn new(source: String, inputs: Vec<Input>, open: Open) -> Self {
        Self(Arc::new(Shared {
            source,
            inputs,
            open,
            state: Mutex::new(State {
                last: Last::new(Instant::now()),
                news: 0,
                readers: 0,
                sound: None,
                sounds: 0,
                closed: false,
            }),
            changed: Condvar::new(),
        }))
    }

    fn state(&self) -> MutexGuard<'_, State> {
        self.0.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Counts a reader. The first one starts the sound, and all readers share it.
    pub fn join(&self) -> Reader {
        let mut state = self.state();
        state.readers += 1;
        if state.sound.is_none() && !state.closed {
            state.sounds += 1;
            state.last = Last::new(Instant::now());
            state.sound = Some(self.start(state.sounds));
        }
        Reader {
            tuner: self.clone(),
            seen: None,
        }
    }

    /// Ends the sound, and the stream of each reader.
    pub fn close(&self) {
        let mut state = self.state();
        state.closed = true;
        let sound = state.stop();
        drop(state);
        self.0.changed.notify_all();
        if let Some(sound) = sound {
            sound.end();
        }
    }

    fn start(&self, number: u64) -> Sound {
        let tuner = self.clone();
        let thread = thread::spawn(move || {
            let mut last = LastFault::default();
            loop {
                match (tuner.0.open)() {
                    Ok(listener) => return tuner.follow(listener, number),
                    Err(error) if tuner.fail(&error, number, &mut last) => {}
                    Err(_) => return,
                }
            }
        });
        Sound {
            waker: None,
            thread,
        }
    }

    /// Says that the client can't start, once for each reason, and waits until it's time to try
    /// again. Returns whether somebody still wants this sound.
    fn fail(&self, error: &io::Error, number: u64, last: &mut LastFault) -> bool {
        let mut state = self.state();
        if state.sounds != number {
            return false;
        }
        if last.is_news(&error.to_string()) {
            eprintln!(
                "tuner: starting the PipeWire client, which is tried again every second: {error}"
            );
            state.last.fail(error, Instant::now());
            state.news += 1;
            self.0.changed.notify_all();
        }
        let is_newest = |state: &mut State| state.sounds == number;
        let (state, _) = self
            .0
            .changed
            .wait_timeout_while(state, RETRY, is_newest)
            .unwrap_or_else(PoisonError::into_inner);
        state.sounds == number
    }

    /// Hears the sound until it isn't the newest one.
    fn follow(&self, mut listener: Listener, number: u64) {
        match &mut *self.state() {
            state if state.sounds != number => return,
            State {
                sound: Some(sound), ..
            } => sound.waker = Some(listener.waker()),
            _ => return,
        }
        let mut ear: Option<(u32, Ear)> = None;
        let mut limit = Duration::ZERO;
        loop {
            let heard = listener.next(limit).map(|block| {
                ear.take_if(|(rate, _)| begins_anew(*rate, &block));
                let new = || (block.rate, Ear::new(block.rate, self.0.inputs.len()));
                ear.get_or_insert_with(new).1.hear(&block.samples)
            });
            let link = listener.link();
            let mut state = self.state();
            if state.sounds != number {
                return;
            }
            let now = Instant::now();
            let is_news = match heard {
                Some(heard) => state.last.hear(heard, now),
                None => state.last.miss(&link, &self.0.inputs, now),
            };
            let until = state.last.deadline();
            limit = until.map_or(UNTIL_NEWS, |until| until.saturating_duration_since(now));
            if is_news {
                state.news += 1;
                drop(state);
                self.0.changed.notify_all();
            }
        }
    }
}

/// Whether a block has nothing to do with the sound before it, which had this rate.
fn begins_anew(rate: u32, block: &Block) -> bool {
    rate != block.rate || block.lost.is_some_and(|lost| lost > u64::from(rate / 4))
}

impl State {
    /// Takes the sound away from its thread, which ends as soon as it looks.
    fn stop(&mut self) -> Option<Sound> {
        self.sounds += 1;
        self.sound.take()
    }
}

/// Reads the state. The sound ends with the last reader.
pub struct Reader {
    tuner: Tuner,
    seen: Option<u64>,
}

impl Iterator for Reader {
    type Item = Line;

    /// Waits for news, or for [`LONGEST`]. The first line comes at once, and `None` means that
    /// the tuner ends.
    fn next(&mut self) -> Option<Line> {
        let shared = &self.tuner.0;
        let has_none = |state: &mut State| !state.closed && self.seen == Some(state.news);
        let (state, _) = shared
            .changed
            .wait_timeout_while(self.tuner.state(), LONGEST, has_none)
            .unwrap_or_else(PoisonError::into_inner);
        if state.closed {
            return None;
        }
        self.seen = Some(state.news);
        Some(
            state
                .last
                .line(&shared.source, &shared.inputs, Instant::now()),
        )
    }
}

impl Drop for Reader {
    fn drop(&mut self) {
        let mut state = self.tuner.state();
        state.readers -= 1;
        if state.readers > 0 {
            return;
        }
        let sound = state.stop();
        drop(state);
        if let Some(sound) = sound {
            sound.end();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::super::state::Stage;
    use super::*;
    use hearing::capture::{Link, Status, Wait};
    use hearing::clock::{Arrival, Cause, Reading};
    use hearing::ring::{Producer, Unmetered, ring};
    use std::sync::atomic::{AtomicUsize, Ordering};

    const RATE: u32 = 16_000;

    /// A tuner with two channels. The test is PipeWire.
    struct Rig {
        tuner: Tuner,
        /// The end of each stream that the tuner opened.
        streams: Arc<Mutex<Vec<(Producer, Status)>>>,
        position: u64,
    }

    impl Rig {
        fn new() -> Self {
            let streams = Arc::new(Mutex::new(Vec::new()));
            let opened = Arc::clone(&streams);
            let open = move || {
                let (producer, consumer) = ring(100_000, Unmetered(2))?;
                let status = Status::new("tuner", consumer.waker());
                status.set(Link::Linked);
                opened.lock().unwrap().push((producer, status.clone()));
                Ok(Listener::of_ring(consumer, status, 2, 20))
            };
            let input = |number, name: &str| Input {
                number,
                name: name.to_owned(),
            };
            let inputs = vec![input(1, "kick"), input(11, "vocal")];
            Self {
                tuner: Tuner::new("mixer".into(), inputs, Arc::new(open)),
                streams,
                position: 0,
            }
        }

        fn count(&self) -> usize {
            self.streams.lock().unwrap().len()
        }

        /// How many streams are still open. The tuner has the other end of the status.
        fn wait_for_streams(&self, count: usize) {
            let until = Instant::now() + Duration::from_secs(10);
            while self.count() < count {
                assert!(Instant::now() < until, "the tuner opened no stream");
                thread::sleep(Duration::from_millis(1));
            }
        }

        /// A second of a tone arrives on the second channel.
        fn play(&mut self, hertz: f64) {
            let mut streams = self.streams.lock().unwrap();
            let (producer, _) = streams.last_mut().unwrap();
            for _ in 0..40 {
                let frames = RATE / 40;
                let at = |frame: u32| (self.position + u64::from(frame)) as f64 / f64::from(RATE);
                let tone: Vec<f32> = (0..frames)
                    .map(|frame| (0.1 * (std::f64::consts::TAU * hertz * at(frame)).sin()) as f32)
                    .collect();
                let arrival = Arrival {
                    connection: 1,
                    stream: 1,
                    cookie: 9,
                    reopened: Cause::SignalLost,
                    reading: Reading {
                        clock_id: 1,
                        discontinuity: false,
                        position: self.position,
                        duration: u64::from(frames),
                        rate: RATE,
                        nanoseconds: self.position * 1_000_000_000 / u64::from(RATE),
                        overrun: 0,
                    },
                    frames,
                    dropped: 0,
                };
                let tracks = [vec![0.0; frames as usize], tone];
                producer.push(arrival, RATE, |track| &tracks[track]);
                self.position += u64::from(frames);
            }
        }
    }

    #[test]
    fn a_reader_gets_the_pitch_of_what_sounds() {
        let mut rig = Rig::new();
        let mut reader = rig.tuner.join();
        assert_eq!(reader.next().unwrap().state, Stage::Starting);
        rig.wait_for_streams(1);
        rig.play(220.0);
        let hertz = |line: &Line| line.channels[1].hertz;
        let line = reader.by_ref().take(50).find(|line| line.plays).unwrap();
        assert!((hertz(&line).unwrap() - 220.0).abs() < 0.1, "{line:?}");
        assert!(line.channels[0].hertz.is_none(), "{line:?}");
    }

    #[test]
    fn the_sound_is_open_only_while_somebody_reads() {
        let rig = Rig::new();
        assert_eq!(rig.count(), 0);
        let (first, second) = (rig.tuner.join(), rig.tuner.join());
        rig.wait_for_streams(1);
        drop(first);
        assert!(rig.tuner.state().sound.is_some());
        drop(second);
        assert!(rig.tuner.state().sound.is_none());
        assert_eq!(rig.count(), 1);
        let _third = rig.tuner.join();
        rig.wait_for_streams(2);
    }

    #[test]
    fn a_reader_hears_that_the_mixer_went_away() {
        let mut rig = Rig::new();
        let mut reader = rig.tuner.join();
        rig.wait_for_streams(1);
        rig.play(220.0);
        let listens = |line: &Line| line.state == Stage::Listening;
        assert!(reader.by_ref().take(5).any(|line| listens(&line)));
        let status = rig.streams.lock().unwrap()[0].1.clone();
        status.set(Link::Waiting(Wait::SignalLost, "no node".into()));
        // Each block that waits, up to 40 of them, is a line before the news of the link.
        let states: Vec<Stage> = reader
            .take(60)
            .map(|line| line.state)
            .skip_while(|state| *state == Stage::Listening)
            .take(3)
            .collect();
        assert_eq!(states[0], Stage::Starting);
        assert_eq!(states[2], Stage::Failed);
    }

    /// The reader is `control`, which never connects again by itself.
    #[test]
    fn a_reader_hears_that_the_client_cannot_start() {
        let (rig, tries) = (Rig::new(), AtomicUsize::new(0));
        let of_the_rig = Arc::clone(&rig.tuner.0.open);
        let open = move || match tries.fetch_add(1, Ordering::Relaxed) {
            0 => Err(io::Error::other("too many open files")),
            _ => of_the_rig(),
        };
        let tuner = Tuner::new("mixer".into(), Vec::new(), Arc::new(open));
        let mut lines = tuner.join();
        let line = lines.find(|line| line.state != Stage::Starting).unwrap();
        let message = "its PipeWire client can't start: too many open files";
        assert_eq!(
            (line.state, line.message.as_str()),
            (Stage::Failed, message)
        );
        rig.wait_for_streams(1);
    }

    #[test]
    fn the_end_of_the_tuner_ends_the_streams_of_its_readers() {
        let rig = Rig::new();
        let mut reader = rig.tuner.join();
        reader.next().unwrap();
        rig.tuner.close();
        assert_eq!(reader.next(), None);
        assert_eq!(rig.tuner.join().next(), None);
        assert!(rig.tuner.state().sound.is_none());
    }

    #[test]
    fn a_long_loss_and_another_rate_begin_anew() {
        let block = |rate, lost| Block {
            rate,
            samples: Vec::new(),
            at: 0,
            lost,
        };
        for (block, want) in [
            (block(16_000, None), false),
            (block(16_000, Some(4_000)), false),
            (block(16_000, Some(4_001)), true),
            (block(48_000, None), true),
        ] {
            assert_eq!(begins_anew(16_000, &block), want, "{block:?}");
        }
    }
}
