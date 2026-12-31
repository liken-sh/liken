//! A small neural net that hears chords in a song. It needs some seconds of what comes after a
//! chord, so it only helps where people hear the song later. ../net/README.md has the format of its
//! files.

mod convolution;
mod memory;
mod model;
mod norm;
mod octaves;
mod tensors;

pub use model::{
    DESCRIPTION_FILE, FORMAT, KIND, Mix, Model, NORM_INPUT, NORM_LAYERS, Sure, SureNext,
};

use std::sync::Arc;

use convolution::{Convolution, bend, exp};
use memory::Recall;
use norm::Norm;
use octaves::{IN_OCTAVE, Spectrum};

/// The sample rate of the sound that the net hears.
pub const RATE: u32 = 22050;

/// How many numbers a frame has: seven octaves with thirds of a semitone.
pub const BINS: usize = 252;

/// How many numbers an answer has: 12 major chords from C on, 12 minor ones, and none.
pub const CHANCES: usize = 25;

const LAYERS: usize = 10;

/// A net has 12 major chords and 12 minor ones, or no chord and then 6 kinds of 12.
const FEW_ANSWERS: usize = 24;
const MOST_ANSWERS: usize = 73;

/// How much sound the norms know, in seconds. The nets learned with this.
const LOUDNESS: usize = 20;

/// How far an answer goes back, in seconds. The splitter is 6 to 8 s late, and an answer can be a
/// second old when somebody reads it.
const GOES_BACK: usize = 9;

/// How many steps are kept, which is more than an answer has.
const STEPS_KEPT: usize = 100;

// The kinds of chords that the net knows, in its order.
const MAJOR: usize = 0;
const MINOR: usize = 1;
const SUSPENDED_FOURTH: usize = 2;
const SUSPENDED_SECOND: usize = 3;
const DIMINISHED: usize = 4;
const AUGMENTED: usize = 5;

/// How many bins become one after a layer, and how many bins a layer loses.
const POOLED: [usize; LAYERS] = [1, 1, 3, 1, 1, 3, 1, 4, 1, 1];
const NARROWS: [usize; LAYERS] = [0, 0, 0, 0, 0, 0, 0, 0, 2, 2];

/// What one convolution needs.
struct Layer {
    /// The last frames that came in, and how many came in.
    frames: [Vec<f32>; 3],
    count: usize,
    /// The planes before the norm.
    out: Vec<f32>,
    norm: Norm,
    pool: usize,
}

impl Layer {
    fn new(convolution: &Convolution, index: usize, bins: usize, loudness: usize) -> Self {
        Self {
            frames: std::array::from_fn(|_| vec![0.0; convolution.from * (bins + 2)]),
            count: 0,
            out: vec![0.0; convolution.to * (bins - NARROWS[index] + 2)],
            norm: Norm::new(convolution.to, loudness),
            pool: POOLED[index],
        }
    }

    fn newest(&mut self) -> &mut [f32] {
        &mut self.frames[self.count % 3]
    }

    fn run(&mut self, convolution: &Convolution) {
        let at = |ago: usize| &self.frames[(self.count + ago) % 3][..];
        convolution.run(&mut self.out, at(0), at(1), at(2));
    }

    /// Writes the planes with the norm, the pooling, and the SELU, each with some empty bins at
    /// both ends. The SELU keeps the order of numbers, so it costs less after the pooling.
    fn finish(&mut self, planes: usize, out: &mut [f32], empty: usize, norms: bool) {
        let wide = self.out.len() / planes;
        let bins = (wide - 2) / self.pool;
        for plane in 0..planes {
            let from = &self.out[plane * wide..][1..wide - 1];
            let (middle, scale) = if norms {
                let (average, variance) = self.norm.hear(plane, from);
                (average as f32, (1.0 / (variance + 1e-5).sqrt()) as f32)
            } else {
                (0.0, 1.0)
            };
            let row = &mut out[plane * (bins + 2 * empty) + empty..][..bins];
            for (out, pool) in row.iter_mut().zip(from.chunks_exact(self.pool)) {
                let most =
                    pool.iter().copied().fold(
                        pool[0],
                        |most, value| if value > most { value } else { most },
                    );
                *out = bend((most - middle) * scale);
            }
        }
        self.norm.next();
    }
}

/// Hears one stream of sound.
pub struct Net {
    model: Arc<Model>,
    spectrum: Spectrum,
    tuning: f64,
    /// Of what comes in.
    level: Norm,
    layers: Vec<Layer>,

    /// How many frames came out of the last layer.
    heard: usize,
    /// The last of them, plane by plane, without empty bins.
    last: Vec<f32>,
    ahead: Recall,
    back: Recall,
    /// The last frames: what `ahead` says to the answer, and what goes into the gates of `back`.
    past: Vec<Vec<f32>>,
    logits: Vec<f32>,

    /// The last answer in steps of a tenth of a second, from `first` to before `end`.
    sums: Vec<[f32; CHANCES]>,
    first: usize,
    end: usize,
}

impl Net {
    /// Returns a net that has heard nothing.
    pub fn new(model: Arc<Model>) -> Self {
        let frames = f64::from(RATE) / model.hop as f64;
        Self::with(
            model,
            (LOUDNESS as f64 * frames) as usize,
            (GOES_BACK as f64 * frames) as usize,
        )
    }

    /// Returns one whose norms know so many frames, and whose answers go back so many.
    fn with(model: Arc<Model>, loudness: usize, goes_back: usize) -> Self {
        let mut bins = BINS;
        let mut layers = Vec::with_capacity(LAYERS);
        for (index, convolution) in model.convolutions.iter().enumerate() {
            layers.push(Layer::new(convolution, index, bins, loudness));
            bins = (bins - NARROWS[index]) / POOLED[index];
        }
        Self {
            spectrum: Spectrum::new(model.hop),
            tuning: 0.0,
            level: Norm::new(1, loudness),
            layers,
            heard: 0,
            last: vec![0.0; model.ahead.inputs],
            ahead: model.ahead.empty(),
            back: model.back.empty(),
            past: vec![vec![0.0; model.answers + 4 * model.back.cells]; goes_back],
            logits: vec![0.0; model.answers],
            sums: vec![[0.0; CHANCES]; STEPS_KEPT],
            first: 0,
            end: 0,
            model,
        }
    }

    /// Forgets everything.
    pub fn restart(&mut self) {
        for layer in &mut self.layers {
            layer.count = 0;
            for frame in &mut layer.frames {
                frame.fill(0.0);
            }
            layer.norm.reset();
        }
        self.spectrum.reset();
        self.level.reset();
        self.tuning = 0.0;
        (self.heard, self.first, self.end) = (0, 0, 0);
        self.ahead.reset();
    }

    /// How much the arithmetic counts and how much the net, where both know something.
    pub fn weights(&self) -> Mix {
        self.model.mix
    }

    /// How likely a root has to be, so that a chord sounds at all.
    pub fn sounds(&self) -> f64 {
        self.model.sounds
    }

    /// The limits of the model for what is sure.
    pub fn sure(&self) -> Sure {
        self.model.sure
    }

    /// Says how far the music is from 440 Hz, in semitones, until somebody says it again.
    pub fn tune(&mut self, semitones: f64) {
        self.tuning = semitones;
    }

    /// Takes the next sample. Full scale is 1.
    pub fn hear(&mut self, sample: f32) {
        if let Some(frame) = self.spectrum.hear(sample).copied() {
            self.hear_frame(&frame);
        }
    }

    /// Takes a frame as it comes out of the spectrum.
    fn hear_frame(&mut self, frame: &[f32; BINS]) {
        let row = &mut self.layers[0].newest()[1..=BINS];
        retune(frame, row, self.tuning);
        if !self.model.norms {
            self.level.compress(row);
        }
        self.pass();
    }

    /// Takes the newest frame up through the layers. Each layer needs the frame after the one that
    /// it makes, so the end of the net is as many frames behind as it has layers.
    fn pass(&mut self) {
        let norms = self.model.norms;
        for index in 0..LAYERS {
            let convolution = &self.model.convolutions[index];
            let (these, above) = self.layers.split_at_mut(index + 1);
            let layer = &mut these[index];
            layer.count += 1;
            if layer.count == 1 {
                return;
            }
            layer.run(convolution);
            match above.first_mut() {
                Some(next) => layer.finish(convolution.to, next.newest(), 1, norms),
                None => layer.finish(convolution.to, &mut self.last, 0, norms),
            }
        }
        self.remember();
    }

    /// Keeps what both directions need of a frame.
    fn remember(&mut self) {
        let model = &self.model;
        model.ahead.hear(&self.last, &mut self.ahead);
        let slot = self.heard % self.past.len();
        // Both are the same in each run back, so they're worth keeping.
        let (answer, gates) = self.past[slot].split_at_mut(model.answers);
        answer.copy_from_slice(&model.answer_constant);
        model.from_ahead.add_product(answer, &self.ahead.out);
        model.back.listen(&self.last, gates);
        self.heard += 1;
    }

    /// Goes back from the newest frame. All chances until the next answer come from this one, so
    /// what was heard since the last one changes those of the frames before it too. The newest
    /// frames have few after them, and are less certain.
    pub fn answer(&mut self) {
        self.back.reset();
        let oldest = self.heard.saturating_sub(self.past.len());
        self.end = self.step_of(self.heard); // This frame is still to come, so its step isn't complete.
        self.first = self.step_of(oldest);
        if oldest > 0 && self.step_of(oldest - 1) == self.first {
            self.first += 1;
        }
        for step in self.first..self.end {
            self.sums[step % STEPS_KEPT] = [0.0; CHANCES];
        }
        for frame in (oldest..self.heard).rev() {
            let (answer, gates) = self.past[frame % self.past.len()].split_at(self.model.answers);
            self.model.back.go_on(gates, &mut self.back);
            let step = self.step_of(frame);
            if step >= self.first && step < self.end {
                self.logits.copy_from_slice(answer);
                self.model
                    .from_back
                    .add_product(&mut self.logits, &self.back.out);
                count(&mut self.logits, &mut self.sums[step % STEPS_KEPT]);
            }
        }
    }

    /// The tenth of a second whose middle is nearest to a frame. A frame between two belongs to the
    /// later one.
    fn step_of(&self, frame: usize) -> usize {
        let rate = RATE as usize;
        (20 * self.model.hop * frame + rate) / (2 * rate)
    }

    /// How likely each chord is in a step of the last answer. The step i is the sound around i
    /// tenths of a second after the first sample. There's nothing for a step that the answer
    /// doesn't have, and when weights that make no sense gave no number.
    pub fn chances(&self, step: usize) -> Option<[f32; CHANCES]> {
        if step < self.first || step >= self.end {
            return None;
        }
        let sums = self.sums[step % STEPS_KEPT];
        let all = sums.iter().fold(0.0, |all, value| all + value);
        (all > 0.0).then(|| sums.map(|value| value / all))
    }
}

/// Moves a frame to 440 Hz.
fn retune(frame: &[f32; BINS], row: &mut [f32], tuning: f64) {
    let thirds = tuning * IN_OCTAVE as f64 / 12.0;
    let whole = thirds.floor();
    let rest = (thirds - whole) as f32;
    for (i, out) in row.iter_mut().enumerate() {
        let low = (i as isize + whole as isize).clamp(0, BINS as isize - 1) as usize;
        *out = frame[low] * (1.0 - rest) + frame[(low + 1).min(BINS - 1)] * rest;
    }
}

/// Adds the answer for a frame to its step.
fn count(logits: &mut [f32], sum: &mut [f32; CHANCES]) {
    let most = logits.iter().copied().fold(f32::NEG_INFINITY, f32::max);
    let mut all = 0.0;
    for value in logits.iter_mut() {
        *value = exp(*value - most);
        all += *value;
    }
    if logits.len() == FEW_ANSWERS {
        for (sum, value) in sum.iter_mut().zip(logits) {
            *sum += *value / all;
        }
        return;
    }
    let kind = |kind: usize, root: usize| logits[1 + 12 * kind + root] / all;
    for root in 0..12 {
        let either = (kind(SUSPENDED_FOURTH, root) + kind(SUSPENDED_SECOND, root)) / 2.0;
        sum[root] += kind(MAJOR, root) + kind(AUGMENTED, root) + either;
        sum[12 + root] += kind(MINOR, root) + kind(DIMINISHED, root) + either;
    }
    sum[24] += logits[0] / all;
}

#[cfg(test)]
mod tests;
