//! A session as a song. Its layers are the inputs with sound. One that somebody played to a
//! clock has bars: the clock had one tempo all the time, so the bars of the whole session follow
//! from one of them.

use std::sync::Arc;

use recording::{
    Break, Click, Grid, Layer, Recording, SongArchive, SongRecording, Take, TakeRecording,
    TempoChange,
};

use super::OpenedSong;
use super::opened::{EDIT_TIME, empty_song};
use crate::clock::{FASTEST, SLOWEST};
use crate::facts::{Facts, SoundSpan};
use crate::inputs::{rows_of, units_of_session};
use crate::numbers::{even, real, whole};
use crate::pages::Pages;
use crate::session::{one_clock, one_tempo, start_of};

/// How long, in seconds, people can be heard after the clock of a jam stopped, while the click
/// of its song still sounds. The bars and the click of a song go on until its last layer ends,
/// and somebody who plays on without the clock doesn't follow them.
const LONGEST_TAIL: i64 = 60;

/// The click for the tempo of a session. There is none without one, or for a meter that a song
/// can't have.
fn click_of(held: Option<&TempoChange>) -> Option<Click> {
    let tempo = held?.tempo;
    let in_range = (SLOWEST..=FASTEST).contains(&tempo.beats_per_minute);
    let known = matches!((tempo.beats, tempo.unit), (2..=4, 4) | (6, 8));
    (in_range && known).then(|| Click {
        beats_per_minute: tempo.beats_per_minute,
        beats: tempo.beats,
        unit: tempo.unit,
        count_in_bars: 1,
        ..Click::default()
    })
}

/// The entries of a session's clock with their beats where the files have the sound of a
/// Sequencer. The clock's own beat is some milliseconds earlier: the note leaves on it, and the
/// synthesizer and the mixer take time. Everybody in the room played to what they heard.
fn heard_tempo(mut clock: Vec<TempoChange>, delay: i64) -> Vec<TempoChange> {
    for held in &mut clock {
        held.frame += delay;
    }
    clock
}

fn ended_long_before(held: &TempoChange, last: i64, rate: i64) -> bool {
    held.end_frame
        .is_some_and(|end| last - end > LONGEST_TAIL * rate)
}

/// How long before a bar line a sound can begin and still belong to the bar after it, in
/// frames. A synthesizer isn't equally fast for each note, so the first hit can come just
/// before the line, and the song would begin with an empty bar.
fn early(rate: i64) -> i64 {
    rate / 200
}

/// A part of a session's files without a break. `later` is how much later its sound was than
/// its frames say, in frames.
#[derive(Clone, Copy, Debug, PartialEq)]
struct Shift {
    from: i64,
    later: i64,
}

/// The stretches of the files that belong to the entries of a clock, which are where people
/// heard the beats. The first one has no begin.
///
/// The clock went on when the interface lost sound, and the bars of the files moved. The loss
/// was at some place before the beat of the entry, and nobody knows the exact one. The cut is a
/// little before that beat, so the player has faded in when the beat sounds.
fn shifts_of(clock: &[TempoChange], rate: i64) -> Vec<Shift> {
    let first = &clock[0];
    let tempo = first.tempo;
    let mut parts = vec![Shift {
        from: i64::MIN,
        later: 0,
    }];
    parts.extend(clock[1..].iter().map(|held| {
        let beats = (held.bar - first.bar) * tempo.beats + held.beat - first.beat;
        let wanted = first.frame + even(real(beats) * real(rate) * 60.0 / tempo.beats_per_minute);
        Shift {
            from: held.frame - 2 * early(rate),
            later: wanted - held.frame,
        }
    }));
    parts
}

/// How much later the sound at a frame was than the frame says.
fn later_at(parts: &[Shift], frame: i64) -> i64 {
    parts
        .iter()
        .rfind(|part| part.from <= frame)
        .map_or(0, |part| part.later)
}

/// Returns the place of a session's sound in a song that begins at a bar line: where the take
/// begins in the files and in the song, and its breaks. The line is where the frame would be
/// without a break. The sound at the line can be missing, and the files can begin after it. The
/// take then begins after the start of the song.
fn take_from(parts: &[Shift], line: i64, last: i64) -> Take {
    let mut take = Take::default();
    let mut rest = parts;
    for (index, part) in parts.iter().enumerate() {
        // The files can have more sound than time passed. The next part then begins at a place
        // in the song that this one has too, and the next one counts.
        let ends = parts.get(index + 1).map_or(i64::MAX, |next| {
            next.from.min(next.from + next.later - part.later)
        });
        let begin = (line - part.later).max(part.from).max(0);
        if begin < ends {
            (take.from, take.at) = (begin, begin + part.later - line);
            rest = &parts[index + 1..];
            break;
        }
    }
    let heard = rest.iter().filter(|part| part.from < last);
    take.breaks = heard
        .map(|part| Break {
            from: part.from,
            at: part.from + part.later - line,
            ..Break::default()
        })
        .collect();
    take
}

/// The last bar line of a session at or before a frame. The lines go on in both directions, so
/// it can be before the first frame of the files, and before somebody started the clock.
fn bar_before(held: &TempoChange, frame: i64, rate: i64) -> i64 {
    let bar = real(rate) * 60.0 / held.tempo.beats_per_minute * real(held.tempo.beats);
    let line = |number: i64| held.frame + even(real(number) * bar);
    let number = whole((real(frame - held.frame) / bar).floor());
    let next = line(number + 1);
    if next <= frame { next } else { line(number) }
}

impl Pages {
    /// Opens a session as a song that nobody has written. Its layers come when somebody knows
    /// which inputs have sound ([`Facts::sounds`]).
    pub(super) fn open_session(&mut self, f: &Facts, session: &Arc<Recording>) {
        let held = &session.metadata;
        let mut song = empty_song(f, &held.name);
        if session.status.sample_rate > 0 {
            song.spec.sample_rate = session.status.sample_rate;
        }
        song.spec.click = click_of(one_tempo(&session.status, 0).as_ref());
        // Its date is the one of the session.
        let started_at = Some(start_of(session).into());
        song.status.recordings = vec![SongRecording {
            name: held.name.clone(),
            uid: held.uid.clone(),
            started_at,
            ..SongRecording::default()
        }];
        self.open_song(f, Arc::new(song));
        let song = self.opened_mut();
        if song.has_unwritten() {
            // Somebody opened it before, so it has its layers and maybe a take.
            return;
        }
        song.fresh = false;
        song.session = Some(Arc::clone(session));
        song.fill(f);
    }
}

impl OpenedSong {
    /// Makes a layer of each input that has sound. They all begin with the first second with
    /// sound, so they stay together. With a tempo, the song begins with the bar in which that
    /// sound is, and the takes have a break where the session lost sound.
    pub(super) fn fill(&mut self, f: &Facts) {
        let Some(session) = self.session.clone() else {
            return;
        };
        let held = &session.metadata;
        let (Some(sounds), Some(taken)) = (f.sounds.get(&held.uid), &session.status.snapshot)
        else {
            return;
        };
        let least = |of: fn(&SoundSpan) -> i64| sounds.values().map(of).min().unwrap_or(-1);
        let (first, heard) = (least(|span| span.from), least(|span| span.heard));
        let last = sounds
            .values()
            .map(|span| span.to)
            .max()
            .unwrap_or(0)
            .max(0);
        let rate = self.rate();
        let tempo = one_tempo(&session.status, heard.max(0));
        let base = Arc::make_mut(&mut self.base);
        base.spec.click = click_of(tempo.as_ref());
        let mut place = Take {
            from: first.max(0),
            ..Take::default()
        };
        if let (Some(click), Some(tempo)) = (&mut base.spec.click, &tempo)
            && first >= 0
        {
            // The click goes on until the end of the song. Whoever played on without the clock
            // doesn't follow it.
            click.muted = ended_long_before(tempo, last, rate);
            let clock = heard_tempo(one_clock(&session.status, heard), f.sound_delay);
            let parts = shifts_of(&clock, rate);
            place = take_from(
                &parts,
                bar_before(
                    &clock[0],
                    heard + later_at(&parts, heard) + early(rate),
                    rate,
                ),
                last,
            );
            base.spec.grid = Some(Grid {
                beats_per_minute: tempo.tempo.beats_per_minute,
                ..Grid::default()
            });
        }
        let recording = TakeRecording {
            name: held.name.clone(),
            uid: held.uid.clone(),
            ..TakeRecording::default()
        };
        for row in rows_of(&taken.tracks, &units_of_session(taken)) {
            let inputs = row.names();
            if last <= first || !inputs.iter().any(|name| sounds.contains_key(name)) {
                continue;
            }
            let number = base.spec.layers.len() + 1;
            let (layer, take) = (format!("l{number}"), format!("t{number}"));
            self.lit.clone_from(&layer);
            base.spec.layers.push(Layer {
                id: layer.clone(),
                name: row.name,
                take: take.clone(),
                ..Layer::default()
            });
            base.spec.takes.push(Take {
                id: take,
                number: 1,
                layer,
                inputs,
                recording: recording.clone(),
                frames: Some(last - place.from),
                ..place.clone()
            });
        }
        if base.spec.layers.is_empty() {
            self.start_silent();
            return;
        }
        let directory = &session.status.archive.directory;
        let archive = || SongArchive {
            claim_name: f.mounted.clone(),
            directory: directory.clone(),
            ..SongArchive::default()
        };
        base.status.recordings = vec![SongRecording {
            name: held.name.clone(),
            uid: held.uid.clone(),
            started_at: Some(start_of(&session).into()),
            sample_rate: rate,
            frames: last,
            archive: (!directory.is_empty()).then(archive),
            ..SongRecording::default()
        }];
        self.session = None;
        for late in &mut self.waiting {
            // They can be written only from now on.
            late.until = f.now + EDIT_TIME;
        }
    }

    /// Makes a new song of a session in which nothing was heard. A Song without layers would be
    /// a second entry beside the session, so the changes wait for the first take.
    fn start_silent(&mut self) {
        self.base = self.view();
        self.waiting.clear();
        self.session = None;
        (self.fresh, self.silent) = (true, true);
        // The song begins with the first take.
        Arc::make_mut(&mut self.base).status.recordings.clear();
    }
}
