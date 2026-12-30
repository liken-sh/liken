//! Makes a MIDI file of the log of the notes.

use std::collections::BTreeMap;
use std::io::{self, Write};
use std::path::Path;

use super::timing::Timing;
use super::{Line, from_hex};
use crate::journal;
use crate::midi::{Action, PEDALS, action, smf};
use crate::session::{Instrument, Role};

/// The most bytes of tracks that wait in memory for their place in the file.
const MOST_KEPT_BYTES: u64 = 4 * 1024 * 1024;

/// What the finished file of one instrument has.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Score {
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

/// Why there is no file.
#[derive(Debug)]
pub enum Fault {
    /// Reading the log failed.
    Log(io::Error),
    /// Writing the file failed.
    Output(io::Error),
    /// The format can't have this session.
    Format(String),
}

/// A port, and a channel from 1, or 0 for the messages that have none.
type Key = (usize, u8);

struct Track {
    events: smf::Track,
    /// The bytes that `events` had and doesn't have any more.
    gone: u64,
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
            // It ends nothing. The bass of midi-operator sends one in each bar.
            Some((_, Action::Controller { number: 123, .. })) if self.held.is_empty() => return,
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

/// One pass over the log. The tracks come out of the log all at once, and the
/// file has one after another. So each pass gives `out` a single track, and
/// keeps those after it that are small.
struct Pass<'a> {
    instrument: &'a Instrument,
    timing: &'a Timing,
    /// The run that wrote the lines that come now.
    run: Option<usize>,
    tracks: BTreeMap<Key, Track>,
    score: Score,
    /// The track that goes to `out`.
    streamed: Option<Key>,
    /// The tracks that stay in memory. Of all others, only the length does.
    kept: &'a [(Key, u64)],
    out: &'a mut dyn Write,
    written: io::Result<()>,
}

impl Pass<'_> {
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
                    self.score.outside += u64::from(is_note);
                    return;
                };
                self.score.count += u64::from(is_note);
                let key = (port, action(&message).map_or(0, |(channel, _)| channel));
                if !self.tracks.contains_key(&key)
                    && action(&message).is_some_and(|(_, action)| action.releases_only())
                {
                    return;
                }
                self.track(key).message(frame, &message);
                self.settle(key);
            }
            Line::Lost { at, port } => {
                let Some(port) = self.port(&port) else {
                    return;
                };
                self.score.lost += 1;
                if let Some(frame) = self.run.and_then(|run| self.timing.frame_at(run, at)) {
                    let tracks = self.tracks.range_mut((port, 0)..=(port, 16));
                    tracks.for_each(|((_, channel), track)| track.release(frame, *channel));
                    self.settle_all();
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
            self.settle_all();
        }
    }

    /// Ends every track with the audio.
    fn finish(&mut self, frames: u64) {
        self.end_run();
        for track in self.tracks.values_mut() {
            track.events.end(frames);
        }
        self.settle_all();
    }

    fn settle_all(&mut self) {
        let keys: Vec<Key> = self.tracks.keys().copied().collect();
        keys.into_iter().for_each(|key| self.settle(key));
    }

    /// Takes the new bytes of a track out of memory.
    fn settle(&mut self, key: Key) {
        let is_kept = self.kept.iter().any(|(kept, _)| *kept == key);
        let Some(track) = self.tracks.get_mut(&key).filter(|_| !is_kept) else {
            return;
        };
        let bytes = &mut track.events.bytes;
        if self.streamed == Some(key) && self.written.is_ok() {
            self.written = self.out.write_all(bytes);
        }
        track.gone += bytes.len() as u64;
        bytes.clear();
    }

    fn track(&mut self, (port, channel): Key) -> &mut Track {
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
                gone: 0,
                held: BTreeMap::new(),
                pedals: BTreeMap::new(),
            }
        })
    }
}

/// Reads the log and writes the file of one instrument. The audio has this
/// rate and this length. The same log always makes the same file.
///
/// The memory has the anchors and a few small tracks, however long the
/// session is. So this reads the log several times: for the anchors, because
/// the frame of a message follows from the one after it, for the lengths,
/// which come before each track in the file, and for the tracks.
pub fn write(
    log: &Path,
    instrument: &Instrument,
    sample_rate: u32,
    frames: u64,
    out: &mut impl Write,
) -> Result<Score, Fault> {
    write_with_space(log, instrument, sample_rate, frames, out, MOST_KEPT_BYTES)
}

fn write_with_space(
    log: &Path,
    instrument: &Instrument,
    sample_rate: u32,
    frames: u64,
    out: &mut impl Write,
    most_kept: u64,
) -> Result<Score, Fault> {
    let mut timing = Timing::new(sample_rate, frames);
    journal::read(log, |line| timing.read(&line)).map_err(Fault::Log)?;
    let pass = |streamed, kept: &[(Key, u64)], out: &mut dyn Write| {
        let mut pass = Pass {
            instrument,
            timing: &timing,
            run: None,
            tracks: BTreeMap::new(),
            score: Score::default(),
            streamed,
            kept,
            out,
            written: Ok(()),
        };
        journal::read(log, |line| pass.read(line)).map_err(Fault::Log)?;
        pass.finish(frames);
        pass.written.map_err(Fault::Output)?;
        Ok((pass.score, pass.tracks))
    };

    let (score, tracks) = pass(None, &[], &mut io::sink())?;
    let lengths: Vec<(Key, u64)> = tracks.iter().map(|(key, t)| (*key, t.gone)).collect();
    let bytes: Vec<u64> = lengths.iter().map(|(_, length)| *length).collect();
    let header = smf::header(&instrument.name, sample_rate, frames, &bytes).ok_or_else(|| {
        Fault::Format(format!(
            "a MIDI file can't have {sample_rate} ticks in each second, or a track of more than 4 GiB"
        ))
    })?;
    out.write_all(&header).map_err(Fault::Output)?;
    let mut left = &lengths[..];
    while let Some(((streamed, length), rest)) = left.split_first() {
        let mut space = most_kept;
        let small = rest.iter().take_while(|(_, length)| {
            let left = space.checked_sub(*length);
            space = left.unwrap_or(0);
            left.is_some()
        });
        let (kept, rest) = rest.split_at(small.count());
        out.write_all(&smf::track_header(*length))
            .map_err(Fault::Output)?;
        let (again, tracks) = pass(Some(*streamed), kept, out)?;
        if again != score || tracks.get(streamed).map(|t| t.gone) != Some(*length) {
            let message = "the log changed while the archive read it";
            return Err(Fault::Log(io::Error::other(message)));
        }
        for (key, length) in kept {
            let bytes = tracks.get(key).map_or(&[][..], |t| &t.events.bytes);
            out.write_all(&smf::track_header(*length))
                .and_then(|()| out.write_all(bytes))
                .map_err(Fault::Output)?;
        }
        left = rest;
    }
    Ok(score)
}

#[cfg(test)]
pub mod tests;
