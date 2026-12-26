//! One input on both time scales. Keep a second's mean as power until
//! the last addition, since averaging values in dB would hide short hits.

use super::{HOURS, Pitch};
use crate::meter::{CLIP, FLOOR, SIGNAL};
use crate::{contract, overview};
use std::collections::{BTreeSet, VecDeque};

#[derive(Debug, Default)]
pub struct Sound {
    pub heard: bool,
    pub clipped: bool,
    pub(crate) last_clip: Option<u64>,
    pub quiet_since: Option<f64>,
    pub detail: VecDeque<Sample>,
    recent: VecDeque<(f64, f64)>,
    /// A dense ring saves a tree node for each second of each input.
    seconds: VecDeque<Column>,
    first: u64,
    fine: Vec<Sample>,
    pub pitch: Pitch,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Sample {
    pub at: f64,
    pub saved: bool,
    pub peak: f64,
    pub rms: Option<f64>,
}

#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct Column {
    pub peak: Option<f64>,
    power: f64,
    count: u32,
}

impl Column {
    pub fn rms(&self) -> Option<f64> {
        (self.count > 0).then(|| 10.0 * (self.power / f64::from(self.count)).log10())
    }

    fn add(&mut self, peak: f64, mean: Option<f64>) {
        self.peak = Some(self.peak.map_or(peak, |old| old.max(peak)));
        if let Some(db) = mean {
            self.power += 10_f64.powf(db / 10.0);
            self.count += 1;
        }
    }
}

impl Sound {
    pub(crate) fn disconnect(&mut self) {
        self.quiet_since = None;
        self.recent.clear();
        self.pitch.disconnect();
    }

    pub(crate) fn highest(&self, since: f64, saved: bool) -> Option<f64> {
        self.detail
            .iter()
            .rev()
            .take_while(|s| s.at >= since && s.saved == saved)
            .map(|s| s.peak)
            .reduce(f64::max)
    }

    pub(super) fn hear(&mut self, track: &contract::Track, now: f64, start: Option<f64>) {
        // Allow for wide displays and for jitter in a 20 Hz stream.
        while self
            .detail
            .front()
            .is_some_and(|s| s.at < now - 60.0 || self.detail.len() >= 1500)
        {
            self.detail.pop_front();
        }
        if track.peak.is_some_and(|peak| peak < SIGNAL) {
            self.quiet_since.get_or_insert(now);
        } else {
            self.quiet_since = None;
        }
        self.pitch.hear(track.pitch.as_ref(), now);
        // The tuner also hears an input whose level nobody measures.
        self.heard |= self.pitch.since.is_some();
        let Some(peak) = track.peak else {
            self.recent.clear();
            return;
        };
        self.heard |= peak > FLOOR;
        let rms = track.rms.map(|db| {
            while self
                .recent
                .front()
                .is_some_and(|(time, _)| now - time >= 0.149999 || self.recent.len() >= 3)
            {
                self.recent.pop_front();
            }
            self.recent.push_back((now, 10_f64.powf(db / 10.0)));
            10.0 * (self.recent.iter().map(|pair| pair.1).sum::<f64>() / self.recent.len() as f64)
                .log10()
        });
        self.detail.push_back(Sample {
            at: now,
            peak,
            rms,
            saved: start.is_some(),
        });
        if let Some(start) = start {
            self.clipped |= peak >= CLIP;
            // The timestamp ends the sample. The one that ends at second
            // one belongs to the first second of the recording.
            let at = (now - start - 0.05).max(0.0);
            let second = at as u64;
            self.expire(second);
            if second < self.first {
                return;
            }
            self.second(second).add(peak, track.rms);
            if at < 300.0 && self.fine.len() < 6600 {
                self.fine.push(Sample {
                    saved: true,
                    at,
                    peak,
                    rms: track.rms,
                });
            }
        }
    }

    fn second(&mut self, second: u64) -> &mut Column {
        let i = (second - self.first) as usize;
        if i >= self.seconds.len() {
            // Prevent doubling to 65536 seconds on a twelve-hour session.
            if i >= self.seconds.capacity() && self.seconds.capacity() >= 32768 {
                self.seconds
                    .reserve_exact(HOURS as usize - self.seconds.len());
            }
            self.seconds.resize(i + 1, Column::default());
        }
        &mut self.seconds[i]
    }

    fn expire(&mut self, second: u64) {
        let first = second.saturating_sub(HOURS - 1);
        let remove = first
            .saturating_sub(self.first)
            .min(self.seconds.len() as u64);
        self.seconds.drain(..remove as usize);
        self.first = self.first.max(first);
        if second >= HOURS + 300 {
            self.fine.clear();
        }
    }

    pub(super) fn merge(
        &mut self,
        start: Option<f64>,
        from: u64,
        track: &overview::Track,
        music: &mut BTreeSet<u64>,
    ) {
        let end = from.saturating_add(track.peaks.len() as u64);
        self.expire(end.saturating_sub(1));
        for (i, &peak) in track.peaks.iter().enumerate() {
            let Some(peak) = peak else {
                continue;
            };
            let second = from.saturating_add(i as u64);
            self.heard |= peak > FLOOR;
            if peak >= CLIP {
                self.clipped = true;
                self.last_clip = Some(self.last_clip.map_or(second, |last| last.max(second)));
            }
            if second < self.first || second == u64::MAX {
                continue;
            }
            if peak > -50.0 {
                music.insert(second);
            }
            let mean = track.means.get(i).copied().flatten();
            // Repeated reads are idempotent. Keep a higher peak heard
            // since the recorder finished writing the overview.
            let column = self.second(second);
            let high = column.peak.map_or(peak, |old| old.max(peak));
            *column = Column::default();
            column.add(high, mean);
        }

        // Count backwards only over consecutive, measured seconds. A
        // missing value could have been the last sound on this input.
        if let (Some(start), Some(quiet)) = (start, self.quiet_since) {
            let mut edge = quiet;
            for (i, peak) in track.peaks.iter().enumerate().rev() {
                let at = start + from as f64 + i as f64;
                if at >= edge {
                    continue;
                }
                if edge - at > 1.051 || !peak.is_some_and(|db| db < SIGNAL) {
                    break;
                }
                edge = at;
            }
            self.quiet_since = Some(edge);
        }
    }

    pub fn columns(&self, span: f64) -> [Column; 220] {
        let mut result = [Column::default(); 220];
        let index = |t: f64| (t * 220.0 / span) as usize;
        let mut detailed = [f64::NEG_INFINITY; 300];
        if span <= 300.0 {
            for sample in &self.fine {
                if sample.at >= self.first as f64
                    && let Some(column) = result.get_mut(index(sample.at))
                {
                    let high = &mut detailed[sample.at as usize];
                    *high = high.max(sample.peak);
                    column.add(sample.peak, sample.rms);
                }
            }
        }
        for (i, bucket) in self.seconds.iter().enumerate() {
            let Some(peak) = bucket.peak else {
                continue;
            };
            let second = self.first + i as u64;
            if detailed
                .get(second as usize)
                .is_some_and(|high| *high >= peak)
            {
                continue;
            }
            let start = index(second as f64);
            if start >= result.len() {
                break;
            }
            // On a late connection there is only one reading for this
            // second, even on a scale with several columns per second.
            let end = index(second as f64 + 1.0).clamp(start + 1, 220);
            for column in &mut result[start..end] {
                column.add(peak, None);
                if bucket.count > 0 {
                    column.power += bucket.power / f64::from(bucket.count);
                    column.count += 1;
                }
            }
        }
        result
    }
}
