//! The levels of one input, and what they say about it.

use std::collections::VecDeque;

use super::{Chord, KEPT, Note, Pitch, SHOWN};
use crate::meter::{CLIP, CLIP_SHOWN, FLOOR, PLAYED, SIGNAL, SILENCE};
use crate::{contract, overview};

#[derive(Debug, Default)]
pub struct Sound {
    /// The input had sound since the last session ended.
    pub heard: bool,
    /// The saved sound of this session has a clip.
    clipped: bool,
    clipped_at: Option<f64>,
    pub quiet_since: Option<f64>,
    pub detail: VecDeque<Sample>,
    /// The last line had a level.
    pub measured: bool,
    pub pitch: Pitch,
    pub chord: Option<Chord>,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Sample {
    pub at: f64,
    pub saved: bool,
    pub peak: f64,
    /// Nothing was measured just before it.
    pub begins: bool,
}

impl Sound {
    pub(crate) fn disconnect(&mut self) {
        self.quiet_since = None;
        self.pitch.disconnect();
    }

    /// The highest peak since this second.
    pub fn highest(&self, since: f64) -> Option<f64> {
        let recent = self.detail.iter().rev().take_while(|s| s.at >= since);
        recent.map(|s| s.peak).reduce(f64::max)
    }

    /// The highest peak of the time that the page shows.
    pub fn in_view(&self, now: f64) -> Option<f64> {
        self.highest(now - SHOWN)
    }

    /// Somebody plays into the input, or did a moment ago.
    pub fn plays(&self, now: f64) -> bool {
        self.highest(now - 3.0).is_some_and(|peak| peak > PLAYED)
    }

    /// Since when somebody plays notes or chords that the tuner can show.
    pub fn tuned_since(&self) -> Option<f64> {
        let chord = self.chord.as_ref().filter(|chord| chord.over.is_none());
        let note = || self.pitch.notes.back().map(Note::start);
        let note = || note().filter(|_| self.pitch.played && self.pitch.sounds());
        chord.map(|chord| chord.since).or_else(note)
    }

    /// The tuner has something to show for this input, also a moment after it.
    pub fn has_reading(&self, now: f64) -> bool {
        self.chord.is_some() || self.pitch.reading(now).is_some()
    }

    /// For how long its last note or its chord has been over.
    pub fn untuned_for(&self, now: f64) -> Option<f64> {
        match &self.chord {
            Some(chord) => Some(chord.over.map_or(0., |over| now - over)),
            None => self.pitch.quiet(now),
        }
    }

    /// A clip counts until its session ends. Without a session it counts for
    /// a while, because the next try can be better.
    pub fn clips(&self, session: bool, now: f64) -> bool {
        session && self.clipped || self.clipped_at.is_some_and(|at| now < at + CLIP_SHOWN)
    }

    /// Since when an input that had sound gives nothing.
    pub fn dead_since(&self, now: f64) -> Option<f64> {
        self.quiet_since
            .filter(|since| self.heard && now - since >= SILENCE)
    }

    /// The session is over, and its faults with it. What the page still shows
    /// of it stays.
    pub(super) fn end_session(&mut self) {
        self.heard = false;
        self.clipped = false;
    }

    pub(super) fn hear(
        &mut self,
        track: &contract::Track,
        pitch: Option<f64>,
        now: f64,
        saved: bool,
    ) {
        while self.detail.front().is_some_and(|s| s.at < now - KEPT) {
            self.detail.pop_front();
        }
        self.pitch.hear(pitch, now);
        self.chord = Chord::after(self.chord.take(), track.chord.as_ref(), now);
        if self.chord.is_some() {
            // The note from before the chord doesn't come back after it.
            self.pitch.forget();
        }
        if track.peak.is_some_and(|peak| peak < SIGNAL) {
            self.quiet_since.get_or_insert(now);
        } else {
            self.quiet_since = None;
        }
        let begins = !std::mem::replace(&mut self.measured, track.peak.is_some());
        let Some(peak) = track.peak else {
            return;
        };
        self.heard |= peak > FLOOR;
        if peak >= CLIP {
            self.clipped |= saved;
            self.clipped_at = Some(now);
        }
        self.detail.push_back(Sample {
            at: now,
            peak,
            saved,
            begins,
        });
    }

    /// Takes over what the recorder knows about the time before this program
    /// connected.
    pub(super) fn merge(&mut self, start: Option<f64>, from: u64, track: &overview::Track) {
        let peaks = || track.peaks.iter().flatten();
        self.heard |= peaks().any(|peak| *peak > FLOOR);
        self.clipped |= peaks().any(|peak| *peak >= CLIP);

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
}
