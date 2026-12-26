//! A staff follows a MIDI channel across patch changes. Times in the
//! detail are seconds on control's clock, including during sound check.
//! Only the session column measures from the start of the recording.
mod detail;
mod session;
#[cfg(test)]
mod tests;

use crate::{
    contract::{Channel, Line},
    history::HOURS,
    meter::FLOOR,
    overview,
};
pub use detail::{Staff, View};
use std::collections::BTreeMap;

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Score {
    instruments: BTreeMap<String, Instrument>,
    active: bool,
    origin: f64,
    oldest: u64,
}

#[derive(Debug, Clone, Default, PartialEq)]
struct Instrument {
    voices: Vec<Voice>,
    sound: Option<f64>,
    silent_key: bool,
    // Intervals heard only by the listener in the moving detail.
    live: Vec<(f64, Option<f64>)>,
    previous: f64,
}

#[derive(Clone, Copy)]
struct Capture {
    session_start: f64,
    saving_since: f64,
}

impl Instrument {
    // Each line covers the time since the previous one. Keep that boundary
    // for all channels, even one whose first note arrives late.
    fn capture(&mut self, now: f64, start: Option<f64>) -> Option<Capture> {
        let previous = std::mem::replace(&mut self.previous, now);
        // Keep the last end even after it has scrolled out of view.
        // A key can have been held longer than the visible minute.
        let expired = self
            .live
            .partition_point(|(_, end)| end.is_some_and(|t| t < now - 60.));
        self.live.drain(..expired.saturating_sub(1));
        let Some(session_start) = start else {
            if self.live.last().is_none_or(|(_, end)| end.is_some()) {
                self.live.push((previous, None));
            }
            return None;
        };
        let saving_since = self
            .live
            .last_mut()
            .map_or(session_start, |(_, end)| *end.get_or_insert(previous));
        Some(Capture {
            session_start,
            saving_since,
        })
    }

    fn voice(&mut self, channel: u8) -> &mut Voice {
        let i = self
            .voices
            .iter()
            .position(|p| p.channel == channel)
            .unwrap_or_else(|| {
                self.voices.push(Voice {
                    channel,
                    drums: channel == 10,
                    last: f64::NEG_INFINITY,
                    ..Voice::default()
                });
                self.voices.len() - 1
            });
        &mut self.voices[i]
    }

    // A controller can arrive before the first note. Keep those channels
    // after the ones that have earned a staff.
    fn order(&mut self) {
        self.voices
            .sort_unstable_by_key(|p| (p.keys == 0, p.channel));
    }

    fn silent(&self, now: f64) -> bool {
        self.silent_key
            || self.voices.iter().any(|p| {
                p.notes.iter().any(|n| {
                    self.sound.is_none_or(|sound| sound < n.start)
                        && n.end.unwrap_or(now) - n.start >= 2.
                })
            })
    }
}

impl Score {
    pub fn parts(&self, name: &str) -> &[Voice] {
        let Some(it) = self.instruments.get(name) else {
            return &[];
        };
        &it.voices[..it.voices.partition_point(|p| p.keys != 0)]
    }

    pub(crate) fn live(&self, name: &str) -> &[(f64, Option<f64>)] {
        self.instruments.get(name).map_or(&[], |it| &it.live)
    }

    pub fn active(&self) -> bool {
        self.active
    }

    pub fn no_sound(&self, name: &str, now: f64) -> bool {
        self.instruments.get(name).is_some_and(|it| it.silent(now))
    }

    pub fn hear(&mut self, line: &Line, now: f64, start: Option<f64>) {
        self.active = false;
        if let Some(s) = &line.session {
            self.origin = start.unwrap_or(now - s.seconds);
            self.oldest = ((now - self.origin) as u64).saturating_sub(HOURS);
        }
        for (name, it) in &mut self.instruments {
            if !line.instruments.iter().any(|i| i.name == *name) {
                it.capture(now, None);
                for p in &mut it.voices {
                    p.hear(None, now, None);
                    p.saved.trim(self.oldest);
                }
            }
        }
        for source in &line.instruments {
            let it = self.instruments.entry(source.name.clone()).or_default();
            let capture = it.capture(now, start.filter(|_| source.saving));
            for part in &source.parts {
                it.voice(part.channel);
            }
            let channels = if source.connected == Some(false) {
                &[][..]
            } else {
                source.channels.as_slice()
            };
            for ch in channels {
                self.active |= ch.notes.iter().any(|n| n.0 < 128);
                it.voice(ch.channel);
            }
            for p in &mut it.voices {
                let part = source.parts.iter().find(|q| q.channel == p.channel);
                p.drums = p.channel == 10 || part.is_some_and(|q| q.drums);
                let patch = part.map(|q| &q.patch).or(source.selection.as_ref());
                if let Some(name) = patch
                    && p.patch.as_ref() != Some(name)
                {
                    if p.patch.is_some() {
                        p.changes.push((now, name.clone(), capture.is_some()));
                    }
                    p.patch = Some(name.clone());
                }
                let channel = channels.iter().find(|ch| ch.channel == p.channel);
                p.hear(channel, now, capture);
                p.saved.trim(self.oldest);
                let keep = if line.session.is_some() {
                    HOURS as f64
                } else {
                    60.
                };
                let expired = p.changes.partition_point(|(t, ..)| *t < now - keep);
                p.changes.drain(..expired);
            }
            it.order();
            if line
                .tracks
                .iter()
                .any(|t| source.tracks.contains(&t.name) && t.peak.is_some_and(|db| db > FLOOR))
            {
                it.sound = Some(now);
                it.silent_key = false;
            } else {
                it.silent_key = it.silent(now);
            }
        }
    }

    pub fn merge(&mut self, past: &[overview::Instrument]) {
        for source in past {
            let it = self.instruments.entry(source.name.clone()).or_default();
            for channel in &source.channels {
                let p = it.voice(channel.channel);
                for &(second, ref keys) in &channel.seconds {
                    for &(key, ms) in keys {
                        if second >= self.oldest && key < 128 && ms > 0. {
                            p.play(key, self.origin + second as f64);
                            p.saved.merge(second, key, f64::from(ms));
                        }
                    }
                }
            }
            it.order();
        }
    }
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Voice {
    pub channel: u8,
    pub drums: bool,
    pub last: f64,
    pub pedal: bool,
    pub wheel: bool,
    // One bit for each MIDI key. Also gives a drum's index in the kit.
    keys: u128,
    notes: Vec<Note>,
    pedals: Vec<(f64, Option<f64>)>,
    wheels: Vec<(f64, f32)>,
    bends: Vec<(f64, f32)>,
    patch: Option<String>,
    changes: Vec<(f64, String, bool)>,
    saved: session::Saved,
    previous: f64,
}

#[derive(Debug, Clone, PartialEq)]
struct Note {
    start: f64,
    end: Option<f64>,
    key: u8,
    velocity: u8,
}

impl Voice {
    fn play(&mut self, key: u8, at: f64) {
        self.keys |= 1 << key;
        self.last = self.last.max(at);
    }

    fn low(&self) -> f32 {
        ((self.keys.trailing_zeros() as f32 - 1.) / 6.).floor() * 6.
    }

    pub fn range(&self) -> f32 {
        ((128. - self.keys.leading_zeros() as f32) / 6.).ceil() * 6. - self.low()
    }

    fn hear(&mut self, ch: Option<&Channel>, now: f64, capture: Option<Capture>) {
        let cutoff = now - 60.;
        // The detail can extend across a wide monitor. Keep a minute
        // and the controller positions in force at its left edge.
        self.pedals.retain(|(_, up)| up.is_none_or(|t| t >= cutoff));
        self.notes.retain(|n| n.end.is_none_or(|t| t >= cutoff));
        for events in [&mut self.bends, &mut self.wheels] {
            let old = events.partition_point(|&(t, _)| t < cutoff);
            events.drain(..old.saturating_sub(1));
        }
        let pedal = ch.and_then(|ch| ch.controllers.get(&64));
        self.pedal |= pedal.is_some();
        let down = pedal.is_some_and(|&v| v >= 64);
        match self.pedals.last_mut() {
            Some((_, up)) if up.is_none() => {
                if !down {
                    *up = Some(now);
                }
            }
            _ if down => self.pedals.push((now, None)),
            _ => {}
        }
        if let Some(&v) = ch.and_then(|ch| ch.controllers.get(&1)) {
            self.wheel = true;
            change(&mut self.wheels, now, v as f32 / 127.);
        }
        if let Some(v) = ch.and_then(|ch| ch.bend) {
            // The stream has wheel travel. Assume the usual two semitones
            // each way until a patch can tell us its bend range.
            change(&mut self.bends, now, 2. * v as f32);
        }

        let notes = ch.map_or(&[][..], |ch| ch.notes.as_slice());
        // Each line repeats held keys. A disappearing key has no known
        // release time, e.g. on disconnect. End it at the last sighting.
        for n in self.notes.iter_mut().filter(|n| n.end.is_none()) {
            if !notes
                .iter()
                .any(|&(key, _, a, _)| key == n.key && a / 1000. == n.start)
            {
                n.end = Some(self.previous);
            }
        }
        for &(key, velocity, a, b) in notes {
            if key >= 128 {
                continue;
            }
            let on = a / 1000.;
            let end = b.map(|b| b / 1000.);
            let off = end.unwrap_or(now);
            self.play(key, off);
            let mut from = on;
            if let Some(n) = self
                .notes
                .iter_mut()
                .rev()
                .find(|n| n.key == key && n.start == on)
            {
                from = from.max(n.end.unwrap_or(self.previous));
                n.end = end;
            } else {
                self.notes.push(Note {
                    start: on,
                    end,
                    key,
                    velocity,
                });
            }
            if let Some(capture) = capture {
                let from = from.max(capture.saving_since);
                self.saved.add(
                    key,
                    from - capture.session_start,
                    off - capture.session_start,
                );
            }
        }
        self.previous = now;
    }

    fn tail(&self, off: f64, now: f64) -> Option<f64> {
        let i = self.pedals.partition_point(|&(down, _)| down <= off);
        let up = self.pedals.get(i.checked_sub(1)?)?.1.unwrap_or(now);
        (up - off >= 0.06).then_some(up)
    }
}

fn change(events: &mut Vec<(f64, f32)>, now: f64, value: f32) {
    if events.last().is_none_or(|&(_, old)| old != value) {
        events.push((now, value));
    }
}
