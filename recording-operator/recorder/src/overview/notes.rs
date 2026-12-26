//! Which keys were down in each second.

use std::collections::{BTreeMap, BTreeSet};

use super::Line;

/// The most entries, at 8 bytes each. One is a note in one second. Ten
/// fingers that never rest need 12 hours to make 432,000.
const MOST_ENTRIES: usize = 1024 * 1024;

#[derive(Clone, Copy, Debug, PartialEq)]
struct Entry {
    second: u32,
    note: u8,
    /// For how much of the second the note was down.
    milliseconds: u16,
}

#[derive(Debug, Default)]
struct Channel {
    /// In the order of the seconds, and then of the notes.
    entries: Vec<Entry>,
    /// The notes that are down, by the port that sent them, and the time up
    /// to which `entries` has them.
    down: BTreeMap<(usize, u8), u64>,
    /// The seconds that the journal doesn't have as they are now.
    unsaved: BTreeSet<u32>,
}

/// A second, and each note with its milliseconds.
pub type Row = (u32, Vec<(u8, u16)>);

/// A pedal doesn't count, because it holds the sound and not the key. Every
/// time is in milliseconds since the start of the session.
#[derive(Debug)]
pub struct Notes {
    instruments: Vec<String>,
    channels: BTreeMap<(usize, u8), Channel>,
    entries: usize,
    until: Option<u32>,
    most_entries: usize,
}

impl Notes {
    pub fn new(instruments: Vec<String>) -> Self {
        Self {
            instruments,
            channels: BTreeMap::new(),
            entries: 0,
            until: None,
            most_entries: MOST_ENTRIES,
        }
    }

    #[cfg(test)]
    pub fn with_room_for(mut self, entries: usize) -> Self {
        self.most_entries = entries;
        self
    }

    pub fn press(&mut self, instrument: usize, port: usize, channel: u8, note: u8, at: u64) {
        // A second note on without a note off between them changes nothing.
        let channel = self.channels.entry((instrument, channel)).or_default();
        channel.down.entry((port, note)).or_insert(at);
    }

    pub fn release(&mut self, instrument: usize, port: usize, channel: u8, note: u8, at: u64) {
        let key = (instrument, channel);
        let down = self.channels.get_mut(&key).map(|c| &mut c.down);
        if let Some(since) = down.and_then(|down| down.remove(&(port, note))) {
            // A drum pad sends both at once, and it was still struck.
            self.add(key, note, since, at.max(since + 1));
        }
    }

    /// Ends every note that a port has on `channel`, or on all of them.
    pub fn release_all(&mut self, instrument: usize, port: usize, channel: Option<u8>, at: u64) {
        let held: Vec<(u8, u8)> = self
            .channels
            .iter()
            .filter(|((of, number), _)| *of == instrument && channel.is_none_or(|c| c == *number))
            .flat_map(|((_, number), c)| c.down.keys().map(move |key| (*number, *key)))
            .filter(|(_, (of, _))| *of == port)
            .map(|(number, (_, note))| (number, note))
            .collect();
        for (number, note) in held {
            self.release(instrument, port, number, note, at);
        }
    }

    /// Counts the notes that are down up to now.
    pub fn advance(&mut self, now: u64) {
        let mut parts = Vec::new();
        for (key, channel) in &mut self.channels {
            for ((_, note), since) in &mut channel.down {
                if *since < now {
                    parts.push((*key, *note, *since));
                    *since = now;
                }
            }
        }
        for (key, note, since) in parts {
            self.add(key, note, since, now);
        }
    }

    fn add(&mut self, key: (usize, u8), note: u8, mut since: u64, until: u64) {
        while since < until {
            let end = until.min((since / 1000 + 1) * 1000);
            let entry = Entry {
                second: (since / 1000) as u32,
                note,
                milliseconds: (end - since) as u16,
            };
            if !self.count(key, entry) {
                return;
            }
            since = end;
        }
    }

    /// Adds to an entry, or makes it. Returns false when there is no space.
    fn count(&mut self, key: (usize, u8), entry: Entry) -> bool {
        if self.until.is_some_and(|until| entry.second >= until) {
            return false;
        }
        let channel = self.channels.entry(key).or_default();
        let place = channel
            .entries
            .binary_search_by_key(&(entry.second, entry.note), |e| (e.second, e.note));
        match place {
            Ok(place) => {
                let there = &mut channel.entries[place].milliseconds;
                // Two ports can have the same note.
                *there = there.saturating_add(entry.milliseconds).min(1000);
            }
            Err(_) if self.entries >= self.most_entries => {
                self.until = Some(entry.second);
                eprintln!(
                    "recorder: the overview has no space for the notes after second {}, and the MIDI files have all of them",
                    entry.second
                );
                return false;
            }
            Err(place) => {
                channel.entries.insert(place, entry);
                self.entries += 1;
            }
        }
        channel.unsaved.insert(entry.second);
        true
    }

    /// Takes a line that an earlier recorder wrote.
    pub fn restore(&mut self, line: &Line) {
        let Line::Notes {
            second,
            instrument,
            channel,
            down,
        } = line
        else {
            return;
        };
        let Some(index) = self.instruments.iter().position(|name| name == instrument) else {
            return;
        };
        let key = (index, *channel);
        for (note, milliseconds) in down {
            // A line has all of its second, so it replaces what is there.
            if let Some(channel) = self.channels.get_mut(&key) {
                channel
                    .entries
                    .iter_mut()
                    .rev()
                    .take_while(|entry| entry.second >= *second)
                    .filter(|entry| (entry.second, entry.note) == (*second, *note))
                    .for_each(|entry| entry.milliseconds = 0);
            }
            self.count(
                key,
                Entry {
                    second: *second,
                    note: *note,
                    milliseconds: *milliseconds,
                },
            );
        }
        if let Some(channel) = self.channels.get_mut(&key) {
            channel.unsaved.remove(second);
        }
    }

    /// Returns a line for each second that changed since the last call.
    pub fn unsaved(&mut self) -> Vec<Line> {
        let mut lines = Vec::new();
        for ((instrument, number), channel) in &mut self.channels {
            for second in std::mem::take(&mut channel.unsaved) {
                let start = channel.entries.partition_point(|e| e.second < second);
                let down = channel.entries[start..]
                    .iter()
                    .take_while(|entry| entry.second == second)
                    .map(|entry| (entry.note, entry.milliseconds))
                    .collect();
                lines.push(Line::Notes {
                    second,
                    instrument: self.instruments[*instrument].clone(),
                    channel: *number,
                    down,
                });
            }
        }
        lines
    }

    pub fn instruments(&self) -> &[String] {
        &self.instruments
    }

    /// The first second whose notes didn't all fit.
    pub fn until(&self) -> Option<u32> {
        self.until
    }

    /// The channels of an instrument that had a note.
    pub fn channels(&self, instrument: usize) -> Vec<u8> {
        self.channels
            .iter()
            .filter(|((of, _), channel)| *of == instrument && !channel.entries.is_empty())
            .map(|((_, number), _)| *number)
            .collect()
    }

    pub fn copy(&self, instrument: usize, channel: u8) -> Vec<Row> {
        let Some(channel) = self.channels.get(&(instrument, channel)) else {
            return Vec::new();
        };
        channel
            .entries
            .chunk_by(|one, other| one.second == other.second)
            .map(|entries| {
                let notes = entries.iter().map(|e| (e.note, e.milliseconds));
                (entries[0].second, notes.collect())
            })
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn notes() -> Notes {
        Notes::new(vec!["synth".into()])
    }

    #[test]
    fn a_note_counts_in_every_second_in_which_it_is_down() {
        let mut notes = notes();
        notes.press(0, 0, 1, 60, 1900);
        notes.press(0, 0, 1, 48, 2100);
        notes.advance(2500);
        assert_eq!(
            notes.copy(0, 1),
            [(1, vec![(60, 100)]), (2, vec![(48, 400), (60, 500)])]
        );
        notes.release(0, 0, 1, 60, 3001);
        notes.release_all(0, 0, None, 2600);
        assert_eq!(
            notes.copy(0, 1),
            [
                (1, vec![(60, 100)]),
                (2, vec![(48, 500), (60, 1000)]),
                (3, vec![(60, 1)])
            ]
        );
        assert_eq!(notes.channels(0), [1]);
        assert_eq!(notes.copy(0, 2), []);
    }

    #[test]
    fn a_strike_without_a_length_and_a_note_of_two_ports_still_count() {
        let mut notes = notes();
        notes.press(0, 0, 10, 36, 500);
        notes.release(0, 0, 10, 36, 500);
        for port in 0..2 {
            notes.press(0, port, 1, 60, 0);
        }
        notes.release_all(0, 0, Some(1), 900);
        notes.advance(900);
        assert_eq!(notes.copy(0, 10), [(0, vec![(36, 1)])]);
        assert_eq!(notes.copy(0, 1), [(0, vec![(60, 1000)])]);
    }

    /// 12 hours in which ten notes are always down and change every second.
    #[test]
    fn twelve_hours_of_dense_playing_fit_in_a_few_megabytes() {
        let mut notes = notes();
        for second in 0..12 * 3600u64 {
            for finger in 0..10 {
                let note = 40 + finger * 4 + (second % 4) as u8;
                notes.press(0, 0, 1, note, second * 1000);
                notes.release(0, 0, 1, note, second * 1000 + 990);
            }
        }
        assert_eq!(notes.until(), None);
        let json = serde_json::to_vec(&notes.copy(0, 1)).unwrap();
        assert!(json.len() < 5_000_000, "{} bytes", json.len());
    }
}
