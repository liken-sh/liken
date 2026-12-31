//! Hears the last seconds again and again, with all that a net says about them by then. It's for a
//! person who hears the sound some seconds after the ear.

use super::beats::FRAME_TIME;
use super::filter::{CHORDS, Filter, TRUST};
use super::resample::Resampler;
use super::spectrum::EAR_RATE;
use super::timeline::Timeline;
use crate::net::{CHANCES, Mix, Net, RATE, Sure};
use crate::{Nanos, SECOND};

/// How many frames the second hearing goes back, 10 s. The splitter is 6 to 8 s late, and a hearing
/// can be a second old when somebody reads it. When the splitter is later than that, what a player
/// hears is final, and nothing else changes.
const REVISED: usize = 100;

/// How many frames lie between two second hearings.
const REVISED_EVERY: usize = 10;

const KEPT: usize = REVISED + REVISED_EVERY;

/// From where on the second hearing knows a place better than the first one. A net needs some
/// seconds of what follows.
const FAR_BACK: Nanos = 5 * SECOND;

/// Keeps a net that is wrong but certain from ruling a chord out.
const LEAST_CHANCE: f64 = 1e-3;

/// What the ear needs of a [`Net`], which says for each tenth of a second how likely each chord is.
pub trait SecondNet {
    /// Says how far the music is from 440 Hz, in semitones.
    fn tune(&mut self, semitones: f64);

    /// Takes the next sample, at [`RATE`].
    fn hear(&mut self, sample: f32);

    /// Goes back from the newest sound, so that all chances are new.
    fn answer(&mut self);

    /// How likely each chord is in a step of the last answer, when it has that step.
    fn chances(&self, step: usize) -> Option<[f32; CHANCES]>;

    /// Forgets everything.
    fn restart(&mut self);

    /// How much the arithmetic counts and how much the net, where there are both.
    fn weights(&self) -> Mix;

    /// How likely a root has to be for the net, so that a chord sounds at all. 0 is no limit.
    fn sounds(&self) -> f64;

    /// The limits for what is sure with this net. 0 is the usual one.
    fn sure(&self) -> Sure;
}

impl SecondNet for Net {
    fn tune(&mut self, semitones: f64) {
        Net::tune(self, semitones);
    }

    fn hear(&mut self, sample: f32) {
        Net::hear(self, sample);
    }

    fn answer(&mut self) {
        Net::answer(self);
    }

    fn chances(&self, step: usize) -> Option<[f32; CHANCES]> {
        Net::chances(self, step)
    }

    fn restart(&mut self) {
        Net::restart(self);
    }

    fn weights(&self) -> Mix {
        Net::weights(self)
    }

    fn sounds(&self) -> f64 {
        Net::sounds(self)
    }

    fn sure(&self) -> Sure {
        Net::sure(self)
    }
}

/// What the arithmetic found in a tenth of a second.
#[derive(Clone, Copy, Default)]
struct Frame {
    fits: [f64; CHORDS],
    quiet: bool,
    change: f64,
}

pub(super) struct SecondHearing {
    net: Box<dyn SecondNet + Send>,
    convert: Resampler,

    /// Whether the net should hear the sound, and whether it does.
    pub wanted: bool,
    pub on: bool,
    ended: bool,
    /// The first frame that the net heard.
    began: usize,

    frames: Vec<Frame>,
    count: usize,
    filter: Filter,
    pub names: Timeline,
}

impl SecondHearing {
    pub fn new(rate: usize, net: Box<dyn SecondNet + Send>) -> Self {
        Self {
            convert: Resampler::new(rate, RATE as usize),
            wanted: false,
            on: false,
            ended: false,
            began: 0,
            frames: vec![Frame::default(); KEPT],
            count: 0,
            filter: Filter::new(REVISED),
            names: Timeline::new(REVISED, net.sure()),
            net,
        }
    }

    pub fn reset(&mut self) {
        (self.on, self.ended, self.count) = (false, false, 0);
        self.filter.reset();
        self.names.reset();
    }

    /// Takes the next sample for the net.
    pub fn sample(&mut self, sample: f32) {
        self.convert.push(sample);
        while let Some(sample) = self.convert.pull() {
            self.net.hear(sample);
        }
    }

    /// Takes the next frame. The net only begins between two of them.
    pub fn hear(&mut self, fits: &[f64; CHORDS], quiet: bool, change: f64, tuning: f64) {
        self.frames[self.count % KEPT] = Frame {
            fits: *fits,
            quiet,
            change,
        };
        self.count += 1;
        self.net.tune(tuning);
        if self.count.is_multiple_of(REVISED_EVERY) {
            self.again();
        }
        if self.wanted == self.on {
            return;
        }
        self.on = self.wanted;
        if self.on {
            self.began = self.count;
            self.convert.reset();
            self.net.restart();
        }
    }

    /// Hears the last seconds once more. All that the net will ever say is there now, and what a
    /// person has heard already keeps its name.
    pub fn end(&mut self) {
        if self.on && !self.ended {
            self.again();
            self.ended = true;
        }
    }

    /// Goes forward over the last seconds from what the filter believed before them, and then back
    /// once.
    fn again(&mut self) {
        if self.on {
            self.net.answer();
        }
        let first = self.count.saturating_sub(REVISED);
        self.filter.rewind(first);
        for number in first..self.count {
            let mut one = self.frames[number % KEPT];
            if self.on {
                one.quiet = self.mix(number, &mut one.fits) || one.quiet;
            }
            self.filter.hear(&one.fits, one.quiet, one.change);
        }
        while self.names.count < self.count {
            self.names.add();
        }
        self.filter
            .back(|ago, likely| self.names.revise(ago, likely));
        self.names.finish();
        self.names.guess(&self.filter);
    }

    /// Adds what the net says about a frame, and reports whether the net hears no chord in it. The
    /// arithmetic can be sure of one in drums, whose kick has a pitch. The arithmetic is late by a
    /// frame.
    fn mix(&self, number: usize, fits: &mut [f64; CHORDS]) -> bool {
        let step = number.checked_sub(self.began + 1);
        let Some(chances) = step.and_then(|step| self.net.chances(step)) else {
            return false;
        };
        let most = (0..12)
            .map(|root| chances[root] + chances[root + 12])
            .fold(0.0, f32::max);
        let Mix { arithmetic, net } = self.net.weights();
        for (fit, chance) in fits.iter_mut().zip(chances) {
            *fit = arithmetic / TRUST * *fit + net * (f64::from(chance) + LEAST_CHANCE).ln();
        }
        f64::from(most) < self.net.sounds()
    }

    /// Whether a place is one that the second hearing can say something about, when the first one has
    /// heard this many frames.
    pub fn knows(&self, heard: usize, place: Nanos) -> bool {
        self.on
            && self.names.count > 0
            && (self.ended || heard as i64 * FRAME_TIME - place >= FAR_BACK)
    }
}

// A frame of the net's answer is as long as one of the ear.
const _: () = assert!(EAR_RATE / super::spectrum::HOP == 10);
