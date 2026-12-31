//! The notes that the listener reports, for the lines of the screen.
//!
//! The screen has to get every note, also one that began and ended between two lines. So a note
//! that ended stays here until a line had it.

use std::collections::{BTreeMap, BTreeSet};

use screen_contract::Channel;
use serde::Deserialize;

use super::remote_clock::RemoteClock;
use crate::chords::PlayedKey;
use crate::numbers::{real, whole};
use crate::time::{Span, Time};

/// The age at which a key says nothing about now. After a new connection, the listener can
/// send notes from before it.
const PLAYED_LATELY: Span = Span::seconds(2);

/// How long after a key that moved a synthesizer can have the sound of it.
const KEY_RINGS: Span = Span::seconds(10);

/// How long a note that is over stays for the chords. Half a bar at the slowest tempo is
/// shorter.
const REMEMBERED: Span = Span::seconds(30);

const SUSTAIN: u8 = 64;
const DRUMS: u8 = 10;

/// A note: its key, its velocity, its start, and its end, or nothing while the key is down.
pub type Note = (u8, u8, f64, Option<f64>);

/// One line of `GET /notes`. The times are milliseconds on the listener's clock.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Notes {
    pub now: f64,
    pub ports: Vec<PortNotes>,
}

#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct PortNotes {
    pub name: String,
    pub connected: bool,
    pub channels: Vec<Channel>,
}

/// A time in tenths of a millisecond, as the screen gets it.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
struct Start(u64);

/// A note as the listener knows it.
#[derive(Clone, Debug, PartialEq, Eq, PartialOrd, Ord)]
struct Key {
    port: String,
    channel: u8,
    number: u8,
    start: Start,
}

#[derive(Clone, Copy, Debug)]
struct Noted {
    note: Note,
    /// A drawn line has the end of the note.
    shown: bool,
}

/// A note that is over, and that no line needs any more.
#[derive(Clone, Debug, PartialEq)]
pub struct PastNote {
    pub port: String,
    pub channel: u8,
    pub note: Note,
}

/// The notes of one connection to the listener. The times in it are milliseconds since `began`.
#[derive(Clone, Debug)]
pub struct Notebook {
    began: Time,
    clock: RemoteClock,
    ports: Vec<PortNotes>,
    notes: BTreeMap<Key, Noted>,
    /// The notes of the last seconds that no line needs any more, for the chords.
    past: Vec<PastNote>,
    /// The notes that the last line said were over. The listener can repeat a line, and those
    /// notes aren't new.
    ended: BTreeSet<Key>,
    /// When a key last went down or up.
    pub played_at: Time,
    /// When that was on each port that has a device now. Nobody knows what was before the port
    /// or the connection came, so it begins with that time.
    touched: BTreeMap<String, Time>,
}

pub fn milliseconds(time: Span) -> f64 {
    real(time.as_nanoseconds() / 100_000) / 10.0
}

pub fn from_milliseconds(value: f64) -> Span {
    Span::nanoseconds(whole(value * 1e6))
}

impl Notebook {
    pub fn new(began: Time) -> Self {
        Self {
            began,
            clock: RemoteClock::default(),
            ports: Vec::new(),
            notes: BTreeMap::new(),
            past: Vec::new(),
            ended: BTreeSet::new(),
            played_at: Time::NEVER,
            touched: BTreeMap::new(),
        }
    }

    /// Takes one line.
    pub fn hear(&mut self, line: Notes, arrival: Time) {
        let since = arrival - self.began;
        self.clock.hear(from_milliseconds(line.now), since, arrival);
        let present = milliseconds(since);
        let before = std::mem::take(&mut self.ended);
        let mut sounding = BTreeSet::new();
        for port in &line.ports {
            if !self.touched.contains_key(&port.name) {
                self.touched.insert(port.name.clone(), arrival);
            }
            for channel in &port.channels {
                for note in &channel.notes {
                    let key = Key {
                        port: port.name.clone(),
                        channel: channel.channel,
                        number: note.0,
                        start: Start(note.2.to_bits()),
                    };
                    if note.3.is_some() {
                        self.ended.insert(key.clone());
                    } else {
                        sounding.insert(key.clone());
                    }
                    if self.notes.contains_key(&key) || !before.contains(&key) {
                        self.take(key, *note, line.now, arrival, present);
                    }
                }
            }
        }
        self.ports = line.ports;
        let ports = &self.ports;
        self.touched.retain(|name, _| {
            let named = |port: &PortNotes| port.connected && port.name == *name;
            ports.iter().any(named)
        });
        // A line has every key that is down, so the end of the others got lost.
        for (key, held) in &mut self.notes {
            if held.note.3.is_none() && !sounding.contains(key) {
                held.note.3 = Some(present);
            }
        }
    }

    /// Takes a note of a line, which can be a new one or the end of one.
    fn take(&mut self, key: Key, note: Note, now: f64, arrival: Time, present: f64) {
        // A time of the listener's future would be a note that isn't there yet.
        let clock = &self.clock;
        let local = |remote| milliseconds(clock.local(from_milliseconds(remote))).min(present);
        let mut moved = Vec::new();
        let port = key.port.clone();
        let held = self.notes.entry(key).or_insert_with(|| {
            moved.push(note.2);
            Noted {
                note: (note.0, note.1, local(note.2), None),
                shown: false,
            }
        });
        if let Some(end) = note.3
            && held.note.3.is_none()
        {
            held.note.3 = Some(local(end).max(held.note.2));
            moved.push(end);
        }
        for remote in moved {
            self.touched.insert(port.clone(), arrival);
            if from_milliseconds(now - remote) < PLAYED_LATELY {
                self.played_at = arrival;
            }
        }
    }

    /// Ends every note, because nobody knows about them any more.
    pub fn close(&mut self, at: Time) {
        let end = milliseconds(at - self.began);
        for held in self.notes.values_mut() {
            held.note.3.get_or_insert(end);
        }
        self.ports.clear();
        self.ended.clear();
        self.clock = RemoteClock::default();
        self.touched.clear();
    }

    /// Returns what a line has now of some ports, with one entry for each channel that has
    /// something to show.
    pub fn view(&mut self, ports: &[String]) -> Vec<Channel> {
        let mut channels = BTreeMap::new();
        for port in self.ports.iter().filter(|port| ports.contains(&port.name)) {
            for each in &port.channels {
                let bend = each.bend.filter(|bend| *bend != 0.0);
                if each.controllers.is_empty() && bend.is_none() {
                    continue;
                }
                let held = of(&mut channels, each.channel);
                held.controllers.extend(&each.controllers);
                held.bend = bend.or(held.bend);
            }
        }
        for (key, noted) in &mut self.notes {
            if ports.contains(&key.port) {
                of(&mut channels, key.channel).notes.push(noted.note);
                noted.shown = noted.note.3.is_some();
            }
        }
        let mut list: Vec<_> = channels.into_values().collect();
        for channel in &mut list {
            channel
                .notes
                .sort_by(|x, y| x.2.total_cmp(&y.2).then(x.0.cmp(&y.0)));
        }
        list
    }

    /// Forgets the notes whose end is in the line that was drawn last. It also forgets the ones
    /// that ended long ago and that no instrument shows. It returns all of them.
    pub fn sent(&mut self, now: Time) -> Vec<PastNote> {
        let old = milliseconds(now - PLAYED_LATELY - self.began);
        let is_over = |held: &Noted| held.shown || held.note.3.is_some_and(|end| end < old);
        let over = self.notes.extract_if(.., |_, held| is_over(held));
        over.map(|(key, held)| PastNote {
            port: key.port,
            channel: key.channel,
            note: held.note,
        })
        .collect()
    }

    /// Keeps a note that no line needs any more, and forgets the ones that are too old.
    pub fn remember(&mut self, note: PastNote, now: Time) {
        let oldest = milliseconds(now - REMEMBERED - self.began);
        self.past
            .retain(|past| past.note.3.is_none_or(|end| end >= oldest));
        self.past.push(note);
    }

    /// Returns the keys that somebody played in the last seconds, without the drums.
    pub fn keys_played(&self, now: Time) -> Vec<PlayedKey> {
        let at = |value| self.began + from_milliseconds(value);
        let past = self.past.iter();
        let past = past.map(|each| (&each.port, each.channel, each.note));
        let held = self.notes.iter();
        let held = held.map(|(key, held)| (&key.port, key.channel, held.note));
        past.chain(held)
            .filter(|(_, channel, note)| *channel != DRUMS && note.0 < 128)
            .map(|(port, _, note)| PlayedKey {
                port: port.clone(),
                key: note.0,
                start: at(note.2),
                end: note.3.map_or(now, at),
                down: note.3.is_none(),
            })
            .collect()
    }

    /// Says whether it's known that nobody plays on some ports: each one has a device, no key
    /// and no pedal is down there, and none moved for a while.
    pub fn is_untouched(&self, ports: &[String], now: Time) -> bool {
        let rests = |name: &String| {
            let touched = self.touched.get(name);
            touched.is_some_and(|at| now - *at >= KEY_RINGS) && !self.holds(name)
        };
        !ports.is_empty() && ports.iter().all(rests)
    }

    /// Says whether a key or the sustain pedal is down.
    fn holds(&self, port: &str) -> bool {
        let pedal = |channel: &Channel| channel.controllers.get(&SUSTAIN) >= Some(&64);
        let mut notes = self.notes.iter();
        notes.any(|(key, held)| key.port == port && held.note.3.is_none())
            || self
                .ports
                .iter()
                .any(|held| held.name == port && held.channels.iter().any(pedal))
    }

    /// Says whether any keyboard is there.
    pub fn any_connected(&self) -> bool {
        self.ports.iter().any(|port| port.connected)
    }

    /// Says whether one of the ports has a device. Without an answer, nobody knows it.
    pub fn connected(&self, ports: &[String]) -> Option<bool> {
        let known = self.ports.iter().filter(|port| ports.contains(&port.name));
        known
            .map(|port| port.connected)
            .reduce(|one, other| one || other)
    }
}

fn of(channels: &mut BTreeMap<u8, Channel>, number: u8) -> &mut Channel {
    channels.entry(number).or_insert_with(|| silent(number))
}

/// A channel on which nobody plays.
pub fn silent(channel: u8) -> Channel {
    Channel {
        channel,
        bend: Some(0.0),
        ..Channel::default()
    }
}
