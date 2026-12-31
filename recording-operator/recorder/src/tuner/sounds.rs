//! The made-up sounds of `testdata/tuner-sounds.jsonl`, and what the tuner in Go heard in
//! each one. That tuner was here before this one, and wrote the file.
//!
//! The file has no samples, only what makes them. So this uses nothing but the operations
//! that IEEE 754 defines to the last bit, and no sine of the C library. Each line has a hash
//! of its samples, which says that both programs heard the same.

use serde::Deserialize;

/// One line of the file.
#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Sound {
    pub name: String,
    pub rate: u32,
    samples: usize,
    channels: Vec<Vec<Part>>,
    hash: u32,
    /// For each channel, what the detector found at the end of each block, in hertz. 0 is no
    /// pitch, also while there isn't enough sound yet.
    pub detected: Vec<Vec<f64>>,
    /// For each channel, the pitch that the ear showed after each block.
    pub pitches: Vec<Vec<f64>>,
    /// The same with 1 for the pitch of a chord.
    pub several: Vec<String>,
    /// 1 for each block after which somebody held a note.
    pub plays: String,
}

/// What sounds in a channel. A channel is the sum of its parts.
#[derive(Debug, Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct Part {
    hertz: f64,
    /// The amplitude of each partial.
    amplitudes: Vec<f64>,
    /// Partial n is sharp by the square root of (1 + this * n * n) / (1 + this).
    stiffness: f64,
    /// How fast the partials die away, for each second: the first number, and n times the
    /// second.
    fall: [f64; 2],
    /// The share by which the pitch goes up and down, and how often in a second.
    vibrato: [f64; 2],
    /// In hertz for each second.
    glide: f64,
    /// The number of samples after which the partials begin again.
    every: usize,
    /// The standard deviation of noise, and where its random numbers start.
    noise: f64,
    seed: u64,
    offset: f64,
    /// The first sample, and the one after the last. 0 is the end of the sound.
    from: usize,
    to: usize,
}

impl Sound {
    pub fn read(line: &str) -> Self {
        serde_json::from_str(line).unwrap()
    }

    /// The samples of each channel, as 16-bit numbers divided by 32768.
    pub fn render(&self) -> Vec<Vec<f32>> {
        let mut hash = 2_166_136_261_u32;
        let mut channels = Vec::new();
        for parts in &self.channels {
            let mut sum = vec![0.0; self.samples];
            for part in parts {
                part.add(&mut sum, f64::from(self.rate));
            }
            let samples = sum.iter().map(|value| {
                let sample = (32768.0 * value).round().clamp(-32768.0, 32767.0) as i16;
                hash = (hash ^ u32::from(sample as u16)).wrapping_mul(16_777_619);
                f32::from(sample) / 32768.0
            });
            channels.push(samples.collect());
        }
        assert_eq!(hash, self.hash, "the samples of {}", self.name);
        channels
    }
}

impl Part {
    fn add(&self, sum: &mut [f64], rate: f64) {
        let end = if self.to == 0 { sum.len() } else { self.to };
        let mut random = Random(self.seed);
        let mut waves: Vec<(f64, f64)> = Vec::new();
        for (at, out) in sum[self.from..end].iter_mut().enumerate() {
            if at == 0 || self.every > 0 && at % self.every == 0 {
                let start = |(index, amplitude): (usize, &f64)| {
                    (fraction((index + 1) as f64 * 0.618), *amplitude)
                };
                waves = self.amplitudes.iter().enumerate().map(start).collect();
            }
            let mut value = self.offset;
            if self.noise > 0.0 {
                value += self.noise * random.normal();
            }
            let seconds = at as f64 / rate;
            let sway = self.vibrato[0] * sine(self.vibrato[1] * seconds);
            let hertz = self.hertz * (1.0 + sway) + self.glide * seconds;
            for (index, (turns, amplitude)) in waves.iter_mut().enumerate() {
                let number = (index + 1) as f64;
                value += *amplitude * sine(*turns);
                let sharp =
                    ((1.0 + self.stiffness * number * number) / (1.0 + self.stiffness)).sqrt();
                *turns = fraction(*turns + number * hertz * sharp / rate);
                *amplitude *= 1.0 - (self.fall[0] + self.fall[1] * number) / rate;
            }
            *out += value;
        }
    }
}

fn fraction(value: f64) -> f64 {
    value - value.floor()
}

/// The sine of some turns, by its series.
fn sine(turns: f64) -> f64 {
    let turns = fraction(turns);
    let (turns, sign) = if turns >= 0.5 {
        (turns - 0.5, -1.0)
    } else {
        (turns, 1.0)
    };
    let turns = if turns > 0.25 { 0.5 - turns } else { turns };
    let x = turns * std::f64::consts::TAU;
    let mut series = 1.0;
    for n in [17.0, 15.0, 13.0, 11.0, 9.0, 7.0, 5.0, 3.0] {
        series = 1.0 - x * x / (n * (n - 1.0)) * series;
    }
    sign * (x * series)
}

/// SplitMix64.
struct Random(u64);

impl Random {
    fn next(&mut self) -> u64 {
        self.0 = self.0.wrapping_add(0x9E37_79B9_7F4A_7C15);
        let z = (self.0 ^ self.0 >> 30).wrapping_mul(0xBF58_476D_1CE4_E5B9);
        let z = (z ^ z >> 27).wrapping_mul(0x94D0_49BB_1331_11EB);
        z ^ z >> 31
    }

    /// The sum of 12 numbers from 0 to 1, less 6, is close to a normal distribution.
    fn normal(&mut self) -> f64 {
        (0..12).fold(-6.0, |sum, _| {
            sum + (self.next() >> 11) as f64 / 9_007_199_254_740_992.0
        })
    }
}
