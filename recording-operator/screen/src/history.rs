//! The last seconds of every input, and what is still true of the session
//! before them. Times are seconds on control's clock.

mod chord;
mod note;
mod pitch;
mod sound;
mod tuned;
mod turn;
pub use chord::Chord;
pub use note::{ATTACK, Note};
pub use pitch::{DROPOUT, Pitch, Reading};
pub use sound::{Sample, Sound};
pub use tuned::Tuned;
pub use turn::Turn;

use std::collections::BTreeMap;

use crate::contract::{Line, PlayAlong, PlayAlongState, State, Track};
use crate::elapsed::Elapsed;
use crate::meter::FLOOR;
use crate::overview::Overview;
use crate::score::Score;

/// The length of the page's time axis, in seconds. A page that is 1920 wide has
/// 100 pixels for each.
pub const SHOWN: f64 = 13.;

/// How long a detail is kept, in seconds. It is a little more than the page
/// shows, because the line at the left edge starts outside of it.
pub(crate) const KEPT: f64 = SHOWN + 2.0;

#[derive(Default, Debug)]
pub struct History {
    pub tracks: BTreeMap<String, Sound>,
    /// The sides of a song as the player hears it: without the parts that are
    /// out and some seconds after its tracks, or its tracks themselves.
    pub backing: [Sound; 2],
    pub score: Score,
    pub turn: Turn,
    /// The start and the length of each loss, in seconds of the session.
    pub gaps: Vec<(f64, f64)>,
    pub start: Option<f64>,
    /// Since when `control` says that nothing is saved, and when it said so
    /// last.
    pub interrupted: Option<(f64, f64)>,
    /// From when until when the last interruptions were, on control's clock.
    losses: Vec<(f64, f64)>,
    /// Since when nothing is saved, in a session that saved something.
    pub unsaved_since: Option<f64>,
    pub last_active: Option<f64>,
    last_pitch: Option<f64>,
    pub revision: u64,
    session: Option<String>,
    state: State,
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

    /// Whether the page has something that moves along its time axis: sound, a
    /// note, a pitch, or a loss. The noise of a quiet room is too low to see.
    pub fn moves(&self, at: f64) -> bool {
        let left = self.now(at) - KEPT;
        let seen = |last: f64| last > left;
        !self.lost(left).is_empty()
            || self.last_active.is_some_and(seen)
            || self.last_pitch.is_some_and(seen)
    }

    pub(crate) fn scrolling(&self, at: f64) -> bool {
        let left = self.now(at) - KEPT;
        self.interrupted.is_some()
            || !self.lost(left).is_empty()
            || self.last_detail.is_some_and(|t| t > left)
    }

    /// From when until when the session lost audio, after this second. The
    /// recorder knows it best, and this program sees it first. A time that
    /// this program didn't hear is no loss.
    pub fn lost(&self, after: f64) -> Vec<(f64, f64)> {
        let start = self.start.unwrap_or_default();
        let mut lost: Vec<_> = self
            .gaps
            .iter()
            .map(|(at, length)| (start + at, start + at + length))
            .collect();
        for (from, until) in &self.losses {
            if !lost.iter().any(|(a, b)| a < until && from < b) {
                lost.push((*from, *until));
            }
        }
        lost.retain(|(_, until)| *until > after);
        lost
    }

    pub(crate) fn hear(&mut self, line: &Line, at: f64, elapsed: Option<Elapsed>) {
        let now = line.now.map_or(at, |ms| ms / 1000.0);
        let name = line.session.as_ref().map(|s| &s.name);
        if self.last_time.is_some_and(|last| now < last) {
            // Another `control` has another clock.
            *self = Self {
                revision: self.revision + 1,
                ..Self::default()
            };
        } else if self.session.is_some()
            && name != self.session.as_ref()
            && (name.is_some() || line.state == State::Ready)
        {
            self.end_session(now);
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
        self.losses.retain(|(_, until)| *until > now - KEPT);
        let state = std::mem::replace(&mut self.state, line.state);
        match (line.state, self.interrupted) {
            (State::Interrupted, since) => {
                self.interrupted = Some((since.map_or(now, |(since, _)| since), now));
            }
            (State::Unknown, _) => {}
            (State::Recording, Some((since, last))) => {
                let until = if state == State::Interrupted {
                    now
                } else {
                    last
                };
                self.losses.push((since, until));
                self.interrupted = None;
            }
            _ => self.interrupted = None,
        }
        let saves = self.start.is_some() && line.state == State::Recording;
        self.unsaved_since = match line.state {
            State::Recording => None,
            State::Unknown => self.unsaved_since,
            _ if self.start.is_none() => None,
            _ => self.unsaved_since.or(Some(now)),
        };
        self.score.hear(line, self.start.is_some(), now);
        let backing = line.play_along.as_ref();
        let direct = backing.filter(|backing| backing.state == PlayAlongState::Direct);
        let heard = match direct {
            Some(backing) => own(line, backing),
            None => {
                let heard = backing.and_then(|backing| backing.heard);
                heard.map_or([None; 2], |heard| [heard.left, heard.right])
            }
        };
        let peaks = line.tracks.iter().map(|track| track.peak).chain(heard);
        let loudest = peaks.flatten().fold(f64::NEG_INFINITY, f64::max);
        if self.score.active() || loudest > FLOOR {
            self.last_active = Some(now);
        }
        if self.score.active() || loudest > -70. {
            self.last_detail = Some(now);
        }
        // The session saves the tracks themselves.
        let song_saved =
            saves && (direct.is_some() || backing.is_some_and(|backing| backing.saved));
        for (sound, peak) in self.backing.iter_mut().zip(heard) {
            let side = Track {
                peak,
                ..Track::default()
            };
            sound.hear(&side, None, now, song_saved);
        }
        for track in &line.tracks {
            let sound = self.tracks.entry(track.name.clone()).or_default();
            let pitch = track.pitch.as_ref();
            let pitch = pitch.map(|pitch| pitch.above_zero(line.tuner.as_ref()));
            sound.hear(track, pitch, now, saves);
            if sound.tuned_since().is_some() {
                self.last_pitch = Some(now);
                self.last_detail = Some(now);
            }
        }
        self.turn.hear(&self.tracks, now);
    }

    /// Forgets the session, and keeps what the page still shows of it.
    fn end_session(&mut self, now: f64) {
        self.losses = self.lost(now - KEPT);
        self.gaps.clear();
        self.start = None;
        self.interrupted = None;
        self.unsaved_since = None;
        self.session = None;
        self.revision += 1;
        self.tracks.values_mut().for_each(Sound::end_session);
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

/// The peaks of a song as it comes in. A song with one track has it on both sides.
fn own(line: &Line, backing: &PlayAlong) -> [Option<f64>; 2] {
    let peak = |name: &String| line.tracks.iter().find(|track| track.name == *name)?.peak;
    match &backing.tracks[..] {
        [one] => [peak(one); 2],
        [left, right, ..] => [peak(left), peak(right)],
        [] => [None; 2],
    }
}

#[cfg(test)]
mod tests;
