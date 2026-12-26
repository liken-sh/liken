//! Makes a MIDI file of the log of the notes.

use std::collections::BTreeMap;
use std::io;
use std::path::Path;

use super::timing::Timing;
use super::{Line, from_hex};
use crate::journal;
use crate::midi::{Action, PEDALS, action, smf};
use crate::session::{Instrument, Role};

/// The finished file of one instrument.
#[derive(Debug, PartialEq)]
pub struct Score {
    pub file: Vec<u8>,
    /// The notes in the file.
    pub count: u64,
    /// How many times the recorder lost something.
    pub lost: u64,
    /// The notes that came before the first frame of the audio, after the
    /// last one, or while no recorder saved any.
    pub outside: u64,
}

/// Reads the whole log, and returns how many of its lines are broken. Returns
/// `None` when there is no log.
pub fn broken_lines(log: &Path) -> io::Result<Option<u64>> {
    match std::fs::metadata(log) {
        Err(error) if error.kind() == io::ErrorKind::NotFound => return Ok(None),
        found => found?,
    };
    let mut wrong = 0;
    let unreadable = journal::read(log, |line| {
        if let Line::Message { bytes, .. } = line {
            wrong += u64::from(from_hex(&bytes).is_none());
        }
    })?;
    Ok(Some(unreadable + wrong))
}

/// A port, and a channel from 1, or 0 for the messages that have none.
type Key = (usize, u8);

struct Track {
    events: smf::Track,
    /// How many times each note was struck and not released.
    held: BTreeMap<u8, u32>,
    pedals: BTreeMap<u8, u8>,
}

impl Track {
    fn message(&mut self, frame: u64, message: &[u8]) {
        match action(message) {
            Some((_, Action::NoteOn { note, .. })) => *self.held.entry(note).or_default() += 1,
            Some((_, Action::NoteOff { note })) => {
                // Without its start, the end of a note says nothing.
                let Some(held) = self.held.get_mut(&note) else {
                    return;
                };
                *held -= 1;
                if *held == 0 {
                    self.held.remove(&note);
                }
            }
            Some((channel, Action::Controller { number, value })) => {
                if action(message).is_some_and(|(_, action)| action.ends_notes()) {
                    // Many programs ignore this message in a file.
                    self.release_notes(frame, channel);
                }
                if PEDALS.contains(&number) {
                    self.pedals.insert(number, value);
                }
            }
            _ => {}
        }
        self.events.message(frame, message);
    }

    fn release_notes(&mut self, frame: u64, channel: u8) {
        for (note, times) in std::mem::take(&mut self.held) {
            for _ in 0..times {
                self.events.message(frame, &[0x7F + channel, note, 64]);
            }
        }
    }

    /// Ends what is held at a frame after which nothing is known.
    fn release(&mut self, frame: u64, channel: u8) {
        if channel == 0 {
            return;
        }
        self.release_notes(frame, channel);
        for (pedal, value) in std::mem::take(&mut self.pedals) {
            if value > 0 {
                self.events.message(frame, &[0xAF + channel, pedal, 0]);
            }
        }
    }
}

struct Writer<'a> {
    instrument: &'a Instrument,
    timing: &'a Timing,
    /// The run that wrote the lines that come now.
    run: Option<usize>,
    tracks: BTreeMap<Key, Track>,
    count: u64,
    lost: u64,
    outside: u64,
}

impl Writer<'_> {
    fn port(&self, id: &str) -> Option<usize> {
        let ports = &self.instrument.ports;
        ports
            .iter()
            .position(|port| self.instrument.port_id(port) == id)
    }

    fn read(&mut self, line: Line) {
        match line {
            Line::Run { .. } => {
                self.end_run();
                self.run = Some(self.run.map_or(0, |run| run + 1));
            }
            Line::Anchor { .. } => {}
            Line::Message { at, port, bytes } => {
                let (Some(port), Some(message)) = (self.port(&port), from_hex(&bytes)) else {
                    return;
                };
                let is_note = matches!(action(&message), Some((_, Action::NoteOn { .. })));
                let frame = self.run.and_then(|run| self.timing.frame_at(run, at));
                let Some(frame) = frame else {
                    self.outside += u64::from(is_note);
                    return;
                };
                self.count += u64::from(is_note);
                self.track(port, &message).message(frame, &message);
            }
            Line::Lost { at, port } => {
                let Some(port) = self.port(&port) else {
                    return;
                };
                self.lost += 1;
                if let Some(frame) = self.run.and_then(|run| self.timing.frame_at(run, at)) {
                    let tracks = self.tracks.range_mut((port, 0)..=(port, 16));
                    tracks.for_each(|((_, channel), track)| track.release(frame, *channel));
                }
            }
        }
    }

    fn end_run(&mut self) {
        if let Some(run) = self.run {
            let end = self.timing.end_of(run);
            for ((_, channel), track) in &mut self.tracks {
                track.release(end, *channel);
            }
        }
    }

    fn track(&mut self, port: usize, message: &[u8]) -> &mut Track {
        let channel = action(message).map_or(0, |(channel, _)| channel);
        let instrument = self.instrument;
        self.tracks.entry((port, channel)).or_insert_with(|| {
            let port = &instrument.ports[port];
            let patches: Vec<&str> = instrument
                .parts
                .iter()
                // What the instrument sends is about itself, and plays no
                // part.
                .filter(|part| port.role == Role::PlayedFrom && part.channel == Some(channel))
                .filter_map(|part| part.patch.as_deref())
                .filter(|patch| !patch.is_empty())
                .collect();
            let patches = patches.join(" + ");
            let mut events = smf::Track::new(&match (channel, patches.as_str()) {
                (0, _) => port.name.clone(),
                (_, "") => format!("{} {channel}", port.name),
                _ => format!("{} {channel}: {patches}", port.name),
            });
            if !patches.is_empty() {
                events.instrument(&patches);
            }
            Track {
                events,
                held: BTreeMap::new(),
                pedals: BTreeMap::new(),
            }
        })
    }
}

/// Reads the log and writes the file of one instrument. The audio has this
/// rate and this length. The same log always makes the same file.
///
/// It reads the log twice, because the frame of a message follows from an
/// anchor after it. So the memory holds the anchors and the finished file, and
/// never the whole log.
pub fn write(
    log: &Path,
    instrument: &Instrument,
    sample_rate: u32,
    frames: u64,
) -> io::Result<Score> {
    let mut timing = Timing::new(sample_rate, frames);
    journal::read(log, |line| timing.read(&line))?;
    let mut writer = Writer {
        instrument,
        timing: &timing,
        run: None,
        tracks: BTreeMap::new(),
        count: 0,
        lost: 0,
        outside: 0,
    };
    journal::read(log, |line| writer.read(line))?;
    writer.end_run();
    let tracks = writer.tracks.into_values().map(|track| track.events);
    let file = smf::file(&instrument.name, sample_rate, frames, tracks.collect());
    let file = file.ok_or_else(|| {
        let message = format!("a MIDI file can't have {sample_rate} ticks in each second");
        io::Error::new(io::ErrorKind::Unsupported, message)
    })?;
    Ok(Score {
        file,
        count: writer.count,
        lost: writer.lost,
        outside: writer.outside,
    })
}

#[cfg(test)]
pub mod tests;
