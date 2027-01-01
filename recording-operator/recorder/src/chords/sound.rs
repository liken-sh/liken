//! What the chord finder hears of one input, song by song.
//!
//! A song is what sounds between two long silences, whoever plays it. The ear counts the time from
//! the beginning of each song. Here that becomes the time at which the input sent the sound.

use chord_ear::{Ear, State};

use super::{Nanos, QUIET, SECOND, SONG_GAP};

/// How long the smallest offset of a stream counts. The clock of a mixer drifts from the one of
/// the machine, by up to a few milliseconds a minute.
const WINDOW: Nanos = 3 * SECOND;

/// How many songs are kept. With the splitter, somebody still hears the end of one while the next
/// arrives.
const SONGS: usize = 2;

/// What the finder needs of an ear.
pub trait SongEar: Send {
    fn hear(&mut self, sound: &[f32]);
    fn heard(&self) -> Nanos;
    fn at(&self, place: Nanos, state: &mut State);
    /// The places of the last strikes, the oldest first.
    fn strikes(&self) -> Vec<Nanos>;
    fn restart(&mut self);
    fn later(&mut self, on: bool);
    fn end(&mut self);
    /// The song is over, and the ear has the end of it.
    fn is_over(&mut self) {}
}

impl SongEar for Ear {
    fn hear(&mut self, sound: &[f32]) {
        Self::hear(self, sound);
    }

    fn heard(&self) -> Nanos {
        Self::heard(self)
    }

    fn at(&self, place: Nanos, state: &mut State) {
        Self::at(self, place, state);
    }

    fn strikes(&self) -> Vec<Nanos> {
        Self::strikes(self).collect()
    }

    fn restart(&mut self) {
        Self::restart(self);
    }

    fn later(&mut self, on: bool) {
        Self::later(self, on);
    }

    fn end(&mut self) {
        Self::end(self);
    }
}

/// Makes an ear for a sample rate.
pub type NewEar = Box<dyn Fn(u32) -> Result<Box<dyn SongEar>, String> + Send>;

/// When an input had a sample of one stream. PipeWire says it for each block, and some of these
/// readings are late, so the earliest ones count.
#[derive(Clone, Copy, Debug, Default)]
struct Clock {
    /// The smallest offsets of the present window and of the one before.
    now: Option<Nanos>,
    before: Option<Nanos>,
    started: Nanos,
}

impl Clock {
    /// Takes the time of a place in the stream.
    fn hear(&mut self, place: Nanos, at: Nanos) {
        if self.now.is_none() || at - self.started >= WINDOW {
            (self.before, self.now, self.started) = (self.now, None, at);
        }
        let offset = at - place;
        self.now = Some(self.now.map_or(offset, |now| now.min(offset)));
    }

    fn sent(&self, place: Nanos) -> Nanos {
        place + self.now.into_iter().chain(self.before).min().unwrap_or(0)
    }
}

/// A song on an input.
pub struct Song {
    pub ear: Box<dyn SongEar>,
    rate: u32,
    /// The stream that has it, and what that one's clock says. A stream before the present one
    /// keeps its last word.
    stream: u64,
    clock: Clock,
    /// The place of its first sample in the stream.
    begins: Nanos,
    /// Nothing more comes.
    pub over: bool,
}

impl Song {
    /// When the input sent a place of the song.
    pub fn sent(&self, place: Nanos) -> Nanos {
        self.clock.sent(self.begins + place)
    }

    /// Where the song was at a time. The sound of the last moment is still on its way.
    pub fn place(&self, sent: Nanos) -> Nanos {
        (sent - self.sent(0)).max(0).min(self.ear.heard())
    }

    /// Whether all of it was sent before a time.
    pub fn ended_before(&self, sent: Nanos) -> bool {
        self.over && sent >= self.sent(self.ear.heard())
    }

    fn end(&mut self) {
        if !self.over {
            self.over = true;
            self.ear.end();
            self.ear.is_over();
        }
    }
}

/// Takes the sound of one stream after the other, and finds the songs in it.
pub struct InputSound {
    pub new_ear: NewEar,
    /// The newest one is last.
    pub songs: Vec<Song>,
    /// People hear the input some seconds later, after the splitter. Then an ear can use a net.
    pub late: bool,
    stream: u64,
    clock: Clock,
    rate: u32,
    /// How much of the stream came, and how much silence is at its end.
    frames: u64,
    quiet: u64,
}

impl InputSound {
    pub fn new(new_ear: NewEar) -> Self {
        Self {
            new_ear,
            songs: Vec::new(),
            late: false,
            stream: 0,
            clock: Clock::default(),
            rate: 0,
            frames: 0,
            quiet: 0,
        }
    }

    /// Begins a stream. Nobody knows how much of the sound is missing before it, so a song that
    /// still plays is another one for the ear.
    pub fn open(&mut self, rate: u32) {
        self.close();
        self.stream += 1;
        (self.clock, self.rate) = (Clock::default(), rate);
        (self.frames, self.quiet) = (0, 0);
    }

    pub fn close(&mut self) {
        if let Some(last) = self.songs.last_mut() {
            last.end();
        }
    }

    pub fn length(&self, frames: u64) -> Nanos {
        (frames as f64 / f64::from(self.rate) * SECOND as f64) as Nanos
    }

    /// Takes the next samples, and when the first of them was there.
    pub fn hear(&mut self, sound: &[f32], loud: bool, at: Nanos) -> Result<(), String> {
        let begins = self.length(self.frames);
        self.clock.hear(begins, at);
        for song in &mut self.songs {
            if song.stream == self.stream {
                song.clock = self.clock;
            }
        }
        self.frames += sound.len() as u64;
        self.quiet = if loud {
            0
        } else {
            self.quiet + sound.len() as u64
        };
        if self.songs.last().is_none_or(|last| last.over) {
            if !loud {
                return Ok(());
            }
            self.begin(begins)?;
        }
        let gap_is_long = self.length(self.quiet) >= SONG_GAP;
        if let Some(song) = self.songs.last_mut() {
            song.ear.later(self.late);
            song.ear.hear(sound);
            if gap_is_long {
                song.end();
            }
        }
        Ok(())
    }

    /// Takes the ear of the oldest song, so that a song costs no memory.
    fn begin(&mut self, begins: Nanos) -> Result<(), String> {
        let mut ear = None;
        if self.songs.len() == SONGS {
            let oldest = self.songs.remove(0);
            if oldest.rate == self.rate {
                ear = Some(oldest.ear);
            }
        }
        let ear = match ear {
            Some(mut ear) => {
                ear.restart();
                ear
            }
            None => (self.new_ear)(self.rate)?,
        };
        self.songs.push(Song {
            ear,
            rate: self.rate,
            stream: self.stream,
            clock: self.clock,
            begins,
            over: false,
        });
        Ok(())
    }

    /// Returns the song that sounded at a time, or `None` in a silence.
    pub fn at(&self, sent: Nanos) -> Option<&Song> {
        let began = |song: &&Song| song.sent(0) <= sent;
        let song = self.songs.iter().rev().find(began)?;
        (!song.ended_before(sent)).then_some(song)
    }
}

/// Makes one channel of several, and returns whether it has sound. `samples` has one channel after
/// the other, and `places` are the ones of the input.
pub fn mix(samples: &[f32], frames: usize, places: &[usize], mono: &mut Vec<f32>) -> bool {
    mono.clear();
    mono.resize(frames, 0.0);
    let scale = 1.0 / places.len() as f32;
    let mut loud = false;
    for place in places {
        let channel = &samples[place * frames..][..frames];
        for (sum, sample) in mono.iter_mut().zip(channel) {
            loud |= sample.abs() > QUIET;
            *sum += sample * scale;
        }
    }
    loud
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::chords::MILLISECOND;

    /// When a mixer's clock is off after a loss that nobody saw, all that follows comes later than
    /// its place in the stream says.
    #[test]
    fn the_clock_of_a_stream_after_lost_sound() {
        let mut clock = Clock::default();
        let mut last = 0;
        for arrival in (0..120 * SECOND).step_by(50 * MILLISECOND as usize) {
            let lost = if arrival > 25 * SECOND { 2 * SECOND } else { 0 };
            clock.hear(arrival - lost, arrival);
            if clock.sent(arrival - lost) != arrival {
                last = arrival;
            }
        }
        assert!(last > 0 && last <= 32 * SECOND, "wrong until {last}");
    }

    #[test]
    fn a_late_reading_moves_no_sound() {
        let mut clock = Clock::default();
        clock.hear(0, 7 * SECOND);
        clock.hear(SECOND, 8 * SECOND + 20 * MILLISECOND);
        assert_eq!(clock.sent(SECOND), 8 * SECOND);
    }

    #[test]
    fn the_channels_of_an_input_are_one_sound() {
        let samples = [0.5, 0.0, 0.0001, 0.0001, 0.25, -0.25];
        let mut mono = Vec::new();
        assert!(mix(&samples, 2, &[0, 2], &mut mono));
        assert_eq!(mono, [0.375, -0.125]);
        assert!(!mix(&samples, 2, &[1], &mut mono));
        assert_eq!(mono, [0.0001, 0.0001]);
    }
}
