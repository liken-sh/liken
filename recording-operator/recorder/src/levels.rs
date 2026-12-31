//! `GET /levels`: how loud each track is, as a stream of JSON lines.
//!
//! PipeWire's realtime thread measures, and not the thread that writes the
//! files. That one can be many seconds behind when the disk is slow, and it
//! never gets the audio that doesn't fit in the ring. A meter should move
//! with the sound in the room either way.
//!
//! The realtime thread keeps one number for each track and knows nothing
//! about readers. A thread of its own collects the numbers every
//! [`INTERVAL`] and adds them to what each reader hasn't taken yet. So no
//! reader can take a peak away from another one, and a reader that is slow
//! gets fewer lines, which cover more time.
//!
//! The mean of the squares comes from the writer's thread, which reads every
//! sample anyway, so the realtime thread does no more than it must.

use std::collections::BTreeMap;
use std::sync::atomic::{AtomicBool, AtomicU32, Ordering};
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

use crate::ring;
use crate::time::{milliseconds, monotonic};

/// The time between two lines.
const INTERVAL: Duration = Duration::from_millis(50);

/// How long the audio may pause before the lines say that there is none.
/// PipeWire's longest cycle is 8192 frames by default, which is 186 ms at
/// 44.1 kHz, so a source that works can leave several intervals without a
/// new block.
const AUDIO_LIMIT: Duration = Duration::from_millis(250);

/// The lowest level that a line has, in dBFS. It's the level of half a step
/// of a 24-bit sample, so every sample that isn't zero is above it.
const SILENCE: f64 = -144.5;

/// How old a block may be that still counts for the mean, in nanoseconds.
/// The writer keeps one block back, and each can be a cycle long. After a
/// disk stalled, the writer goes through seconds of old audio, which says
/// nothing about the sound in the room.
const OLD_NANOSECONDS: u64 = 1_000_000_000;

/// One line of `GET /levels`.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Line {
    /// `CLOCK_MONOTONIC` in milliseconds, when the levels were collected.
    pub at: u64,
    /// The highest level of each track since the previous line, in dBFS and
    /// in the order of the session's tracks. Empty while no audio arrives.
    pub peaks: Vec<f64>,
    /// The mean of the squares since the previous line, in dBFS. Empty while
    /// no audio is being saved.
    pub rms: Vec<f64>,
}

/// The squares of the samples of some blocks.
#[derive(Clone, Debug, Default, PartialEq)]
struct Squares {
    /// One sum for each track.
    sums: Vec<f64>,
    frames: u64,
}

impl Squares {
    fn add(&mut self, other: &Self) {
        self.sums.resize(other.sums.len().max(self.sums.len()), 0.0);
        for (sum, more) in self.sums.iter_mut().zip(&other.sums) {
            *sum += more;
        }
        self.frames += other.frames;
    }
}

/// What a line is made of.
#[derive(Clone, Debug, Default, PartialEq)]
struct Interval {
    /// `CLOCK_MONOTONIC`, in nanoseconds.
    at: u64,
    peaks: Vec<f32>,
    squares: Squares,
}

impl Interval {
    /// Adds a later interval.
    fn add(&mut self, later: &Self) {
        self.at = later.at;
        // An interval without audio adds nothing to one with it.
        if self.peaks.is_empty() {
            self.peaks.clone_from(&later.peaks);
        }
        for (highest, peak) in self.peaks.iter_mut().zip(&later.peaks) {
            *highest = highest.max(*peak);
        }
        self.squares.add(&later.squares);
    }

    fn line(&self) -> Line {
        let frames = self.squares.frames as f64;
        let mean = |sum: &f64| to_dbfs((sum / frames).sqrt());
        Line {
            at: milliseconds(self.at),
            peaks: self.peaks.iter().map(|p| to_dbfs((*p).into())).collect(),
            rms: self.squares.sums.iter().map(mean).collect(),
        }
    }
}

/// Converts the absolute value of a sample.
pub fn to_dbfs(level: f64) -> f64 {
    let decibels = 20.0 * level.log10();
    let rounded = (decibels * 10.0).round() / 10.0;
    // The logarithm of zero is minus infinity, which JSON doesn't have.
    // Adding zero turns -0.0 into 0.0.
    rounded.max(SILENCE) + 0.0
}

/// Returns the bits of a sample's absolute value. The bits of positive
/// floats have the same order as the floats, so an integer can hold the
/// highest one.
///
/// The files get zero for NaN and the highest sample for infinity. JSON has
/// neither, so NaN is zero here too, and infinity the highest finite float.
fn magnitude(sample: f32) -> u32 {
    let bits = sample.abs().to_bits();
    if bits > f32::INFINITY.to_bits() {
        0
    } else {
        bits.min(f32::MAX.to_bits())
    }
}

/// The absolute value of a sample, as a finite number.
pub fn finite(sample: f32) -> f32 {
    f32::from_bits(magnitude(sample))
}

/// What the realtime thread shares with the rest.
struct Slots {
    /// Whether anyone reads the levels.
    wanted: AtomicBool,
    /// The [`magnitude`] of the highest sample of each track since the last
    /// look, plus one. 0 means that there was no sample.
    peaks: Box<[AtomicU32]>,
}

/// The realtime thread's part.
pub struct Meter(Arc<Slots>);

impl Meter {
    /// Measures one block. `track` returns the samples of one track.
    ///
    /// The realtime thread calls this. It takes no lock and allocates
    /// nothing, and without a reader it's a single load. The only other
    /// thread that changes these numbers does so once in an [`INTERVAL`],
    /// so `fetch_max` has at most one conflict to repeat.
    pub fn measure<'a>(&self, mut track: impl FnMut(usize) -> &'a [f32]) {
        if !self.0.wanted.load(Ordering::Relaxed) {
            return;
        }
        for (index, slot) in self.0.peaks.iter().enumerate() {
            let samples = track(index);
            if let Some(highest) = samples.iter().map(|sample| magnitude(*sample)).max() {
                slot.fetch_max(highest + 1, Ordering::Relaxed);
            }
        }
    }
}

impl ring::Meter for Meter {
    fn tracks(&self) -> usize {
        self.0.peaks.len()
    }

    fn measure<'a>(&self, track: &mut dyn FnMut(usize) -> &'a [f32]) {
        Meter::measure(self, track);
    }
}

/// Turns what the realtime thread measured into one value for each line.
struct Sampler {
    /// The last peak of each track. The realtime thread stores one track
    /// after another, so a look can come between two of them. A track that
    /// has nothing new then keeps its last value for this one look.
    last: Vec<Option<f32>>,
    /// When the last look found something new.
    audio_at: Instant,
}

impl Sampler {
    fn new(tracks: usize, now: Instant) -> Self {
        Self {
            last: vec![None; tracks],
            audio_at: now,
        }
    }

    /// Returns the peaks since the last look, or no peaks when there is no
    /// audio. Returns `None` until it's known which of both is true.
    fn sample(&mut self, slots: &Slots, now: Instant) -> Option<Vec<f32>> {
        for (slot, last) in slots.peaks.iter().zip(&mut self.last) {
            if let Some(bits) = slot.swap(0, Ordering::Relaxed).checked_sub(1) {
                *last = Some(f32::from_bits(bits));
                self.audio_at = now;
            }
        }
        if now.saturating_duration_since(self.audio_at) >= AUDIO_LIMIT {
            self.last.fill(None);
            return Some(Vec::new());
        }
        self.last.iter().copied().collect()
    }
}

/// Repeats the last squares while no block comes, as [`Sampler`] does with
/// the peaks.
struct Means {
    last: Squares,
    heard_at: Instant,
}

impl Means {
    fn new(now: Instant) -> Self {
        Self {
            last: Squares::default(),
            heard_at: now,
        }
    }

    fn sample(&mut self, new: Squares, now: Instant) -> Squares {
        if new.frames > 0 {
            (self.last, self.heard_at) = (new, now);
        } else if now.saturating_duration_since(self.heard_at) >= AUDIO_LIMIT {
            self.last = Squares::default();
        }
        self.last.clone()
    }
}

/// The levels of a session, and everyone who reads them.
#[derive(Clone)]
pub struct Levels(Arc<Shared>);

struct Shared {
    slots: Arc<Slots>,
    /// Nothing holds this lock while it writes to a connection, so a reader
    /// that is stuck can't keep the others waiting.
    audience: Mutex<Audience>,
    /// What the writer's thread heard since the last look.
    squares: Mutex<Squares>,
    /// The first reader joined, or the levels were closed.
    joined: Condvar,
    /// There is something to take, or the levels were closed.
    published: Condvar,
}

#[derive(Default)]
struct Audience {
    /// What each reader hasn't taken yet.
    readers: BTreeMap<u64, Option<Interval>>,
    next_reader: u64,
    closed: bool,
}

impl Levels {
    pub fn new(tracks: usize) -> Self {
        Self(Arc::new(Shared {
            slots: Arc::new(Slots {
                wanted: AtomicBool::new(false),
                peaks: (0..tracks).map(|_| AtomicU32::new(0)).collect(),
            }),
            audience: Mutex::default(),
            squares: Mutex::default(),
            joined: Condvar::new(),
            published: Condvar::new(),
        }))
    }

    /// Returns the part that measures, for the ring's producer.
    pub fn meter(&self) -> Meter {
        Meter(Arc::clone(&self.0.slots))
    }

    fn audience(&self) -> MutexGuard<'_, Audience> {
        self.0
            .audience
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
    }

    fn squares(&self) -> MutexGuard<'_, Squares> {
        self.0
            .squares
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
    }

    /// Adds the sum of the squares of each track of a block that ended at
    /// `until`, in nanoseconds of the monotonic clock. The writer's thread
    /// calls this.
    pub fn hear(&self, sums: Vec<f64>, frames: u64, until: u64, now: u64) {
        let is_old = now.saturating_sub(until) > OLD_NANOSECONDS;
        if self.0.slots.wanted.load(Ordering::Relaxed) && !is_old {
            self.squares().add(&Squares { sums, frames });
        }
    }

    /// Adds a reader. The first one starts the measuring.
    pub fn join(&self) -> Reader {
        let mut audience = self.audience();
        let number = audience.next_reader;
        audience.next_reader += 1;
        if audience.readers.is_empty() {
            // What is here is from before the last reader left.
            for slot in &self.0.slots.peaks {
                slot.store(0, Ordering::Relaxed);
            }
            *self.squares() = Squares::default();
            self.0.slots.wanted.store(true, Ordering::Relaxed);
        }
        audience.readers.insert(number, None);
        self.0.joined.notify_all();
        Reader {
            levels: self.clone(),
            number,
        }
    }

    /// Ends every reader after the line that it hasn't taken yet.
    pub fn close(&self) {
        self.audience().closed = true;
        self.0.joined.notify_all();
        self.0.published.notify_all();
    }

    /// Adds one interval to what each reader hasn't taken.
    fn publish(&self, interval: &Interval) {
        for waiting in self.audience().readers.values_mut() {
            match waiting {
                Some(waiting) => waiting.add(interval),
                None => *waiting = Some(interval.clone()),
            }
        }
        self.0.published.notify_all();
    }

    /// Collects the levels until they are closed. Without a reader, this
    /// waits and does nothing.
    pub fn run(&self) {
        loop {
            let audience = self
                .0
                .joined
                .wait_while(self.audience(), |audience| {
                    audience.readers.is_empty() && !audience.closed
                })
                .unwrap_or_else(PoisonError::into_inner);
            if audience.closed {
                return;
            }
            drop(audience);
            self.run_for_readers();
        }
    }

    /// Collects the levels while there are readers.
    fn run_for_readers(&self) {
        let mut next = Instant::now();
        let mut sampler = Sampler::new(self.0.slots.peaks.len(), next);
        let mut means = Means::new(next);
        loop {
            // The lines have a fixed rate, and a wake-up from the realtime
            // thread would cost it a system call, so this is a timer. After
            // a delay, the next line comes a whole interval later instead
            // of at once.
            next = (next + INTERVAL).max(Instant::now());
            thread::sleep(next.saturating_duration_since(Instant::now()));
            let audience = self.audience();
            if audience.closed || audience.readers.is_empty() {
                return;
            }
            drop(audience);
            let now = Instant::now();
            let squares = means.sample(std::mem::take(&mut *self.squares()), now);
            if let Some(peaks) = sampler.sample(&self.0.slots, now) {
                self.publish(&Interval {
                    at: monotonic(),
                    peaks,
                    squares,
                });
            }
        }
    }
}

/// One reader of the levels.
pub struct Reader {
    levels: Levels,
    number: u64,
}

impl Reader {
    /// Waits for the next line. Returns `None` when there are no more.
    pub fn next(&self) -> Option<Line> {
        let mut audience = self
            .levels
            .0
            .published
            .wait_while(self.levels.audience(), |audience| {
                !audience.closed && matches!(audience.readers.get(&self.number), Some(None))
            })
            .unwrap_or_else(PoisonError::into_inner);
        let interval = audience.readers.get_mut(&self.number)?.take()?;
        Some(interval.line())
    }
}

impl Drop for Reader {
    fn drop(&mut self) {
        let mut audience = self.levels.audience();
        audience.readers.remove(&self.number);
        if audience.readers.is_empty() {
            self.levels.0.slots.wanted.store(false, Ordering::Relaxed);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const EXAMPLE: &str = include_str!("../testdata/levels.jsonl");

    fn after(start: Instant, milliseconds: u64) -> Instant {
        start + Duration::from_millis(milliseconds)
    }

    #[test]
    fn the_example_has_the_lines_that_the_recorder_writes() {
        let tracks = crate::session::Session::parse(crate::session::tests::EXAMPLE)
            .unwrap()
            .tracks
            .len();
        for text in EXAMPLE.lines() {
            let line: Line = serde_json::from_str(text).unwrap();
            assert_eq!(serde_json::to_string(&line).unwrap(), text);
            assert!([0, tracks].contains(&line.peaks.len()), "{text}");
            assert!([0, tracks].contains(&line.rms.len()), "{text}");
        }
    }

    fn interval(peaks: &[f32]) -> Interval {
        Interval {
            peaks: peaks.to_vec(),
            ..Interval::default()
        }
    }

    fn line(peaks: &[f32]) -> Line {
        interval(peaks).line()
    }

    #[test]
    fn a_level_is_a_number_with_one_decimal_that_is_never_below_silence() {
        for (peak, want) in [
            (1.0, "0.0"),
            (0.5, "-6.0"),
            (0.999, "0.0"),
            (0.25, "-12.0"),
            (1.0 / 8_388_608.0, "-138.5"),
            (1e-9, "-144.5"),
            (0.0, "-144.5"),
            (2.0, "6.0"),
            (f32::MAX, "770.6"),
        ] {
            let line = serde_json::to_string(&line(&[peak])).unwrap();
            let want = format!("{{\"at\":0,\"peaks\":[{want}],\"rms\":[]}}");
            assert_eq!(line, want, "for {peak}");
        }
    }

    /// The peaks that a line would have after these blocks of two tracks.
    fn measured(blocks: &[[&[f32]; 2]]) -> Option<Vec<f32>> {
        let levels = Levels::new(2);
        let _reader = levels.join();
        let now = Instant::now();
        let mut sampler = Sampler::new(2, now);
        for block in blocks {
            levels.meter().measure(|track| block[track]);
        }
        sampler.sample(&levels.0.slots, now)
    }

    #[test]
    fn a_line_has_the_highest_absolute_sample_of_each_track_in_order() {
        let blocks: [[&[f32]; 2]; 2] = [[&[0.1, -0.5], &[0.0, 0.0]], [&[0.2, 0.3], &[0.0, 1.5]]];
        assert_eq!(measured(&blocks), Some(vec![0.5, 1.5]));
        assert_eq!(measured(&blocks[..1]), Some(vec![0.5, 0.0]));
    }

    #[test]
    fn samples_that_are_not_finite_do_not_reach_a_reader() {
        let blocks: [[&[f32]; 2]; 1] = [[&[f32::NAN, 0.5, -f32::NAN], &[f32::NEG_INFINITY]]];
        assert_eq!(measured(&blocks), Some(vec![0.5, f32::MAX]));
        assert_eq!(measured(&[[&[f32::NAN], &[0.1]]]), Some(vec![0.0, 0.1]));
    }

    #[test]
    fn a_pause_repeats_the_last_peaks_until_it_is_longer_than_a_cycle() {
        let levels = Levels::new(1);
        let _reader = levels.join();
        let start = Instant::now();
        let mut sampler = Sampler::new(1, start);
        let mut at = |milliseconds| sampler.sample(&levels.0.slots, after(start, milliseconds));
        // Nothing is known yet.
        assert_eq!(at(50), None);
        levels.meter().measure(|_| &[0.5]);
        assert_eq!(at(100), Some(vec![0.5]));
        assert_eq!(at(300), Some(vec![0.5]));
        assert_eq!(at(350), Some(vec![]));
        assert_eq!(at(400), Some(vec![]));
        levels.meter().measure(|_| &[0.0]);
        assert_eq!(at(450), Some(vec![0.0]));
    }

    #[test]
    fn a_look_in_the_middle_of_a_block_shows_no_track_as_silent() {
        let levels = Levels::new(2);
        let _reader = levels.join();
        let slots = &levels.0.slots;
        let now = Instant::now();
        let mut sampler = Sampler::new(2, now);
        levels.meter().measure(|_| &[0.5]);
        sampler.sample(slots, now);
        // The second track is asked for after the first one is stored.
        let mut during = None;
        levels.meter().measure(|track| {
            if track == 1 {
                during = sampler.sample(slots, now);
            }
            &[0.25]
        });
        assert_eq!(during, Some(vec![0.25, 0.5]));
        assert_eq!(sampler.sample(slots, now), Some(vec![0.25, 0.25]));
    }

    #[test]
    fn the_first_block_after_a_silence_does_not_bring_back_old_peaks() {
        let levels = Levels::new(2);
        let _reader = levels.join();
        let slots = &levels.0.slots;
        let start = Instant::now();
        let mut sampler = Sampler::new(2, start);
        levels.meter().measure(|_| &[0.5]);
        sampler.sample(slots, start);
        let later = start + AUDIO_LIMIT;
        assert_eq!(sampler.sample(slots, later), Some(vec![]));
        let mut during = Some(vec![]);
        levels.meter().measure(|track| {
            if track == 1 {
                during = sampler.sample(slots, later);
            }
            &[0.25]
        });
        // The second track isn't known yet, so there is no line.
        assert_eq!(during, None);
    }

    #[test]
    fn nothing_is_measured_while_nobody_reads() {
        let levels = Levels::new(1);
        let mut looks = 0;
        let mut measure = || {
            levels.meter().measure(|_| {
                looks += 1;
                &[0.5]
            });
        };
        measure();
        let (first, second) = (levels.join(), levels.join());
        measure();
        drop(first);
        measure();
        drop(second);
        measure();
        assert_eq!(looks, 2);
    }

    #[test]
    fn a_reader_that_comes_later_does_not_get_an_old_peak() {
        let levels = Levels::new(1);
        drop(levels.join());
        levels.0.slots.peaks[0].store(1.0f32.to_bits() + 1, Ordering::Relaxed);
        let _reader = levels.join();
        let now = Instant::now();
        assert_eq!(Sampler::new(1, now).sample(&levels.0.slots, now), None);
    }

    #[test]
    fn every_reader_gets_every_peak_and_a_slow_one_gets_them_in_fewer_lines() {
        let levels = Levels::new(2);
        let (prompt, slow) = (levels.join(), levels.join());
        let mut lines = Vec::new();
        let intervals = [&[][..], &[0.5, 0.0], &[1.0, 0.0], &[], &[0.0, 0.25]];
        for peaks in intervals {
            levels.publish(&interval(peaks));
            lines.extend(prompt.next());
        }
        assert_eq!(lines, intervals.map(line));
        assert_eq!(slow.next(), Some(line(&[1.0, 0.25])));
    }

    #[test]
    fn a_line_has_the_mean_of_the_squares_since_the_line_before() {
        let levels = Levels::new(2);
        let mut means = Means::new(Instant::now());
        let look = |means: &mut Means| {
            let new = std::mem::take(&mut *levels.squares());
            means.sample(new, Instant::now())
        };
        levels.hear(vec![1.0, 1.0], 1, 0, 0);
        assert_eq!(look(&mut means), Squares::default(), "nobody reads");

        let _reader = levels.join();
        levels.hear(vec![4.0, 0.0], 4, 0, 0);
        levels.hear(vec![0.0, 0.0], 12, 0, 0);
        levels.hear(vec![9.0, 9.0], 9, 0, OLD_NANOSECONDS + 1);
        let mut all = Interval {
            at: 5_000_000,
            peaks: vec![1.0, 0.0],
            squares: look(&mut means),
        };
        let line = all.line();
        assert_eq!((line.at, line.rms), (5, vec![-6.0, -144.5]));
        // Without a new block, the next line repeats it.
        assert_eq!(look(&mut means), all.squares);

        levels.hear(vec![16.0, 16.0], 16, 0, 0);
        let later = Interval {
            at: 9_000_000,
            peaks: vec![0.5, 1.0],
            squares: look(&mut means),
        };
        all.add(&later);
        let line = all.line();
        assert_eq!((line.at, line.rms), (9, vec![-2.0, -3.0]));

        let end = Instant::now() + AUDIO_LIMIT;
        assert_eq!(means.sample(Squares::default(), end), Squares::default());
    }

    #[test]
    fn the_end_wakes_every_reader_after_its_last_line() {
        let levels = Levels::new(1);
        let (first, second) = (levels.join(), levels.join());
        levels.publish(&interval(&[0.5]));
        assert_eq!(second.next(), Some(line(&[0.5])));
        let waiting = thread::spawn(move || second.next());
        levels.close();
        assert_eq!(waiting.join().unwrap(), None);
        assert_eq!(first.next(), Some(line(&[0.5])));
        assert_eq!(first.next(), None);
        assert_eq!(levels.join().next(), None);
    }

    #[test]
    fn the_thread_collects_what_was_measured_and_ends_with_the_levels() {
        let levels = Levels::new(1);
        let running = thread::spawn({
            let levels = levels.clone();
            move || levels.run()
        });
        for _ in 0..2 {
            let reader = levels.join();
            levels.meter().measure(|_| &[0.5]);
            assert_eq!(reader.next().unwrap().peaks, [-6.0]);
            drop(reader);
        }
        levels.close();
        running.join().unwrap();
    }
}
