//! History of this session, including the sound check still visible at its
//! left edge. Detail uses seconds on control's clock. Both recordings of
//! sound and summaries of keys use seconds since the first saved sample.

mod pitch;
mod sound;
pub use pitch::{IN_TUNE, Note, Pitch, Reading};
pub use sound::{Column, Sample, Sound};

use std::collections::{BTreeMap, BTreeSet};

use crate::contract::{Line, State};
use crate::elapsed::Elapsed;
use crate::meter::FLOOR;
use crate::overview::Overview;
use crate::score::Score;

pub(crate) const HOURS: u64 = 12 * 3600;

#[derive(Default, Debug)]
pub struct History {
    pub tracks: BTreeMap<String, Sound>,
    pub score: Score,
    pub gaps: Vec<(f64, f64)>,
    pub start: Option<f64>,
    pub interrupted: Option<f64>,
    /// From when until when nothing was saved since the start, as long as
    /// the detail can still show it.
    pub unsaved: Vec<(f64, Option<f64>)>,
    pub last_active: Option<f64>,
    last_pitch: Option<f64>,
    pub take: Option<f64>,
    pub overview: bool,
    pub revision: u64,
    session: Option<String>,
    live: bool,
    last_detail: Option<f64>,
    offset: f64,
    last_time: Option<f64>,
    music: Music,
}

impl History {
    /// Map an instant of the screen's clock to control's.
    pub fn now(&self, at: f64) -> f64 {
        at + self.offset
    }

    pub fn flowing(&self, at: f64) -> bool {
        let recent = |last: f64| self.now(at) < last + 30.0;
        self.live && self.last_active.is_some_and(recent) || self.last_pitch.is_some_and(recent)
    }

    pub(crate) fn scrolling(&self, at: f64) -> bool {
        let left = self.now(at) - 17.;
        self.interrupted.is_some()
            || self.start.is_some_and(|t| t > left)
            || self.last_detail.is_some_and(|t| t > left)
    }

    pub(crate) fn hear(&mut self, line: &Line, at: f64, elapsed: Option<Elapsed>) {
        let now = line.now.map_or(at, |ms| ms / 1000.0);
        let name = line.session.as_ref().map(|s| &s.name);
        if self.last_time.is_some_and(|last| now < last)
            || (self.session.is_some()
                && name != self.session.as_ref()
                && (name.is_some() || line.state == State::Ready))
        {
            *self = Self {
                revision: self.revision + 1,
                ..Self::default()
            };
        }
        // The least delayed line gives the best estimate of control's
        // clock. A later line can advance it, never roll it back.
        self.offset = if self.last_time.is_none() {
            now - at
        } else {
            self.offset.max(now - at)
        };
        // One heartbeat per second, plus a little scheduling jitter.
        // A hole is neither a sample nor evidence of continued silence.
        if self.last_time.is_some_and(|last| now - last > 1.1) {
            for sound in self.tracks.values_mut() {
                sound.disconnect();
            }
        }
        self.last_time = Some(now);
        self.live = line.live;
        if let Some(session) = &line.session {
            self.session = Some(session.name.clone());
            if let Some(clock) = elapsed {
                // A meter line can repeat an old length. Use the same
                // estimate as the digits, translated to control's clock.
                let start = self.now(clock.start());
                if self.start.is_some_and(|old| (start - old).abs() > 1e-6) {
                    self.revision += 1;
                }
                self.start = Some(start);
            } else if self.start.is_none()
                && session.seconds > 0.
                && matches!(line.state, State::Interrupted | State::Stopping)
            {
                // Joining a frozen clock only gives us an estimate.
                self.start = Some(now - session.seconds);
            }
        }
        if line.state == State::Interrupted {
            self.interrupted.get_or_insert(now);
        } else {
            self.interrupted = None;
        }

        let saved = self.start.filter(|_| line.state == State::Recording);
        self.unsaved
            .retain(|(_, end)| end.is_none_or(|end| end > now - 60.));
        match self.unsaved.last_mut() {
            Some((_, end @ None)) if saved.is_some() => *end = Some(now),
            Some((_, None)) => {}
            _ if saved.is_none() && self.start.is_some() => self.unsaved.push((now, None)),
            _ => {}
        }
        self.score.hear(line, now, saved);
        if self.score.active()
            || line
                .tracks
                .iter()
                .any(|track| track.peak.is_some_and(|peak| peak > FLOOR))
        {
            self.last_active = Some(now);
        }
        if self.score.active()
            || line
                .tracks
                .iter()
                .any(|t| t.peak.is_some_and(|db| db > -70.))
        {
            self.last_detail = Some(now);
        }
        for track in &line.tracks {
            let sound = self.tracks.entry(track.name.clone()).or_default();
            // Old control has no live sound check. Keep every active row
            // including unmeasured channels as on the old screen.
            sound.heard |= line.now.is_none() && self.start.is_some();
            sound.hear(track, now, saved);
            if sound.pitch.sounds() && sound.pitch.since.is_some() {
                self.last_pitch = Some(now);
                self.last_detail = Some(now);
            }
        }
        if let Some(start) = saved
            && line
                .tracks
                .iter()
                .any(|track| track.peak.is_some_and(|peak| peak > -50.0))
        {
            self.music.play(now - start);
            self.take = self.music.duration();
        }
    }

    pub(crate) fn merge(&mut self, past: &Overview) {
        if past.session.is_empty() || self.session.as_ref() != Some(&past.session) {
            return;
        }
        self.overview = true;
        self.revision += 1;
        self.gaps.clone_from(&past.gaps);
        self.score.merge(&past.instruments);
        let mut seconds = BTreeSet::new();
        for track in &past.tracks {
            self.tracks.entry(track.name.clone()).or_default().merge(
                self.start,
                past.from,
                track,
                &mut seconds,
            );
        }
        let mut music = Music::default();
        for second in seconds {
            music.play(second as f64);
        }
        // The overview can arrive after several lines. Preserve their
        // fractional times when they continue the last take on disk.
        if let Some(first) = self.music.first {
            if music.last.is_none_or(|last| last + 8.0 <= first) {
                return;
            }
            if self.music.last > music.last {
                music.last = self.music.last;
            }
        }
        self.music = music;
        self.take = self.music.duration();
    }
}

#[derive(Default, Debug)]
struct Music {
    first: Option<f64>,
    last: Option<f64>,
}

impl Music {
    fn play(&mut self, second: f64) {
        if self.last.is_none_or(|last| second - last >= 8.0) {
            self.first = Some(second);
        }
        self.last = Some(second);
    }
    fn duration(&self) -> Option<f64> {
        Some(self.last? - self.first?)
    }
}

#[cfg(test)]
mod tests;
