//! The names and places of the chords in a stretch of the recorder's files.

use std::sync::Arc;

use chord_ear::net::{Model, Net};
use chord_ear::{Beat, Ear, Heard, State};

use super::folder::Folder;
use super::track::{Mix, Stretch, TrackError};
use super::{Nanos, QUIET, SECOND, SONG_GAP};

/// How far behind the sound a chord is final. An ear with a net goes back 10 s for the last time,
/// and then it can still join a slip of the ear to the chord before it.
const SETTLED_AFTER: Nanos = 15 * SECOND;

/// How often the ear is asked. A state has the last 32 chords, and one lasts 0.4 s at least.
const TAKEN_EVERY: Nanos = 5 * SECOND;

/// A tempo that people played to. With it, a chord begins on a beat.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Grid {
    /// A frame of the files on which a bar begins. It can be before the stretch.
    pub first: i64,
    /// How many frames a beat has, and how many beats a bar.
    pub length: f64,
    pub meter: u32,
}

impl Grid {
    /// The last beat at a frame or before it, where 0 is the first one.
    fn number(&self, frame: i64) -> i64 {
        ((frame - self.first) as f64 / self.length).floor() as i64
    }

    /// The frame of a beat.
    fn place(&self, number: i64) -> i64 {
        self.first + (number as f64 * self.length).round() as i64
    }

    /// Moves a place that is a tenth of a second or less from a beat to that beat. The ear knows a
    /// place only to a tenth of a second.
    fn on_beat(&self, frame: i64, rate: u32) -> i64 {
        let beat = self.place(((frame - self.first) as f64 / self.length).round() as i64);
        if (frame - beat).abs() <= i64::from(rate / 10) {
            beat
        } else {
            frame
        }
    }
}

/// A chord with its place in the files.
#[derive(Clone, Debug, PartialEq)]
pub struct Placed {
    /// `None` where something sounds whose name isn't sure.
    pub name: Option<&'static str>,
    pub from: i64,
    pub frames: i64,
}

/// Why there are no chords.
#[derive(Debug)]
pub enum Failure {
    Track(TrackError),
    /// The ear can't hear this sample rate.
    Ear(String),
    /// Nobody waits for them any more.
    Stopped,
}

/// Names the chords in the mix of the tracks. The places of the chords count from the start of the
/// files.
///
/// The memory doesn't grow with the length, but for the chords themselves.
pub fn chords(
    folder: &Folder,
    stretch: &Stretch,
    grid: Option<Grid>,
    model: &Arc<Model>,
    goes_on: impl Fn() -> bool,
) -> Result<Vec<Placed>, Failure> {
    let mut mix = Mix::open(folder, stretch).map_err(Failure::Track)?;
    let rate = stretch.rate;
    let mut ear = FileEar::new(rate, stretch.from as i64, grid, model)
        .map_err(|error| Failure::Ear(format!("can't hear chords at {rate} Hz: {error}")))?;
    let mut sound = vec![0.0; (rate / 10).max(1) as usize];
    loop {
        if !goes_on() {
            return Err(Failure::Stopped);
        }
        let count = mix.read(&mut sound).map_err(Failure::Track)?;
        if count == 0 {
            ear.end();
            return Ok(ear.chords);
        }
        ear.hear(&sound[..count]);
    }
}

/// Finds the songs in a file and the chords in each of them. A long silence costs almost no time,
/// because nothing hears it.
struct FileEar {
    rate: u32,
    ear: Ear,
    /// The place in the files up to which it heard, where the song began, and how much silence is
    /// at the end.
    frames: i64,
    began: i64,
    quiet: i64,
    /// There is a song.
    playing: bool,
    grid: Option<Grid>,
    /// The number of the next beat that the ear doesn't know.
    told: i64,
    asked: Nanos,
    state: State,
    chords: Vec<Placed>,
}

impl FileEar {
    /// Returns an ear for a sound whose first sample is at a frame of the files.
    fn new(rate: u32, from: i64, grid: Option<Grid>, model: &Arc<Model>) -> Result<Self, String> {
        Ok(Self {
            rate,
            ear: Ear::with_net(rate, Box::new(Net::new(Arc::clone(model))))?,
            frames: from,
            began: 0,
            quiet: 0,
            playing: false,
            grid,
            told: 0,
            asked: 0,
            state: State::default(),
            chords: Vec::new(),
        })
    }

    fn hear(&mut self, sound: &[f32]) {
        let loud = sound.iter().any(|sample| sample.abs() > QUIET);
        let before = self.frames;
        self.frames += sound.len() as i64;
        self.quiet = if loud {
            0
        } else {
            self.quiet + sound.len() as i64
        };
        if !self.playing {
            if !loud {
                return;
            }
            (self.playing, self.began, self.asked) = (true, before, 0);
            self.ear.restart();
            self.ear.later(true);
            self.told = self.grid.map_or(0, |grid| grid.number(before));
        }
        if let Some(grid) = self.grid {
            self.tell(&grid);
        }
        self.ear.hear(sound);
        let heard = self.ear.heard();
        if heard - self.asked >= SETTLED_AFTER + TAKEN_EVERY {
            self.asked = heard - SETTLED_AFTER;
            self.take(self.asked);
        }
        if self.quiet >= SONG_GAP / SECOND * i64::from(self.rate) {
            self.end();
        }
    }

    /// Tells the ear about the beats up to one beat after the sound.
    fn tell(&mut self, grid: &Grid) {
        while grid.place(self.told) < self.frames + grid.length as i64 {
            let seconds = (grid.place(self.told) - self.began) as f64 / f64::from(self.rate);
            self.ear.beat(Beat {
                at: (seconds * SECOND as f64) as Nanos,
                place: self.told.rem_euclid(i64::from(grid.meter)) as u32,
                meter: grid.meter,
            });
            self.told += 1;
        }
    }

    /// Takes the last chords of a song.
    fn end(&mut self) {
        if !self.playing {
            return;
        }
        self.playing = false;
        self.ear.end();
        let heard = self.ear.heard();
        self.take(heard);
        if let Some(now) = self.state.now.take() {
            self.keep(&Heard { to: heard, ..now });
        }
    }

    /// Keeps the chords that were over at a place of the song.
    fn take(&mut self, place: Nanos) {
        self.ear.at(place, &mut self.state);
        let past = std::mem::take(&mut self.state.past);
        past.iter().for_each(|chord| self.keep(chord));
        self.state.past = past;
    }

    /// Adds a chord that isn't there yet. The ear can still move the end of the last one that it
    /// named, so a newer word about it counts. Two in a row that aren't sure are one.
    fn keep(&mut self, chord: &Heard) {
        let on_beat = |frame| {
            self.grid
                .map_or(frame, |grid| grid.on_beat(frame, self.rate))
        };
        let from = on_beat(self.frame(chord.from)).max(self.began);
        let end = on_beat(self.frame(chord.to).min(self.frames)).min(self.frames);
        let next = Placed {
            name: chord.sure.then(|| chord.chord.name()),
            from,
            frames: end - from,
        };
        if let Some(last) = self.chords.last_mut() {
            if next.from < last.from || next.frames <= 0 {
                return;
            }
            if next.from == last.from {
                *last = next;
                return;
            }
            if next.name.is_none() && last.name.is_none() && next.from <= last.from + last.frames {
                last.frames = last.frames.max(end - last.from);
                return;
            }
            last.frames = last.frames.min(next.from - last.from);
        }
        if next.frames > 0 {
            self.chords.push(next);
        }
    }

    fn frame(&self, place: Nanos) -> i64 {
        let seconds = (place / SECOND) as f64 + (place % SECOND) as f64 / 1e9;
        self.began + (seconds * f64::from(self.rate)).round() as i64
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const GRID: Grid = Grid {
        first: 1000,
        length: 8240.5,
        meter: 4,
    };

    #[test]
    fn a_place_near_a_beat_moves_to_it() {
        for (frame, want) in [
            (1000, 1000),
            (2600, 1000),
            (2601, 2601),
            (9241, 9241),
            (7641, 9241),
            (7640, 7640),
            (-7000, -7241),
        ] {
            assert_eq!(GRID.on_beat(frame, 16000), want, "{frame}");
        }
        assert_eq!((GRID.number(999), GRID.number(1000)), (-1, 0));
    }
}
