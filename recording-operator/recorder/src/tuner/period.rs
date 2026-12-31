//! The period of a sound, and which octave of it is the pitch. The period comes from the
//! normalized square difference function of McLeod and Wyvill ("A smarter way to find
//! pitch", 2005).

use std::time::Duration;

use super::pitch::{COUNTED_PARTIALS, Detector, HIGHEST_PARTIAL, HIGHEST_PITCH, dot};

/// A note lasts for several of its periods, and a vibrato changes the period, so the sound
/// that has to repeat is short except for the lowest notes. They have a period longer than
/// this.
const SHORT_PERIOD: Duration = Duration::from_millis(16);
const SHORT_SPAN: Duration = Duration::from_millis(64);
const LONG_SPAN: Duration = Duration::from_millis(128);

/// Up to this many samples, the search also tries the lags between two samples. The period
/// of the highest note is less than four samples long.
pub(super) const FINE_LAGS: usize = 32;

/// How much of the sound has to repeat, from 0 to 1. A second string that rings 12 dB down
/// leaves about 0.88.
const CLEAREST_PERIOD: f64 = 0.8;

/// A period whose peak has this share of the highest one can be the right one.
const POSSIBLE_PERIOD: f64 = 0.8;

/// How much of the power the partials need that only the lower of two octaves has. A second
/// string that rings 12 dB down has 0.06.
const OWN_SHARE: f64 = 0.12;

/// The lag of a place in [`Detector::repeat`], in samples.
fn lag(place: usize) -> f64 {
    if place < 2 * FINE_LAGS {
        place as f64 / 2.0
    } else {
        (place - FINE_LAGS) as f64
    }
}

struct Peak {
    lag: f64,
    height: f64,
}

impl Detector {
    /// The first sample of [`Detector::between`] that the search needs.
    pub(super) fn first_between(&self) -> usize {
        self.sound.len() - self.samples(SHORT_SPAN) - FINE_LAGS
    }

    /// Fills a part of [`Detector::repeat`] with how well the newest span of the sound agrees
    /// with the sound before it, from -1 to 1.
    fn compare(&mut self, places: std::ops::Range<usize>, span: Duration) {
        let length = self.samples(span);
        let start = self.sound.len() - length;
        let newest = &self.sound[start..];
        let first = &self.sound[start - lag(places.start) as usize..][..length];
        let (fixed, mut moving) = (dot(newest, newest), dot(first, first));
        for place in places {
            let at = start - lag(place) as usize;
            let is_half = place < 2 * FINE_LAGS && place % 2 == 1;
            let earlier = if is_half {
                &self.between[at - 1..][..length]
            } else {
                &self.sound[at..][..length]
            };
            self.repeat[place] = 2.0 * dot(newest, earlier) / (fixed + moving + 1e-20);
            if place >= 2 * FINE_LAGS || is_half {
                // The next place is one sample further back.
                moving += self.sound[at - 1] * self.sound[at - 1]
                    - self.sound[at + length - 1] * self.sound[at + length - 1];
            }
        }
    }

    /// The frequencies whose period the sound repeats with, the highest first.
    pub(super) fn periods(&mut self) -> Vec<f64> {
        let long = FINE_LAGS + (self.rate * SHORT_PERIOD.as_secs_f64()) as usize;
        self.compare(0..long, SHORT_SPAN);
        self.compare(long..self.repeat.len(), LONG_SPAN);
        let peaks = self.peaks();
        let best = peaks.iter().map(|peak| peak.height).fold(0.0, f64::max);
        if best < CLEAREST_PERIOD {
            return Vec::new();
        }
        peaks
            .iter()
            .filter(|peak| peak.height >= POSSIBLE_PERIOD * best)
            .map(|peak| self.rate / peak.lag)
            .filter(|hertz| *hertz <= HIGHEST_PITCH * 1.02)
            .collect()
    }

    /// Each hill above zero has one peak. The first hill is the one of no lag.
    fn peaks(&self) -> Vec<Peak> {
        let mut peaks: Vec<Peak> = Vec::new();
        let (mut in_hill, mut left) = (false, false);
        for (place, near) in (1..).zip(self.repeat.array_windows::<3>()) {
            let [before, here, after] = *near;
            if here <= 0.0 {
                (left, in_hill) = (true, false);
                continue;
            }
            if !left || here < before || here < after {
                continue;
            }
            let (shift, height) = crest(before, here, after);
            let found = Peak {
                lag: lag(place) + shift * (lag(place) - lag(place - 1)),
                height,
            };
            match peaks.last_mut() {
                Some(last) if in_hill => {
                    if height > last.height {
                        *last = found;
                    }
                }
                _ => {
                    peaks.push(found);
                    in_hill = true;
                }
            }
        }
        peaks
    }

    /// Chooses between frequencies that are multiples of each other. Two strings together, or
    /// a string and hum, repeat with a longer period than either, so a lower frequency needs
    /// strong partials of its own. Returns `None` when there is no candidate.
    pub(super) fn octave(&self, candidates: &[f64]) -> Option<f64> {
        let (highest, lower) = candidates.split_first()?;
        // Another string can move the period by half a semitone.
        let Some(mut pitch) = self.refine(*highest) else {
            return Some(*highest);
        };
        for times in [2, 3] {
            while pitch * f64::from(times) <= HIGHEST_PITCH && !self.has_own_partials(pitch, times)
            {
                pitch *= f64::from(times);
            }
        }
        for lower in lower {
            let times = (pitch / lower).round();
            if !(2.0..=5.0).contains(&times) || (pitch / lower - times).abs() > 0.06 * times {
                continue;
            }
            if self.has_own_partials(pitch / times, times as u32) {
                pitch /= times;
            }
        }
        Some(pitch)
    }

    /// Whether `hertz` has partials that `times * hertz` doesn't have, or whether neither has
    /// any.
    fn has_own_partials(&self, hertz: f64, times: u32) -> bool {
        let look = self.look_for(hertz);
        let (mut own, mut shared) = (0.0, 0.0);
        for number in 1..=COUNTED_PARTIALS as u32 * times {
            let at = hertz * f64::from(number);
            if at >= HIGHEST_PARTIAL {
                break;
            }
            let is_shared = number % times == 0;
            if number > 8 && !is_shared {
                continue;
            }
            let found = look.partial(&self.sound, self.rate, at);
            if !found.is_near(at, 0.02) {
                continue;
            }
            let power = found.strength * found.strength;
            if is_shared {
                shared += power;
            } else {
                own += power;
            }
        }
        own >= OWN_SHARE * (own + shared)
    }
}

/// Where the peak of three samples is, from the one in the middle, and how high. It fits a
/// cosine, because the period of a high note is only a few samples long and a parabola is
/// then too low.
fn crest(before: f64, here: f64, after: f64) -> (f64, f64) {
    let turn = (before + after) / (2.0 * here);
    if turn >= 1.0 || turn <= 0.0 {
        return (0.0, here);
    }
    let angle = turn.acos();
    let phase = ((after - before) / (2.0 * here * angle.sin())).atan();
    (phase / angle, here / phase.cos())
}
