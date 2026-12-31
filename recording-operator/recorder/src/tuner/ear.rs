//! What the tuner hears in the sound of one audio interface. It has only the last quarter of
//! a second of each channel in memory. Nothing here waits for anything.

use std::collections::VecDeque;

use super::pitch::{Detector, QUIETEST_NOTE, decibels};
use super::track::Track;

/// The ear takes the sound in blocks of 50 ms, which is also how often the screen can get a
/// line.
pub const BLOCKS_PER_SECOND: u32 = 20;

/// How many channels the detector looks at. The others cost almost nothing.
const LISTENED_CHANNELS: usize = 3;

/// How much sound decides which channels are the loudest.
const LEVEL_BLOCKS: usize = 4;

/// What a channel that shows its pitch counts more, in decibels. Two channels that are almost
/// as loud then don't take turns.
const PREFERRED: f64 = 6.0;

/// How long the note of a louder channel can still sound in another microphone, after the
/// player went on to the next one.
const ECHO_BLOCKS: usize = 5;

/// How many cents the same note can differ between two microphones.
const SAME_NOTE: f64 = 60.0;

/// The level from which on somebody plays, in dBFS. The live view of `control` has the same
/// one for a signal.
const SOUND_STARTS: f64 = -45.0;

/// The pitch of a channel in hertz.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Pitch {
    pub hertz: f64,
    /// It is the common pitch of some strings, below all of them, and nobody plays it.
    pub several: bool,
}

/// What the ear heard in a block.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Heard {
    /// The pitch of each channel, in the order of the channels.
    pub pitches: Vec<Option<Pitch>>,
    /// Somebody holds a note.
    pub plays: bool,
}

/// Follows the pitch of some channels of an interface.
pub struct Ear {
    detector: Detector,
    channels: Vec<Channel>,
}

struct Channel {
    sound: Vec<f32>,
    powers: [f64; LEVEL_BLOCKS],
    level: f64,
    track: Track,
    /// The pitch of the last blocks, the newest first.
    recent: VecDeque<Option<f64>>,
    /// The last result had the pitch of this channel.
    shown: bool,
    /// The last pitch was the one of a chord.
    several: bool,
}

impl Ear {
    pub fn new(rate: u32, channels: usize) -> Self {
        let detector = Detector::new(rate);
        let channel = || Channel {
            sound: vec![0.0; detector.window()],
            powers: [0.0; LEVEL_BLOCKS],
            level: 0.0,
            track: Track::default(),
            recent: VecDeque::from([None; ECHO_BLOCKS]),
            shown: false,
            several: false,
        };
        let channels = (0..channels).map(|_| channel()).collect();
        Self { detector, channels }
    }

    /// Takes one block: the samples of the first channel, then of the second, and so on.
    pub fn hear(&mut self, block: &[f32]) -> Heard {
        let frames = block.len() / self.channels.len();
        for (channel, samples) in self.channels.iter_mut().zip(block.chunks_exact(frames)) {
            channel.take(samples);
        }
        let mut loudest: Vec<usize> = (0..self.channels.len()).collect();
        // The sort is stable, so of two channels that are as loud, the first one is first.
        loudest.sort_by(|a, b| {
            self.channels[*b]
                .rank()
                .total_cmp(&self.channels[*a].rank())
        });
        for (place, index) in loudest.iter().enumerate() {
            let channel = &mut self.channels[*index];
            let mut hertz = None;
            if place < LISTENED_CHANNELS && channel.level >= QUIETEST_NOTE {
                hertz = self.detector.detect(&channel.sound);
            }
            if let Some(hertz) = hertz {
                channel.several = self.detector.is_several(hertz);
            }
            channel.track.hear(hertz);
            channel.recent.pop_back();
            channel.recent.push_front(channel.track.hertz());
        }
        let mut heard = Heard {
            pitches: vec![None; self.channels.len()],
            plays: false,
        };
        for (place, index) in loudest.iter().enumerate() {
            let channel = &self.channels[*index];
            let louder = loudest[..place].iter().map(|index| &self.channels[*index]);
            let hertz = channel
                .track
                .hertz()
                .filter(|hertz| !louder.into_iter().any(|louder| louder.echoes(*hertz)));
            if let Some(hertz) = hertz {
                let several = channel.several;
                heard.pitches[*index] = Some(Pitch { hertz, several });
                heard.plays |= channel.track.holds() && channel.level >= SOUND_STARTS;
            }
            self.channels[*index].shown = hertz.is_some();
        }
        heard
    }
}

impl Channel {
    fn take(&mut self, samples: &[f32]) {
        // A block can be longer than the window at a high rate.
        let fresh = &samples[samples.len().saturating_sub(self.sound.len())..];
        self.sound.copy_within(fresh.len().., 0);
        let kept = self.sound.len() - fresh.len();
        // Full scale is 1, and a value that isn't a number would stay in the level.
        for (sound, sample) in self.sound[kept..].iter_mut().zip(fresh) {
            *sound = if sample.is_nan() {
                0.0
            } else {
                sample.clamp(-1.0, 1.0)
            };
        }
        let (mut sum, mut squares) = (0.0, 0.0);
        for sample in &self.sound[kept..] {
            let sample = f64::from(*sample);
            sum += sample;
            squares += sample * sample;
        }
        let count = fresh.len() as f64;
        let mean = sum / count;
        self.powers.rotate_right(1);
        self.powers[0] = squares / count - mean * mean;
        let power: f64 = self.powers.iter().map(|p| p / LEVEL_BLOCKS as f64).sum();
        self.level = decibels(power);
    }

    fn rank(&self) -> f64 {
        if self.shown {
            self.level + PREFERRED
        } else {
            self.level
        }
    }

    /// Whether another channel with this pitch has only the note of this louder one, or an
    /// octave of it. A microphone also hears the instrument next to it.
    fn echoes(&self, hertz: f64) -> bool {
        self.recent.iter().flatten().any(|recent| {
            let octaves = (hertz / recent).log2();
            (octaves - octaves.round()).abs() * 1200.0 <= SAME_NOTE
        })
    }
}
