//! What the chord finder knows, without its threads and connections. Every method takes the time.
//!
//! Each input has an ear of its own, and all of them hear all the time. Somebody hears a song from
//! the splitter some seconds after the finder does. So the next chord of that input is one that it
//! has heard already.

use chord_ear::State;
use hearing::blocks::Block;

use super::later::HeardLater;
use super::sound::{InputSound, NewEar, mix};
use super::splitter::{SplitterState, Stage};
use super::state::{self, Line, Moment};
use super::{Nanos, SECOND};

/// How long the song can have played when the splitter says that a song begins.
const SONG_NOTICED: Nanos = SECOND;

/// How long a splitter that doesn't answer counts as one that plays on.
const SILENT_SPLITTER: Nanos = 5 * SECOND;

/// How much sound can be lost in the middle of a song. The ear hears silence in place of it, so
/// that the chords after it have the right times.
const SHORT_LOSS: Nanos = SECOND;

/// An input that the finder hears.
#[derive(Clone, Debug, PartialEq)]
pub struct Input {
    pub name: String,
    /// The channels of the Source, from 1. Together they are one sound.
    pub numbers: Vec<u32>,
    /// People hear it through the splitter.
    pub splits: bool,
}

struct Listened {
    input: Input,
    /// Where a block has its channels.
    places: Vec<usize>,
    sound: InputSound,
}

pub struct Finder {
    inputs: Vec<Listened>,
    /// When people hear an input that goes through the splitter, and when they hear any other one.
    later: HeardLater,
    at_once: HeardLater,
    /// The last thing the splitter said is that people hear the phone itself.
    direct: bool,
    /// It says that a song is on its way and nobody hears it yet.
    starting: bool,
    /// When the splitter went away. `None` while it answers.
    lost_at: Option<Nanos>,
    /// The rate of the present stream, and when its next sample is due.
    stream: Option<(u32, Nanos)>,
    mono: Vec<f32>,
    known: State,
}

/// Returns each channel of the inputs once, from 0.
pub fn channels(inputs: &[Input]) -> Vec<u32> {
    let mut channels: Vec<u32> = Vec::new();
    for number in inputs.iter().flat_map(|input| &input.numbers) {
        if !channels.contains(&(number - 1)) {
            channels.push(number - 1);
        }
    }
    channels
}

impl Finder {
    /// `ear_of` says how an input gets its ears.
    pub fn new(inputs: Vec<Input>, ear_of: impl Fn(&Input) -> NewEar) -> Self {
        let channels = channels(&inputs);
        let place = |number: &u32| channels.iter().position(|each| each + 1 == *number);
        let listened = |input: Input| Listened {
            places: input.numbers.iter().filter_map(place).collect(),
            sound: InputSound::new(ear_of(&input)),
            input,
        };
        Self {
            inputs: inputs.into_iter().map(listened).collect(),
            later: HeardLater::default(),
            at_once: HeardLater::default(),
            direct: false,
            starting: false,
            lost_at: None,
            stream: None,
            mono: Vec::new(),
            known: State::default(),
        }
    }

    /// Begins to listen, for the first reader.
    pub fn begin(&mut self, now: Nanos) {
        self.at_once.take(0, now);
    }

    /// Takes the next sound of all inputs. An error is for the log.
    pub fn hear(&mut self, block: &Block) -> Result<(), String> {
        let at = block.at as Nanos;
        let frames = block.samples.len() / channels_in(&self.inputs).max(1);
        let length = |frames: usize| (frames as f64 / f64::from(block.rate) * 1e9) as Nanos;
        let mut silence = 0;
        match self.stream {
            Some((rate, _)) if rate == block.rate && block.lost.is_none() => {}
            Some((rate, due)) if rate == block.rate && (0..=SHORT_LOSS).contains(&(at - due)) => {
                silence = ((at - due) as f64 / 1e9 * f64::from(rate)).round() as usize;
            }
            _ => {
                for each in &mut self.inputs {
                    each.sound.open(block.rate);
                }
            }
        }
        self.stream = Some((block.rate, at + length(frames)));
        for each in &mut self.inputs {
            let failed = |err: String| format!("hearing {}: {err}", each.input.name);
            if silence > 0 {
                self.mono.clear();
                self.mono.resize(silence, 0.0);
                let began = at - length(silence);
                each.sound.hear(&self.mono, false, began).map_err(failed)?;
            }
            let loud = mix(&block.samples, frames, &each.places, &mut self.mono);
            each.sound.hear(&self.mono, loud, at).map_err(failed)?;
        }
        Ok(())
    }

    /// The Source is gone. What comes later is another song.
    pub fn close(&mut self) {
        self.stream = None;
        for each in &mut self.inputs {
            each.sound.close();
        }
    }

    /// The splitter doesn't answer, or nobody follows it any more.
    pub fn lose(&mut self, now: Nanos) {
        self.lost_at.get_or_insert(now);
    }

    /// Takes what the splitter says about the delay. While the splitter loads its model or can't
    /// work, people still hear the phone itself when they did before.
    pub fn take(&mut self, said: &SplitterState, now: Nanos) {
        (self.lost_at, self.starting) = (None, said.state == Stage::Starting);
        if said.state == Stage::Direct {
            self.direct = true;
            self.delays(false);
            self.later.take(0, now);
        } else if let Some(delay) = said.delay {
            self.direct = false;
            self.delays(true);
            let since = if self.starting && self.later.is_lost() {
                // It has just started itself, or nothing played before.
                now - SONG_NOTICED
            } else {
                Nanos::MIN
            };
            let delay = (delay * SECOND as f64) as Nanos;
            self.later.take_since(since, delay, now);
        } else if !self.direct || said.state.works() {
            self.direct = false;
            self.later.lose(now);
        }
    }

    /// Says whether the splitter has a delay, in which an ear can hear what comes next.
    fn delays(&mut self, late: bool) {
        for each in &mut self.inputs {
            each.sound.late = late && each.input.splits;
        }
    }

    /// Returns the line for now.
    pub fn line(&mut self, now: Moment) -> Line {
        if let Some(lost_at) = self.lost_at
            && !self.direct
            && now.monotonic - lost_at >= SILENT_SPLITTER
        {
            self.later.lose(lost_at + SILENT_SPLITTER);
        }
        let mut inputs = Vec::with_capacity(self.inputs.len());
        for each in &self.inputs {
            let splits = each.input.splits;
            inputs.push(state::of_input(
                &each.input.name,
                &each.sound,
                if splits { &self.later } else { &self.at_once },
                splits && self.starting,
                now,
                &mut self.known,
            ));
        }
        Line {
            time: now.wall,
            inputs,
        }
    }

    #[cfg(test)]
    pub fn sound(&self, input: usize) -> &InputSound {
        &self.inputs[input].sound
    }
}

/// How many channels a block has.
fn channels_in(inputs: &[Listened]) -> usize {
    let places = inputs.iter().flat_map(|each| &each.places);
    places.max().map_or(0, |last| last + 1)
}
