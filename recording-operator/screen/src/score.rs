//! What the keyboards play, by MIDI channel, and what each `Sequencer` plays. Times are seconds on control's
//! clock.
#[cfg(test)]
mod tests;

use std::collections::BTreeMap;

use crate::{
    contract::{Channel, Line},
    history::KEPT,
    meter::{CLIP_SHOWN, FLOOR},
    overview,
};

/// How long a key has to be down without any sound, in seconds, before that
/// is a fault.
const PATIENCE: f64 = 2.0;

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Score {
    instruments: BTreeMap<String, Instrument>,
    /// By the names of the `Sequencer`s. They aren't among the voices of an instrument,
    /// because a note without a sound is a fault only there, and because its keyboard can
    /// be away.
    sequencers: BTreeMap<String, Voice>,
    active: bool,
}

#[derive(Debug, Clone, Default, PartialEq)]
struct Instrument {
    voices: BTreeMap<u8, Voice>,
    /// When it had sound last.
    sound: Option<f64>,
    /// Since when the level of its sound is known. Before that, a key can have
    /// had sound that nobody saw.
    measured: Option<f64>,
    /// When a key was last down for too long without any sound.
    silent: Option<f64>,
}

impl Instrument {
    fn voice(&mut self, channel: u8) -> &mut Voice {
        self.voices.entry(channel).or_insert_with(|| Voice {
            channel,
            drums: channel == 10,
            ..Voice::default()
        })
    }

    /// When a key was last down for too long without any sound, up to `now`.
    fn silent(&self, now: f64) -> Option<f64> {
        let unheard = |start: f64| self.sound.is_none_or(|sound| sound < start);
        let since = self.measured.unwrap_or(f64::INFINITY);
        let notes = self.voices.values().flat_map(|voice| &voice.notes);
        notes
            .filter(|note| unheard(note.start))
            .map(|note| (note.start.max(since), note.end.unwrap_or(now)))
            .filter(|(start, end)| end - start >= PATIENCE)
            .map(|(_, end)| end)
            .chain(self.silent)
            .reduce(f64::max)
    }
}

impl Score {
    pub fn voices(&self, name: &str) -> impl Iterator<Item = &Voice> {
        let instrument = self.instruments.get(name);
        instrument.into_iter().flat_map(|it| it.voices.values())
    }

    pub fn sequencer(&self, name: &str) -> Option<&Voice> {
        self.sequencers.get(name)
    }

    pub fn active(&self) -> bool {
        self.active
    }

    /// Whether somebody played an instrument that gave no sound. As with a
    /// clip, a session says it until its end, unless the sound comes.
    pub fn no_sound(&self, name: &str, session: bool, now: f64) -> bool {
        let silent = self.instruments.get(name).and_then(|it| it.silent(now));
        silent.is_some_and(|at| session || now < at + CLIP_SHOWN)
    }

    pub fn hear(&mut self, line: &Line, session: bool, now: f64) {
        self.active = false;
        for (name, it) in &mut self.instruments {
            if !line.instruments.iter().any(|i| i.name == *name) {
                for voice in it.voices.values_mut() {
                    voice.hear(None, now);
                }
            }
        }
        for source in &line.instruments {
            let it = self.instruments.entry(source.name.clone()).or_default();
            for part in source.parts.iter().filter(|part| part.drums) {
                it.voice(part.channel).drums = true;
            }
            let channels = if source.connected == Some(false) {
                &[][..]
            } else {
                source.channels.as_slice()
            };
            for channel in channels {
                self.active |= channel.notes.iter().any(|n| n.0 < 128);
                it.voice(channel.channel);
            }
            for voice in it.voices.values_mut() {
                let channel = channels.iter().find(|c| c.channel == voice.channel);
                voice.hear(channel, now);
            }
            let returns = line.tracks.iter();
            let peak = returns
                .filter(|track| source.tracks.contains(&track.name))
                .filter_map(|track| track.peak)
                .reduce(f64::max);
            it.measured = peak.and(it.measured.or(Some(now)));
            if peak.is_some_and(|peak| peak > FLOOR) {
                it.sound = Some(now);
                it.silent = None;
            } else {
                // A session doesn't begin with an old warning.
                let shown = |at: &f64| session || now < at + CLIP_SHOWN;
                it.silent = it.silent(now).filter(shown);
            }
        }
        self.hear_sequencers(line, now);
    }

    fn hear_sequencers(&mut self, line: &Line, now: f64) {
        for (name, voice) in &mut self.sequencers {
            if !line.sequencers.iter().any(|it| it.name == *name) {
                voice.hear(None, now);
            }
        }
        for source in &line.sequencers {
            let channel = &source.plays;
            let voice = self.sequencers.entry(source.name.clone()).or_default();
            voice.channel = channel.channel;
            voice.drums = source.drums || channel.channel == 10;
            voice.hear(Some(channel), now);
            self.active |= channel.notes.iter().any(|n| n.0 < 128);
        }
    }

    /// The keys of the session so far keep the height of each key on the
    /// page the same after a new connection.
    pub fn merge(&mut self, past: &[overview::Instrument]) {
        for source in past {
            let it = self.instruments.entry(source.name.clone()).or_default();
            for channel in &source.channels {
                let voice = it.voice(channel.channel);
                let keys = channel.seconds.iter().flat_map(|(_, keys)| keys.iter());
                for (key, _) in keys.filter(|(key, ms)| *key < 128 && *ms > 0.) {
                    voice.keys |= 1 << key;
                }
            }
        }
    }
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Voice {
    pub channel: u8,
    pub drums: bool,
    /// One bit for each MIDI key that was played.
    pub keys: u128,
    pub notes: Vec<Note>,
    pub bends: Vec<(f64, f32)>,
    pedals: Vec<(f64, Option<f64>)>,
    previous: f64,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Note {
    pub start: f64,
    pub end: Option<f64>,
    pub key: u8,
    pub velocity: u8,
}

impl Voice {
    fn hear(&mut self, ch: Option<&Channel>, now: f64) {
        let cutoff = now - KEPT;
        self.pedals.retain(|(_, up)| up.is_none_or(|t| t >= cutoff));
        // A tail can reach into the page after its note has left.
        let left = |t: f64| t < cutoff;
        let gone = |v: &Self, n: &Note| n.end.is_some_and(left) && v.tail(n, now).is_none_or(left);
        let notes = std::mem::take(&mut self.notes);
        let mut kept = Vec::new();
        // The next note of a key takes the place of the tail before it.
        let mut struck = 0u128;
        for note in notes.into_iter().rev().filter(|n| !gone(self, n)) {
            let covered = struck >> note.key & 1 == 1;
            if note.start < cutoff {
                struck |= 1 << note.key;
            }
            if !covered || !note.end.is_some_and(left) {
                kept.push(note);
            }
        }
        kept.reverse();
        self.notes = kept;
        let old = self.bends.partition_point(|&(t, _)| t < cutoff);
        // The one before the left edge is still in force there.
        self.bends.drain(..old.saturating_sub(1));

        let pedal = ch.and_then(|ch| ch.controllers.get(&64));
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
        if let Some(bend) = ch.and_then(|ch| ch.bend) {
            // The stream has wheel travel. Assume the usual two semitones
            // each way until a patch can tell us its bend range.
            let bend = 2. * bend as f32;
            if self.bends.last().is_none_or(|&(_, old)| old != bend) {
                self.bends.push((now, bend));
            }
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
        for &(key, velocity, start, end) in notes.iter().filter(|n| n.0 < 128) {
            let (start, end) = (start / 1000., end.map(|ms| ms / 1000.));
            self.keys |= 1 << key;
            let known = self.notes.iter_mut().rev();
            if let Some(n) = known.into_iter().find(|n| n.key == key && n.start == start) {
                n.end = end;
            } else {
                self.notes.push(Note {
                    start,
                    end,
                    key,
                    velocity,
                });
            }
        }
        self.previous = now;
    }

    /// Until when the pedal holds a note whose key is up.
    pub fn tail(&self, note: &Note, now: f64) -> Option<f64> {
        let off = note.end?;
        let i = self.pedals.partition_point(|&(down, _)| down <= off);
        let up = self.pedals.get(i.checked_sub(1)?)?.1.unwrap_or(now);
        (up - off >= 0.06).then_some(up)
    }
}
