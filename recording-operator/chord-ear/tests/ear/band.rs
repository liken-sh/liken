//! A band makes music from nothing, so that the ear can be tested without anybody's recording. Its
//! strings, piano, bass, and drums are simple models of the real ones.

use std::f64::consts::PI;

use super::RATE;

/// How many samples a second has, for times.
const PER_SECOND: f64 = RATE as f64;

pub struct Band {
    seed: u64,
    /// How far the tuning is off, in semitones.
    pub cents: f64,
}

pub fn hertz(note: f64) -> f64 {
    440.0 * f64::powf(2.0, (note - 69.0) / 12.0)
}

impl Band {
    pub fn new(seed: u64) -> Self {
        let mut band = Self { seed, cents: 0.0 };
        band.cents = band.normal() * 0.22;
        band
    }

    fn random(&mut self) -> u64 {
        // This is SplitMix64.
        self.seed = self.seed.wrapping_add(0x9e37_79b9_7f4a_7c15);
        let mixed = (self.seed ^ self.seed >> 30).wrapping_mul(0xbf58_476d_1ce4_e5b9);
        let mixed = (mixed ^ mixed >> 27).wrapping_mul(0x94d0_49bb_1331_11eb);
        mixed ^ mixed >> 31
    }

    pub fn uniform(&mut self, from: f64, to: f64) -> f64 {
        from + (self.random() >> 11) as f64 / (1u64 << 53) as f64 * (to - from)
    }

    /// A number from the bell curve around 0.
    pub fn normal(&mut self) -> f64 {
        let far = (-2.0 * (1.0 - self.uniform(0.0, 1.0)).ln()).sqrt();
        far * (2.0 * PI * self.uniform(0.0, 1.0)).cos()
    }

    pub fn below(&mut self, end: usize) -> usize {
        (self.random() % end as u64) as usize
    }

    pub fn pick<T: Copy>(&mut self, from: &[T]) -> T {
        from[self.below(from.len())]
    }

    /// Picks a place of a list, each as often as its number says.
    pub fn weighted(&mut self, often: &[f64]) -> usize {
        let mut at = self.uniform(0.0, often.iter().sum());
        let found = often.iter().position(|each| {
            at -= each;
            at < 0.0
        });
        found.unwrap_or(often.len() - 1)
    }

    /// A string: what goes around in it loses its high notes first.
    pub fn pluck(&mut self, note: f64, samples: usize, ring: f64, bright: f64) -> Vec<f64> {
        let period = PER_SECOND / hertz(note + self.cents);
        let length = (period - 0.5) as usize;
        let rest = period - 0.5 - length as f64;
        let bend = (1.0 - rest) / (1.0 + rest);
        let at = ((length as f64 * self.uniform(0.1, 0.3)) as usize).max(1);
        let shape = |i: usize| {
            if i < at {
                i as f64 / at as f64
            } else {
                1.0 - (i - at) as f64 / (length - 1 - at).max(1) as f64
            }
        };
        let mut out: Vec<f64> = Vec::with_capacity(samples);
        let (mut before, mut passed) = (0.0, 0.0);
        for i in 0..samples {
            let hit = if i < length - 1 {
                (shape(i + 1) - shape(i)) * 3.0 + self.normal() * 0.05
            } else {
                0.0
            };
            let past = |ago: usize| i.checked_sub(ago).map_or(0.0, |at| out[at]);
            let soft = bright * hit + (1.0 - bright) * before;
            let around = ring / 2.0
                * (bend * past(length) + (1.0 + bend) * past(length + 1) + past(length + 2));
            let value = soft + bend * passed - bend * past(1) + around;
            out.push(value);
            (before, passed) = (hit, soft);
        }
        out
    }

    /// A piano, as a sum of sines.
    pub fn piano(&mut self, note: f64, samples: usize) -> Vec<f64> {
        let mut out = vec![0.0; samples];
        let base = hertz(note + self.cents);
        for partial in (1..16)
            .map(f64::from)
            .take_while(|partial| base * partial < 5600.0)
        {
            let phase = self.uniform(0.0, 2.0 * PI);
            let fall = (-2.5 * (1.0 + 0.3 * partial) / PER_SECOND).exp();
            let mut much = partial.powf(-1.3);
            for (i, out) in out.iter_mut().enumerate() {
                *out += much * (phase + 2.0 * PI * base * partial * i as f64 / PER_SECOND).sin();
                much *= fall;
            }
        }
        let begins = RATE / 200;
        for (i, out) in out.iter_mut().take(begins).enumerate() {
            *out *= i as f64 / begins as f64;
        }
        out
    }

    /// A chord as a hand plays it on a keyboard, in any inversion.
    pub fn keys(&mut self, chord: usize) -> [usize; 3] {
        let low = 46 + self.below(12);
        steps(chord).map(|step| low + (chord % 12 + step + 120 - low) % 12)
    }

    /// Kicks, snares, and cymbals, with a beat of so many seconds.
    pub fn drums(&mut self, samples: usize, beat: f64) -> Vec<f64> {
        let mut out = vec![0.0; samples];
        for half in 0..(samples as f64 / PER_SECOND / beat * 2.0) as usize {
            let hit: Vec<f64> = (0..RATE * 15 / 100)
                .map(|i| {
                    let at = i as f64 / PER_SECOND;
                    let kick = 1.6
                        * (2.0 * PI * 55.0 * at + 8.0 * (-at / 0.02).exp()).sin()
                        * (-at / 0.05).exp();
                    let cymbal = 0.35 * self.normal() * (-at / 0.02).exp();
                    match half % 4 {
                        0 => cymbal + kick,
                        2 => self.normal() * (-at / 0.05).exp(),
                        _ => cymbal,
                    }
                })
                .collect();
            add(
                &mut out,
                &hit,
                (half as f64 * beat / 2.0 * PER_SECOND) as usize,
                1.0,
            );
        }
        out
    }

    /// Puts the parts together as records are: each one at its loudness, in a room, with some noise.
    /// The bass is the second one and has no room around it.
    pub fn mix(&mut self, parts: &[&[f64]]) -> Vec<f32> {
        let mut out = vec![0.0; parts[0].len()];
        let mut dry = out.clone();
        for (number, part) in parts.iter().enumerate() {
            let loud = if number == 0 {
                1.0
            } else {
                self.uniform(0.4, 1.2)
            };
            add(&mut out, part, 0, loud / loudness(part));
            add(
                &mut dry,
                part,
                0,
                if number == 1 {
                    0.0
                } else {
                    loud / loudness(part)
                },
            );
        }
        let level = loudness(&out);
        let wet = room(&dry, self.uniform(0.25, 1.2));
        add(
            &mut out,
            &wet,
            0,
            level * self.uniform(0.1, 0.5) / loudness(&wet),
        );
        let noise = level * f64::powf(10.0, -self.uniform(15.0, 45.0) / 20.0);
        for out in &mut out {
            *out += self.normal() * noise;
        }
        at_level(&out, 0.8)
    }

    /// Plays each chord for four beats at 120 beats a minute, once a beat, with a bass. It starts
    /// again from the first one until the time is over.
    pub fn strummed(seconds: f64, chords: &[usize]) -> Vec<f32> {
        let mut band = Self::new(7);
        let samples = (seconds * PER_SECOND) as usize;
        let (mut hands, mut bass) = (vec![0.0; samples], vec![0.0; samples]);
        for beat in 0..(seconds * 2.0) as usize {
            let chord = chords[beat / 4 % chords.len()];
            for (i, note) in band.keys(chord).into_iter().enumerate() {
                let sound = band.pluck(note as f64, RATE, 0.997, 0.5);
                add(&mut hands, &sound, beat * RATE / 2 + i * 60, 1.0);
            }
            add(
                &mut bass,
                &band.pluck(deep(chord), RATE / 2, 0.997, 0.4),
                beat * RATE / 2,
                1.0,
            );
        }
        band.mix(&[&hands, &bass])
    }
}

/// A chord as steps from its root.
pub fn steps(chord: usize) -> [usize; 3] {
    [0, 4 - chord / 12, 7]
}

/// The root of a chord as a note of a bass, from E up.
pub fn deep(chord: usize) -> f64 {
    let class = chord % 12;
    (if class < 4 { class + 36 } else { class + 24 }) as f64
}

/// Puts a sound into another one from a sample on.
pub fn add(to: &mut [f64], sound: &[f64], at: usize, loud: f64) {
    for (to, value) in to.iter_mut().skip(at).zip(sound) {
        *to += value * loud;
    }
}

pub fn loudness(sound: &[f64]) -> f64 {
    (sound.iter().map(|value| value * value).sum::<f64>() / sound.len() as f64).sqrt() + 1e-9
}

/// Brings the loudest sample of a sound to a level.
pub fn at_level(sound: &[f64], level: f64) -> Vec<f32> {
    let most = sound
        .iter()
        .fold(0.0f64, |most, value| most.max(value.abs()));
    sound
        .iter()
        .map(|value| (value / most * level) as f32)
        .collect()
}

/// A sound that is louder by so many decibels.
pub fn louder(sound: &[f32], decibels: f64) -> Vec<f32> {
    let much = f64::powf(10.0, decibels / 20.0) as f32;
    sound.iter().map(|value| value * much).collect()
}

/// The sound that comes back from walls, which falls by 60 dB in these seconds.
fn room(dry: &[f64], seconds: f64) -> Vec<f64> {
    let mut out = vec![0.0; dry.len()];
    for delay in [353, 389, 443, 491, 541, 607] {
        let back = f64::powf(10.0, -3.0 * delay as f64 / PER_SECOND / seconds);
        let mut line = vec![0.0; delay];
        let mut low = 0.0;
        for (i, (out, value)) in out.iter_mut().zip(dry).enumerate() {
            let line = &mut line[i % delay];
            low += 0.6 * (*line - low);
            *out += *line;
            *line = value + low * back;
        }
    }
    out
}
