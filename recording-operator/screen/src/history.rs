//! The last seconds of every input, and what is still true of the session
//! before them. Times are seconds on control's clock.

mod pitch;
mod sound;
mod turn;
pub use pitch::{ATTACK, Note, Pitch, Reading};
pub use sound::{Sample, Sound};
pub use turn::Turn;

use std::collections::BTreeMap;

use crate::contract::{Line, State};
use crate::elapsed::Elapsed;
use crate::meter::FLOOR;
use crate::overview::Overview;
use crate::score::Score;

/// The length of the page's time axis, in seconds.
pub const SHOWN: f64 = 13.4;

/// How long a detail is kept, in seconds. It is a little more than the page
/// shows, because the line at the left edge starts outside of it.
pub(crate) const KEPT: f64 = SHOWN + 2.0;

#[derive(Default, Debug)]
pub struct History {
    pub tracks: BTreeMap<String, Sound>,
    pub score: Score,
    pub turn: Turn,
    /// The start and the length of each loss, in seconds of the session.
    pub gaps: Vec<(f64, f64)>,
    pub start: Option<f64>,
    pub interrupted: Option<f64>,
    /// From when until when nothing was saved since the start, as long as
    /// the page can still show it.
    pub unsaved: Vec<(f64, Option<f64>)>,
    pub last_active: Option<f64>,
    last_pitch: Option<f64>,
    pub revision: u64,
    session: Option<String>,
    live: bool,
    last_detail: Option<f64>,
    offset: f64,
    last_time: Option<f64>,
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
        let left = self.now(at) - KEPT;
        self.interrupted.is_some()
            || !self.lost(left).is_empty()
            || self.last_detail.is_some_and(|t| t > left)
    }

    /// From when until when the session lost audio, after this second. The
    /// recorder knows it best, and this program sees it first.
    pub fn lost(&self, after: f64) -> Vec<(f64, f64)> {
        let start = self.start.unwrap_or_default();
        let mut lost: Vec<_> = self
            .gaps
            .iter()
            .map(|(at, length)| (start + at, start + at + length))
            .collect();
        for (from, until) in &self.unsaved {
            if let Some(until) = until
                && !lost.iter().any(|(a, b)| a < until && from < b)
            {
                lost.push((*from, *until));
            }
        }
        lost.retain(|(_, until)| *until > after);
        lost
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
            .retain(|(_, end)| end.is_none_or(|end| end > now - KEPT));
        match self.unsaved.last_mut() {
            Some((_, end @ None)) if saved.is_some() => *end = Some(now),
            Some((_, None)) => {}
            _ if saved.is_none() && self.start.is_some() => self.unsaved.push((now, None)),
            _ => {}
        }
        self.score.hear(line, now);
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
            sound.hear(track, now, saved.is_some());
            if sound.pitch.sounds() && sound.pitch.since.is_some() {
                self.last_pitch = Some(now);
                self.last_detail = Some(now);
            }
        }
        self.turn.hear(&self.tracks, now);
    }

    /// Since when nothing is saved, in a session that saved something.
    pub fn unsaved_since(&self) -> Option<f64> {
        let (from, until) = self.unsaved.last()?;
        until.is_none().then_some(*from)
    }

    pub(crate) fn merge(&mut self, past: &Overview) {
        if past.session.is_empty() || self.session.as_ref() != Some(&past.session) {
            return;
        }
        self.revision += 1;
        self.gaps.clone_from(&past.gaps);
        self.score.merge(&past.instruments);
        for track in &past.tracks {
            let sound = self.tracks.entry(track.name.clone()).or_default();
            sound.merge(self.start, past.from, track);
        }
    }
}

#[cfg(test)]
mod tests;
