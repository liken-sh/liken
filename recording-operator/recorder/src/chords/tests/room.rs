//! A phone, a guitar, a splitter, and the finder that hears them.

use std::sync::{Arc, Mutex};

use chord_ear::{Chord, Heard, State, Third};
use hearing::blocks::Block;

use crate::chords::finder::{Finder, Input};
use crate::chords::sound::SongEar;
use crate::chords::splitter::{SplitterState, Stage};
use crate::chords::state::{ChordsOfInput, Line, Moment};
use crate::chords::{MILLISECOND, Nanos, SECOND};

pub const RATE: u32 = 8000;
pub const BLOCK: Nanos = 50 * MILLISECOND;
pub const SPLIT: f64 = 6.5;

pub const C: i32 = 0;
pub const D: i32 = 2;
pub const F: i32 = 5;
pub const G: i32 = 7;
pub const A: i32 = 9;
pub const NOTHING: i32 = -1;

/// The wall clock of the tests, at the start.
const WALL: Nanos = 1_798_671_600 * SECOND;

/// What the ears of a room were told.
#[derive(Default)]
pub struct Told {
    pub ears: usize,
    pub later: Vec<bool>,
    pub ended: usize,
}

/// Hears a chord in the height of a constant sound. So the tests here are about times.
pub struct PlainEar {
    rate: u32,
    frames: u64,
    /// The chord of each stretch, and `None` for a silence.
    stretches: Vec<(Option<i32>, Nanos)>,
    /// The chord that it predicts a second after what it heard.
    expects: Option<Chord>,
    told: Arc<Mutex<Told>>,
}

impl SongEar for PlainEar {
    fn hear(&mut self, sound: &[f32]) {
        for sample in sound {
            let root = (sample * 100.0).round() as i32 - 1;
            let root = (root >= 0).then_some(root);
            if self.stretches.last().is_none_or(|last| last.0 != root) {
                self.stretches.push((root, self.heard()));
            }
            self.frames += 1;
        }
    }

    fn heard(&self) -> Nanos {
        (self.frames as f64 / f64::from(self.rate) * 1e9) as Nanos
    }

    fn at(&self, place: Nanos, state: &mut State) {
        *state = State::default();
        for (index, (root, from)) in self.stretches.iter().enumerate() {
            let Some(root) = root else { continue };
            let to = self.stretches.get(index + 1).map_or(0, |next| next.1);
            let heard = Heard {
                chord: major(*root),
                from: *from,
                to,
                sure: true,
            };
            if *from > place {
                state.next.get_or_insert(heard);
            } else if to == 0 || to > place {
                state.now = Some(heard);
            } else {
                state.past.push(heard);
            }
        }
        if let Some(chord) = self.expects.filter(|_| state.next.is_none()) {
            state.next = Some(Heard {
                chord,
                from: self.heard() + SECOND,
                to: 0,
                sure: false,
            });
        }
    }

    /// Somebody strikes each chord once.
    fn strikes(&self) -> Vec<Nanos> {
        let chords = self.stretches.iter().filter(|(root, _)| root.is_some());
        chords.map(|(_, from)| *from).collect()
    }

    fn restart(&mut self) {
        self.frames = 0;
        self.stretches.clear();
    }

    fn later(&mut self, on: bool) {
        let mut told = self.told.lock().unwrap();
        if told.later.last() != Some(&on) {
            told.later.push(on);
        }
    }

    fn end(&mut self) {
        self.told.lock().unwrap().ended += 1;
    }
}

fn major(root: i32) -> Chord {
    Chord {
        root: root as u8,
        third: Third::Major,
    }
}

pub fn minor(root: i32) -> Chord {
    Chord {
        third: Third::Minor,
        ..major(root)
    }
}

/// The sound of a chord.
pub fn sample(root: i32) -> f32 {
    (root + 1) as f32 / 100.0
}

pub struct Room {
    pub finder: Finder,
    pub now: Nanos,
    /// The chords of the phone and of the guitar, each from a time on.
    song: Vec<(Nanos, i32)>,
    guitar: Vec<(Nanos, i32)>,
    /// What the splitter repeats each second, or nothing when it's gone.
    splitter: Option<SplitterState>,
    /// The Source is away.
    pub away: bool,
    lost: bool,
    pub told: Arc<Mutex<Told>>,
    guitars: Arc<Mutex<Told>>,
    pub line: Line,
    /// How many lines differ from the one before.
    pub news: usize,
}

impl Room {
    pub fn new(expects: Option<Chord>) -> Self {
        let input = |name: &str, numbers: &[u32], splits| Input {
            name: name.into(),
            numbers: numbers.into(),
            splits,
        };
        let inputs = vec![
            input("phone", &[11, 12], true),
            input("guitar", &[9], false),
        ];
        let (told, guitars) = (
            Arc::new(Mutex::new(Told::default())),
            Arc::new(Mutex::new(Told::default())),
        );
        let ear_of = |input: &Input| {
            let told = Arc::clone(if input.splits { &told } else { &guitars });
            let new_ear = move |rate| {
                told.lock().unwrap().ears += 1;
                Ok(Box::new(PlainEar {
                    rate,
                    frames: 0,
                    stretches: Vec::new(),
                    expects,
                    told: Arc::clone(&told),
                }) as Box<dyn SongEar>)
            };
            Box::new(new_ear) as crate::chords::sound::NewEar
        };
        let mut finder = Finder::new(inputs, ear_of);
        let now = 1000 * SECOND;
        finder.begin(now);
        Self {
            finder,
            now,
            song: Vec::new(),
            guitar: Vec::new(),
            splitter: None,
            away: false,
            lost: false,
            told,
            guitars,
            line: Line::default(),
            news: 0,
        }
    }

    /// Lets the phone play from now on, with two seconds for each chord. The last one goes on.
    pub fn plays(&mut self, roots: &[i32]) {
        self.song = self.parts(roots);
    }

    /// The same for a guitar, which people hear at once.
    pub fn strums(&mut self, roots: &[i32]) {
        self.guitar = self.parts(roots);
    }

    fn parts(&self, roots: &[i32]) -> Vec<(Nanos, i32)> {
        let from = |(index, root): (usize, &i32)| (self.now + index as Nanos * 2 * SECOND, *root);
        roots.iter().enumerate().map(from).collect()
    }

    pub fn splitter_says(&mut self, state: Stage, delay: Option<f64>) {
        self.splitter_sends(SplitterState { state, delay });
    }

    pub fn splitter_sends(&mut self, said: SplitterState) {
        self.finder.take(&said, self.now);
        self.splitter = Some(said);
    }

    pub fn splitter_is_gone(&mut self) {
        self.splitter = None;
        self.finder.lose(self.now);
    }

    fn moment(&self) -> Moment {
        Moment {
            monotonic: self.now,
            wall: WALL + self.now,
        }
    }

    /// The sound of the next moment arrives.
    fn pass(&mut self) {
        let block = self.block();
        self.now += BLOCK;
        self.lost = false;
        if !self.away {
            self.finder.hear(&block).unwrap();
        }
        if self.now % SECOND == 0
            && let Some(said) = &self.splitter
        {
            self.finder.take(said, self.now);
        }
        let line = self.finder.line(self.moment());
        let mut pairs = line.inputs.iter().zip(&self.line.inputs);
        let is_news = self.line.inputs.is_empty() || pairs.any(|(now, before)| now.is_news(before));
        self.news += usize::from(is_news);
        self.line = line;
    }

    /// The guitar, and both sides of the phone.
    fn block(&self) -> Block {
        let frames = (BLOCK * Nanos::from(RATE) / SECOND) as usize;
        let playing = |parts: &[(Nanos, i32)]| {
            let last = parts.iter().rev().find(|part| part.0 <= self.now);
            vec![sample(last.map_or(NOTHING, |part| part.1)); frames]
        };
        let phone = playing(&self.song);
        Block {
            rate: RATE,
            samples: [&phone[..], &phone, &playing(&self.guitar)].concat(),
            at: self.now as u64,
            lost: self.lost.then_some(0),
        }
    }

    /// The sound of the next moment is lost.
    pub fn skip(&mut self, time: Nanos) {
        self.now += time;
        self.lost = true;
    }

    pub fn wait(&mut self, seconds: f64) {
        for _ in 0..(seconds * 20.0).round() as usize {
            self.pass();
        }
    }

    pub fn of(&self, name: &str) -> &ChordsOfInput {
        let mut inputs = self.line.inputs.iter();
        inputs.find(|input| input.name == name).unwrap()
    }

    /// Writes the line of an input as people read it: the past, the chord that sounds in brackets
    /// with how long it has, and the next one with the time until then, in seconds.
    pub fn says(&self, name: &str) -> String {
        let input = self.of(name);
        let seconds = |nanos: i64| {
            let tenths = (nanos as f64 / 1e8).round() / 10.0;
            format!("{:.1}", tenths + 0.0)
        };
        let mut words: Vec<String> = input.heard.iter().map(|past| past.name.clone()).collect();
        if let Some(now) = &input.now {
            words.push(format!(
                "[{} {}]",
                now.name,
                seconds(self.line.time - now.from)
            ));
        }
        if let Some(next) = &input.next {
            words.push(format!(
                "{} in {}",
                next.name,
                seconds(next.at - self.line.time)
            ));
        }
        words.join(" ")
    }

    /// How long ago somebody heard each strike of an input, in seconds.
    pub fn strikes(&self, name: &str) -> Vec<f64> {
        let ago = |at: &i64| (self.line.time - at) as f64 / 1e9;
        self.of(name).strikes.iter().map(ago).collect()
    }

    /// The ears of the guitar can use a net.
    pub fn guitar_is_late(&self) -> bool {
        self.guitars.lock().unwrap().later.contains(&true)
    }
}
