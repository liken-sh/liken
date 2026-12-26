//! What sounds on each port now, and what each reader hasn't seen of it.

use std::collections::{BTreeMap, VecDeque};

use super::{Channel, Port, Sounded};
use crate::midi::{Action, action};

/// The most notes of one channel that ended and wait for a reader. A MIDI
/// cable needs 15 seconds for them, and the server closes the connection of a
/// reader that takes nothing for 10. When there are more, the reader misses
/// the oldest.
const MOST_ENDED: usize = 8192;

const SUSTAIN: u8 = 64;

/// The controllers that "reset all controllers" sets, and to what
/// (MIDI RP-015).
const RESET: [(u8, u8); 6] = [(1, 0), (11, 127), (64, 0), (65, 0), (66, 0), (67, 0)];

struct Sounding {
    velocity: u8,
    start: u64,
    /// False when only the pedal holds the note.
    is_down: bool,
}

struct Ended {
    /// The number of the end, counted over all channels.
    number: u64,
    note: Sounded,
}

#[derive(Default)]
struct Voices {
    sounding: BTreeMap<u8, Sounding>,
    ended: VecDeque<Ended>,
    controllers: BTreeMap<u8, u8>,
    bend: i16,
    program: Option<u8>,
}

impl Voices {
    fn end(&mut self, note: u8, at: u64, number: &mut u64) {
        if let Some(sounding) = self.sounding.remove(&note) {
            *number += 1;
            // A loss is found later than the last message of its port.
            let end = at.max(sounding.start);
            self.ended.push_back(Ended {
                number: *number,
                note: (note, sounding.velocity, sounding.start, Some(end)),
            });
            if self.ended.len() > MOST_ENDED {
                self.ended.pop_front();
            }
        }
    }

    fn end_all(&mut self, at: u64, number: &mut u64, which: impl Fn(&Sounding) -> bool) {
        let notes = self.sounding.iter().filter(|(_, sounding)| which(sounding));
        let notes: Vec<u8> = notes.map(|(note, _)| *note).collect();
        for note in notes {
            self.end(note, at, number);
        }
    }

    fn is_sustained(&self) -> bool {
        self.controllers.get(&SUSTAIN).is_some_and(|v| *v >= 64)
    }

    /// Lets a key go. The pedal keeps its note.
    fn release(&mut self, at: u64, number: &mut u64, which: impl Fn(u8) -> bool) {
        for (note, sounding) in &mut self.sounding {
            sounding.is_down &= !which(*note);
        }
        if !self.is_sustained() {
            self.end_all(at, number, |sounding| !sounding.is_down);
        }
    }

    fn act(&mut self, at: u64, action: Action, number: &mut u64) {
        match action {
            Action::NoteOn { note, velocity } => {
                // The key can be struck again while the pedal holds it.
                self.end(note, at, number);
                let sounding = Sounding {
                    velocity,
                    start: at,
                    is_down: true,
                };
                self.sounding.insert(note, sounding);
            }
            Action::NoteOff { note } => self.release(at, number, |other| other == note),
            Action::Controller { number: 120, .. } => self.end_all(at, number, |_| true),
            Action::Controller { number: 121, .. } => {
                self.bend = 0;
                for (controller, value) in RESET {
                    self.controllers
                        .entry(controller)
                        .and_modify(|there| *there = value);
                }
                self.release(at, number, |_| false);
            }
            action if action.ends_notes() => self.release(at, number, |_| true),
            Action::Controller {
                number: controller,
                value,
            } => {
                self.controllers.insert(controller, value);
                // The end of the pedal ends the notes that only it held.
                self.release(at, number, |_| false);
            }
            Action::Program(program) => self.program = Some(program),
            Action::Bend(bend) => self.bend = bend,
            Action::Pressure => {}
        }
    }
}

struct Cable {
    name: String,
    connected: bool,
    channels: BTreeMap<u8, Voices>,
}

/// Every time is in milliseconds.
pub struct Picture {
    cables: Vec<Cable>,
    version: u64,
    /// How many notes ended.
    ended: u64,
    /// Each reader, and how many notes had ended at its last line.
    readers: BTreeMap<u64, u64>,
    next_reader: u64,
}

impl Picture {
    pub fn new(names: Vec<String>) -> Self {
        let cable = |name| Cable {
            name,
            connected: false,
            channels: BTreeMap::new(),
        };
        Self {
            cables: names.into_iter().map(cable).collect(),
            version: 0,
            ended: 0,
            readers: BTreeMap::new(),
            next_reader: 0,
        }
    }

    pub fn name(&self, port: usize) -> &str {
        &self.cables[port].name
    }

    /// Changes with everything that a reader should get at once.
    pub fn version(&self) -> u64 {
        self.version
    }

    pub fn connect(&mut self, port: usize, connected: bool) {
        let cable = &mut self.cables[port];
        self.version += u64::from(cable.connected != connected);
        cable.connected = connected;
    }

    pub fn hear(&mut self, port: usize, at: u64, message: &[u8]) {
        let Some((channel, action)) = action(message) else {
            return;
        };
        if action == Action::Pressure {
            return;
        }
        let voices = self.cables[port].channels.entry(channel).or_default();
        voices.act(at, action, &mut self.ended);
        self.version += 1;
        self.forget();
    }

    /// Ends every note of a port, because a note off may be missing. The
    /// controllers aren't known any more either.
    pub fn lose(&mut self, port: usize, at: u64) {
        for voices in self.cables[port].channels.values_mut() {
            voices.end_all(at, &mut self.ended, |_| true);
            voices.controllers.clear();
            voices.bend = 0;
            voices.program = None;
        }
        self.version += 1;
        self.forget();
    }

    /// Adds a reader. It gets what sounds now, and what ends from now on.
    pub fn join(&mut self) -> u64 {
        let number = self.next_reader;
        self.next_reader += 1;
        self.readers.insert(number, self.ended);
        number
    }

    pub fn leave(&mut self, reader: u64) {
        self.readers.remove(&reader);
        self.forget();
    }

    /// Drops the notes that every reader has.
    fn forget(&mut self) {
        let seen = self.readers.values().min().copied().unwrap_or(self.ended);
        for voices in self.cables.iter_mut().flat_map(|c| c.channels.values_mut()) {
            while voices.ended.front().is_some_and(|e| e.number <= seen) {
                voices.ended.pop_front();
            }
        }
    }

    /// Returns the picture for a reader's next line.
    pub fn take(&mut self, reader: u64) -> Vec<Port> {
        let seen = self
            .readers
            .insert(reader, self.ended)
            .unwrap_or(self.ended);
        let ports = self
            .cables
            .iter()
            .map(|cable| Port {
                name: cable.name.clone(),
                connected: cable.connected,
                channels: cable
                    .channels
                    .iter()
                    .map(|(number, voices)| voices.since(seen, *number))
                    .collect(),
            })
            .collect();
        self.forget();
        ports
    }
}

impl Voices {
    fn since(&self, seen: u64, channel: u8) -> Channel {
        let ended = self.ended.iter().filter(|ended| ended.number > seen);
        let sounding = self.sounding.iter();
        let sounding = sounding.map(|(note, s)| (*note, s.velocity, s.start, None));
        // The highest bend is 8191, and the lowest -8192.
        let bend = f64::from(self.bend) / if self.bend > 0 { 8191.0 } else { 8192.0 };
        Channel {
            channel,
            notes: ended.map(|ended| ended.note).chain(sounding).collect(),
            controllers: self.controllers.clone(),
            bend: (bend * 1000.0).round() / 1000.0,
            program: self.program,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const DOWN: [u8; 3] = [0xB0, 64, 127];
    const UP: [u8; 3] = [0xB0, 64, 0];

    /// A picture of one port with one reader.
    fn picture() -> (Picture, u64) {
        let mut picture = Picture::new(vec!["keys".into()]);
        let reader = picture.join();
        (picture, reader)
    }

    fn notes(picture: &mut Picture, reader: u64) -> Vec<Sounded> {
        let ports = picture.take(reader);
        let channels = ports.into_iter().flat_map(|port| port.channels);
        channels.flat_map(|channel| channel.notes).collect()
    }

    #[test]
    fn a_held_note_is_in_every_line_and_an_ended_one_in_one_more() {
        let (mut picture, reader) = picture();
        picture.hear(0, 5, &[0x90, 60, 100]);
        for _ in 0..2 {
            assert_eq!(notes(&mut picture, reader), [(60, 100, 5, None)]);
        }
        picture.hear(0, 9, &[0x80, 60, 0]);
        picture.hear(0, 10, &[0x90, 62, 90]);
        picture.hear(0, 11, &[0x90, 62, 0]);
        let ended = [(60, 100, 5, Some(9)), (62, 90, 10, Some(11))];
        assert_eq!(notes(&mut picture, reader), ended);
        assert_eq!(notes(&mut picture, reader), []);
    }

    #[test]
    fn a_message_ends_the_notes_that_it_should() {
        let on = |note| [0x90, note, 100];
        let off = |note| [0x80, note, 0];
        let mode = |number| [0xB0, number, 0];
        for (name, messages, want) in [
            (
                "the pedal holds a released key",
                vec![on(60), DOWN, off(60)],
                vec![(60, 100, 0, None)],
            ),
            (
                "the pedal goes up",
                vec![DOWN, on(60), off(60), on(62), UP],
                vec![(60, 100, 1, Some(4)), (62, 100, 3, None)],
            ),
            (
                "a held note is struck again",
                vec![DOWN, on(60), off(60), on(60)],
                vec![(60, 100, 1, Some(3)), (60, 100, 3, None)],
            ),
            (
                "all notes off",
                vec![on(60), on(62), mode(123)],
                vec![(60, 100, 0, Some(2)), (62, 100, 1, Some(2))],
            ),
            (
                "all notes off with the pedal down",
                vec![DOWN, on(60), mode(123), UP],
                vec![(60, 100, 1, Some(3))],
            ),
            (
                "all sound off",
                vec![DOWN, on(60), mode(120)],
                vec![(60, 100, 1, Some(2))],
            ),
            (
                "the controllers are reset",
                vec![DOWN, on(60), off(60), on(62), mode(121)],
                vec![(60, 100, 1, Some(4)), (62, 100, 3, None)],
            ),
        ] {
            let (mut picture, reader) = picture();
            for (at, message) in messages.iter().enumerate() {
                picture.hear(0, at as u64, message);
            }
            assert_eq!(notes(&mut picture, reader), want, "{name}");
        }
    }

    #[test]
    fn a_channel_has_its_controllers_its_bend_and_its_program() {
        let (mut picture, reader) = picture();
        for message in [
            &[0xB2, 1, 40][..],
            &[0xE2, 0, 0],
            &[0xC2, 7],
            &[0xF0, 1, 0xF7],
            &[0xD2, 9],
        ] {
            picture.hear(0, 1, message);
        }
        assert_eq!(picture.version(), 3);
        let channel = picture.take(reader).remove(0).channels.remove(0);
        assert_eq!(
            (
                channel.channel,
                channel.controllers,
                channel.bend,
                channel.program
            ),
            (3, BTreeMap::from([(1, 40)]), -1.0, Some(7))
        );
        picture.hear(0, 2, &[0xE2, 127, 127]);
        assert_eq!(picture.take(reader)[0].channels[0].bend, 1.0);
        picture.hear(0, 2, &[0xB2, 121, 0]);
        let channel = picture.take(reader).remove(0).channels.remove(0);
        assert_eq!((channel.controllers[&1], channel.bend), (0, 0.0));
    }

    #[test]
    fn every_reader_gets_every_note_at_its_own_speed() {
        let (mut picture, prompt) = picture();
        let slow = picture.join();
        let mut all = Vec::new();
        for at in 0..100 {
            picture.hear(0, at, &[0x90, 60, 100]);
            picture.hear(0, at, &[0x90, 60, 0]);
            all.extend(notes(&mut picture, prompt));
        }
        assert_eq!(all.len(), 100);
        assert_eq!(notes(&mut picture, slow), all);
        assert!(picture.cables[0].channels[&1].ended.is_empty());
    }

    #[test]
    fn a_reader_that_takes_nothing_does_not_fill_the_memory() {
        let (mut picture, stuck) = picture();
        for at in 0..MOST_ENDED as u64 + 5 {
            picture.hear(0, at, &[0x90, 60, 100]);
            picture.hear(0, at, &[0x90, 60, 0]);
        }
        let notes = notes(&mut picture, stuck);
        assert_eq!((notes.len(), notes[0].2), (MOST_ENDED, 5));
        picture.leave(stuck);
        picture.hear(0, 1, &[0x90, 60, 100]);
        picture.hear(0, 1, &[0x90, 60, 0]);
        assert!(picture.cables[0].channels[&1].ended.is_empty());
    }

    #[test]
    fn a_port_that_lost_something_holds_nothing() {
        let (mut picture, reader) = picture();
        picture.hear(0, 5, &[0x90, 60, 100]);
        picture.hear(0, 5, &DOWN);
        picture.connect(0, true);
        picture.lose(0, 7);
        picture.connect(0, false);
        let port = picture.take(reader).remove(0);
        assert!(!port.connected);
        assert_eq!(port.channels[0].notes, [(60, 100, 5, Some(7))]);
        assert_eq!(port.channels[0].controllers, BTreeMap::new());
    }
}
