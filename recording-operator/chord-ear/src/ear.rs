//! Hears chords in one stream of sound. It's arithmetic and nothing else.

mod alone;
mod attacks;
mod beats;
mod filter;
mod fourier;
mod glance;
mod history;
mod keys;
mod next;
mod notes;
mod resample;
mod second;
mod spectrum;
mod state;
mod strikes;
mod table;
mod timeline;

use std::collections::VecDeque;
use std::sync::LazyLock;

pub use beats::Beat;
pub use second::SecondNet;

use crate::net::Sure;
use crate::{Nanos, SECOND};
use alone::Alone;
use attacks::Attacks;
use beats::{Beats, CLEAR_AFTER, frame_of};
use filter::{CHORDS, Filter, LOOK_BACK, TRUST};
use glance::Glance;
use notes::fit;
use resample::Resampler;
use second::SecondHearing;
use spectrum::{
    BINS, EAR_RATE, HOP, LONG_WINDOW, NOTES_HEARD, SHORT_WINDOW, SPLIT_BIN, Tuning, Window, retune,
    whiten,
};
use strikes::{STRIKE_AFTER, STRIKE_HOP, Strikes};
use table::LEARNED;
use timeline::Timeline;

/// How many chords of the past a [`State`] has.
pub const MOST_HEARD: usize = 32;

/// How many strikes an ear keeps. They are at least 0.08 s apart, so these are from 40 s or more.
const STRIKES_KEPT: usize = 512;

/// The loudness under which nothing sounds, about -74 dB of full scale. It's the only thing here that
/// depends on the level, so it's far below a soft passage on a phone at half of its volume. The noise
/// of an input that nobody uses is about 20 dB lower.
const QUIETEST: f64 = 2e-4;

/// Over how many frames the numbers that the names come from are an average.
const SMOOTHED: usize = 3;

// After a strike, the filter gets a smaller chance of a change in the frame where a new chord is
// clear, and nearly none in the others, because a string that rings on is no new chord.
const ON_STRIKE: f64 = 0.2;
const BETWEEN_STRIKE: f64 = 0.01;

/// Hears one stream of sound.
pub struct Ear {
    rate: u32,
    /// How many samples it heard, at the rate of the sound.
    heard: u64,
    convert: Resampler,

    /// The last sound, at EAR_RATE, and where the next sample goes.
    ring: Vec<f32>,
    at: usize,
    in_hop: usize,
    /// The sum of the squares of this hop.
    loud: f64,
    long: Window,
    short: Window,
    tuning: Tuning,
    last: [[f64; NOTES_HEARD]; SMOOTHED],

    filter: Filter,
    names: Timeline,
    clock: Beats,
    fresh: bool,

    alone: Alone,
    /// How many samples it heard, at EAR_RATE.
    samples: u64,
    strikes: Strikes,
    attacks: Attacks,
    /// Where the attacks were, the oldest first.
    struck: VecDeque<Nanos>,
    glance: Glance,
    /// The frame in which a chord that was just struck is clear.
    changes: i64,

    second: Option<Box<SecondHearing>>,
}

impl Ear {
    /// Returns an ear for one channel of sound with this many samples a second. Rates from 8000 to
    /// 192000 work.
    pub fn new(rate: u32) -> Result<Self, String> {
        if !(8000..=192_000).contains(&rate) {
            return Err("the sample rate has to be between 8000 and 192000".into());
        }
        Ok(Self {
            rate,
            heard: 0,
            convert: Resampler::new(rate as usize, EAR_RATE),
            ring: vec![0.0; 2 * LONG_WINDOW],
            at: 0,
            in_hop: 0,
            loud: 0.0,
            long: Window::new(LONG_WINDOW),
            short: Window::new(SHORT_WINDOW),
            tuning: Tuning::new(),
            last: [[0.0; NOTES_HEARD]; SMOOTHED],
            filter: Filter::new(LOOK_BACK),
            names: Timeline::new(LOOK_BACK, Sure::default()),
            clock: Beats::new(),
            fresh: false,
            alone: Alone::default(),
            samples: 0,
            strikes: Strikes::new(),
            attacks: Attacks::default(),
            struck: VecDeque::with_capacity(STRIKES_KEPT),
            glance: Glance::new(),
            changes: 0,
            second: None,
        })
    }

    /// Returns an ear that also asks a net, for places that are some seconds back. The net works only
    /// after [`Ear::later`].
    pub fn with_net(rate: u32, net: Box<dyn SecondNet + Send>) -> Result<Self, String> {
        let ear = Self::new(rate)?;
        Ok(Self {
            second: Some(Box::new(SecondHearing::new(rate as usize, net))),
            ..ear
        })
    }

    /// Says whether somebody will ask for places that are some seconds back. That's when a net is
    /// worth its work.
    pub fn later(&mut self, on: bool) {
        if let Some(second) = &mut self.second {
            second.wanted = on;
        }
    }

    /// Says that no more sound comes before the next [`Ear::restart`]. A person who hears the song
    /// later still asks for its last seconds.
    pub fn end(&mut self) {
        if let Some(second) = &mut self.second {
            second.end();
        }
    }

    /// Takes the next samples, of any number. Full scale is 1. Channels that belong together, as the
    /// two of a phone, have to be mixed to one before. It returns true when a [`State`] can differ
    /// from the one before.
    pub fn hear(&mut self, samples: &[f32]) -> bool {
        self.fresh = false;
        for &sample in samples {
            self.convert.push(sample);
            while let Some(sample) = self.convert.pull() {
                self.sample(sample);
            }
            if let Some(second) = self.second.as_mut().filter(|second| second.on) {
                second.sample(sample);
            }
        }
        self.heard += samples.len() as u64;
        self.fresh
    }

    /// How much sound the ear has heard, and the time of its next sample.
    pub fn heard(&self) -> Nanos {
        (self.heard as f64 / f64::from(self.rate) * SECOND as f64) as Nanos
    }

    /// Where somebody struck strings or keys, the oldest first. An ear knows a strike a few hundredths
    /// of a second after it.
    pub fn strikes(&self) -> impl DoubleEndedIterator<Item = Nanos> {
        self.struck.iter().copied()
    }

    /// Tells the ear about a beat of a clock that it can trust. Beats come in order, and at the latest
    /// a tenth of a second after they were played. One that is still to come is better, because the
    /// ear can then place the next chord. While beats come, chords change only on beats.
    pub fn beat(&mut self, beat: Beat) {
        self.clock.add(beat);
    }

    /// Says that no more beats come. Those that are still to come don't count.
    pub fn clock_stopped(&mut self) {
        self.clock.reset();
    }

    /// Forgets everything, for another song, or after a gap whose length nobody knows. The next
    /// sample is at 0 again.
    pub fn restart(&mut self) {
        (self.heard, self.at, self.in_hop, self.loud) = (0, 0, 0, 0.0);
        self.ring.fill(0.0);
        self.last = [[0.0; NOTES_HEARD]; SMOOTHED];
        self.convert.reset();
        self.tuning.reset();
        self.filter.reset();
        self.names.reset();
        self.clock.reset();
        (self.samples, self.changes) = (0, 0);
        self.alone.reset();
        self.strikes.reset();
        self.attacks = Attacks::default();
        self.struck.clear();
        self.glance.reset();
        if let Some(second) = &mut self.second {
            second.reset();
        }
    }

    /// Takes one sample at EAR_RATE.
    fn sample(&mut self, value: f32) {
        self.ring[self.at] = value;
        self.at = (self.at + 1) % self.ring.len();
        self.loud += f64::from(value) * f64::from(value);
        self.in_hop += 1;
        if self.in_hop == HOP {
            self.frame((self.loud / HOP as f64).sqrt());
            (self.in_hop, self.loud, self.fresh) = (0, 0.0, true);
        }
        self.samples += 1;
        if self.samples.is_multiple_of(STRIKE_HOP as u64) && self.strikes.hear(&self.ring, self.at)
        {
            self.struck();
        }
        if self.attacks.hear(value) {
            self.keep_strike();
        }
        if self.glance.due(self.samples) {
            self.look();
            self.fresh = true;
        }
    }

    /// Is for a strike that was some looks ago.
    fn struck(&mut self) {
        let struck = self.samples - (STRIKE_AFTER * STRIKE_HOP) as u64;
        self.changes = frame_of(struck as i64 * SECOND / EAR_RATE as i64) + CLEAR_AFTER;
        self.glance.strike(struck);
    }

    /// Keeps the place of a strike for the caller.
    fn keep_strike(&mut self) {
        if self.struck.len() == STRIKES_KEPT {
            self.struck.pop_front();
        }
        let struck = self.samples.saturating_sub(Attacks::AGO);
        self.struck
            .push_back(struck as i64 * SECOND / EAR_RATE as i64);
        self.fresh = true;
    }

    /// Hears a tenth of a second.
    fn frame(&mut self, loudness: f64) {
        let mut raw = [0.0; BINS];
        self.long
            .measure(&self.ring, self.at, &mut raw, 0..SPLIT_BIN);
        self.short
            .measure(&self.ring, self.at, &mut raw, SPLIT_BIN..BINS);
        let tuning = self.tuning.hear(&raw);
        let heard = fit(&whiten(&retune(&raw, tuning)));

        let number = self.names.count;
        self.last[number % SMOOTHED] = heard.notes;
        self.alone.hear(&heard.classes);
        let mut mean = [0.0; NOTES_HEARD];
        for ago in 0..SMOOTHED {
            // Before the third frame, the first one stands for those that are missing.
            for (mean, value) in mean
                .iter_mut()
                .zip(&self.last[number.saturating_sub(ago) % SMOOTHED])
            {
                *mean += value / SMOOTHED as f64;
            }
        }
        let fits = score(&mean).map(|fit| fit * TRUST);
        let quiet = loudness < QUIETEST;
        let change = self.clock.change(number as i64);
        let live = match () {
            () if !self.clock.is_empty() || !self.glance.believed() => change,
            () if number as i64 == self.changes => ON_STRIKE,
            () => BETWEEN_STRIKE,
        };
        self.filter.hear(&fits, quiet, live);
        self.names.add();
        self.filter
            .back(|ago, likely| self.names.revise(ago, likely));
        self.names.finish();
        self.names.guess(&self.filter);
        self.glance.prove(&self.names);
        if let Some(second) = &mut self.second {
            second.hear(&fits, quiet, change, tuning);
        }
    }
}

/// Says how well each chord fits the numbers of a frame, as logarithms. It's one table, turned to 12
/// roots.
fn score(heard: &[f64; NOTES_HEARD]) -> [f64; CHORDS] {
    let mut out = [0.0; CHORDS];
    for (out, row) in out.as_chunks_mut::<12>().0.iter_mut().zip(&LEARNED) {
        for (root, out) in out.iter_mut().enumerate() {
            *out = (0..12).fold(row[NOTES_HEARD], |sum, i| {
                let class = (i + root) % 12;
                sum + (row[i] * heard[class] + row[12 + i] * heard[12 + class])
            });
        }
    }
    let most = out.iter().copied().fold(f64::NEG_INFINITY, f64::max);
    let all: f64 = out.iter().map(|value| (value - most).exp()).sum();
    out.map(|value| value - (most + all.ln()))
}

/// What the ear knows at one place of the sound. A caller keeps one and gives it to [`Ear::at`] again,
/// so nothing is allocated.
#[derive(Clone, Debug, PartialEq)]
pub struct State {
    /// The length of a beat, and 0 when it's unknown.
    pub beat: Nanos,

    /// Whether somebody plays one note at a time. Then there's no name, and no `now`. It's only known
    /// at the newest place of an ear without a delay.
    pub alone: bool,

    /// The chord that sounds, and nothing in silence. When something sounds without a name, it isn't
    /// sure.
    pub now: Option<Heard>,

    /// The chord after it, without its end, when the ear can say.
    pub next: Option<Heard>,

    /// The chords before `now`, the oldest first.
    pub past: Vec<Heard>,
}

impl Default for State {
    fn default() -> Self {
        Self {
            beat: 0,
            alone: false,
            now: None,
            next: None,
            past: Vec::with_capacity(MOST_HEARD),
        }
    }
}

impl State {
    fn reset(&mut self) {
        (self.beat, self.alone, self.now, self.next) = (0, false, None, None);
        self.past.clear();
    }
}

/// A chord with its place in the sound. Sure means that in the songs of our tests, 9 of 10 such chords
/// were right. For a `next`, it was 17 of 20.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Heard {
    pub chord: Chord,
    pub from: Nanos,
    /// 0 when nobody knows it yet.
    pub to: Nanos,
    pub sure: bool,
}

/// The third of a chord.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Third {
    /// Nobody heard it clearly. The name of the chord has a 5, as A5.
    None,
    Major,
    Minor,
}

/// A chord as people write it over a song.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Chord {
    /// From 0 for C to 11 for B.
    pub root: u8,
    pub third: Third,
}

impl Chord {
    /// The name that midi-operator/chord writes and reads, such as Am, F#, or A5.
    pub fn name(self) -> &'static str {
        &NAMES[self.third as usize][usize::from(self.root % 12)]
    }
}

/// The names are made once, so that one costs nothing later.
static NAMES: LazyLock<[[String; 12]; 3]> = LazyLock::new(|| {
    [0, 4, 3].map(|third| {
        std::array::from_fn(|root| {
            let numbers = [root as u8, root as u8, third, 7, 0];
            chord::Chord::from_numbers(numbers)
                .map(|chord| chord.to_string())
                .unwrap_or_default()
        })
    })
});
