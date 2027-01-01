//! Hears the inputs while somebody reads the state, which `control` does all the time, and for a
//! while after that, so that a `control` that restarts finds the song as it was.

use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};
use std::{io, mem};

use chord_ear::net::Model;
use hearing::capture::Link;
use hearing::listener::Listener;
use hearing::ring::Waker;
use rustix::time::{ClockId, clock_gettime};

use super::finder::{Finder, Input};
use super::splitter::{self, News, SplitterState, Stop};
use super::state::{ChordsOfInput, Line, Moment};
use super::take::{NoAnswer, Question, TakeAnswer};
use super::{Nanos, SECOND, model};
use crate::bug;
use crate::fault::LastFault;

/// How long the finder goes on listening without a reader.
const PATIENCE: Duration = Duration::from_secs(30);

/// The longest time between two lines.
const LONGEST: Duration = Duration::from_secs(1);

/// How long to wait before the client of PipeWire starts again.
const RETRY: Duration = Duration::from_secs(1);

/// A block of sound that takes longer never ends.
const STUCK: Duration = Duration::from_secs(10);

/// Opens the sound.
pub type Open = Arc<dyn Fn() -> io::Result<Listener> + Send + Sync>;

#[derive(Clone)]
pub struct Chords(Arc<Shared>);

struct Shared {
    inputs: Vec<Input>,
    open: Open,
    /// The net that finds the names, and what `GET /model` says about it.
    model: Arc<Model>,
    model_line: model::Line,
    outbox: Option<PathBuf>,
    state: Mutex<State>,
    changed: Condvar,
    /// Somebody has it while the chords of a take are being found.
    taking: Mutex<()>,
}

/// What the threads share. Nobody has its lock for long. The thread of the sound has the [`Finder`]
/// to itself, because its arithmetic can take most of the time on a slow machine.
struct State {
    /// The last line, and how many there were, so that a reader can tell whether it has that one.
    said: Line,
    news: u64,
    readers: usize,
    /// When the finder stops to listen, after its last reader.
    rests_at: Option<Instant>,
    sound: Option<Sound>,
    /// Counts the sounds. A thread whose sound isn't the newest one ends.
    sounds: u64,
    /// Since when that thread works on a block.
    works_since: Option<Instant>,
    splitter: Option<(SocketAddr, Stop)>,
    /// What came from the splitter since that thread looked, and when.
    told: Vec<(Nanos, Told)>,
    closed: bool,
}

enum Told {
    Said(SplitterState),
    Lost,
}

struct Sound {
    waker: Option<Waker>,
    thread: JoinHandle<()>,
}

fn now() -> Moment {
    let read = |clock| {
        let now = clock_gettime(clock);
        now.tv_sec * SECOND + now.tv_nsec
    };
    Moment {
        monotonic: read(ClockId::Monotonic),
        wall: read(ClockId::Realtime),
    }
}

fn silent(name: String) -> ChordsOfInput {
    ChordsOfInput {
        name,
        ..ChordsOfInput::default()
    }
}

impl State {
    /// Takes the sound away from its thread, which ends as soon as it looks.
    fn stop(&mut self) -> Option<Sound> {
        self.sounds += 1;
        if let Some((_, stop)) = self.splitter.take() {
            stop.stop();
        }
        (self.rests_at, self.works_since) = (None, None);
        self.told.clear();
        for input in &mut self.said.inputs {
            *input = silent(mem::take(&mut input.name));
        }
        self.sound.take()
    }

    /// Has the thread of the sound look at something.
    fn wake(&self) {
        if let Some(waker) = self.sound.as_ref().and_then(|sound| sound.waker.as_ref()) {
            waker.wake();
        }
    }

    fn tell(&mut self, told: Told) {
        self.told.push((now().monotonic, told));
        self.wake();
    }
}

impl Chords {
    pub fn new(
        inputs: Vec<Input>,
        directory: Option<&Path>,
        outbox: Option<PathBuf>,
        open: Open,
    ) -> Self {
        let (model, failure) = model::load(directory);
        if let Some(failure) = &failure {
            eprintln!("chords: can't use the model, so it takes its own: {failure}");
        }
        eprintln!("chords: uses the model {}", model.name);
        let names = inputs.iter().map(|input| input.name.clone());
        let said = Line {
            time: 0,
            inputs: names.map(silent).collect(),
        };
        Self(Arc::new(Shared {
            inputs,
            open,
            model_line: model::Line {
                name: model.name.clone(),
                failure,
            },
            outbox,
            state: Mutex::new(State {
                said,
                news: 0,
                readers: 0,
                rests_at: None,
                sound: None,
                sounds: 0,
                works_since: None,
                splitter: None,
                told: Vec::new(),
                closed: false,
            }),
            model,
            changed: Condvar::new(),
            taking: Mutex::new(()),
        }))
    }

    fn state(&self) -> MutexGuard<'_, State> {
        self.0.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn is_healthy(&self) -> bool {
        let works_since = self.state().works_since;
        works_since.is_none_or(|since| since.elapsed() < STUCK)
    }

    /// Counts a reader. The first one starts the sound. The newest reader that names a splitter
    /// knows best where it is. One that names none can be a person with curl beside `control`.
    pub fn join(&self, splitter: Option<SocketAddr>) -> Reader {
        let mut state = self.state();
        state.readers += 1;
        state.rests_at = None;
        if state.sound.is_none() && !state.closed {
            state.sounds += 1;
            state.sound = Some(self.start(state.sounds));
        }
        if let Some(address) = splitter.filter(|_| !state.closed) {
            self.follow_splitter(&mut state, address);
        }
        Reader {
            chords: self.clone(),
            seen: None,
        }
    }

    /// Ends the sound, and the stream of each reader.
    pub fn close(&self) {
        let mut state = self.state();
        state.closed = true;
        let sound = state.stop();
        drop(state);
        self.0.changed.notify_all();
        if let Some(sound) = sound {
            if let Some(waker) = &sound.waker {
                waker.wake();
            }
            let _ = sound.thread.join();
        }
    }

    fn start(&self, number: u64) -> Sound {
        let chords = self.clone();
        Sound {
            waker: None,
            thread: thread::spawn(move || {
                chords.hear(number);
            }),
        }
    }

    /// Hears the sound until it isn't the newest one, and then returns `None`.
    fn hear(&self, number: u64) -> Option<()> {
        let shared = &self.0;
        let ears = |input: &Input| model::ears(input, &shared.model);
        let mut finder = Finder::new(shared.inputs.clone(), ears);
        finder.begin(now().monotonic);
        let mut last = LastFault::default();
        loop {
            let error = match (shared.open)() {
                Ok(listener) => return self.listen(listener, &mut finder, number),
                Err(error) => error.to_string(),
            };
            if last.is_news(&error) {
                eprintln!(
                    "chords: starting the PipeWire client, which is tried again every second: {error}"
                );
            }
            let is_newest = |state: &mut State| state.sounds == number;
            let waited = shared
                .changed
                .wait_timeout_while(self.state(), RETRY, is_newest);
            drop(waited.unwrap_or_else(PoisonError::into_inner));
            self.look(&mut finder, number, |_| {})?;
        }
    }

    fn listen(&self, mut listener: Listener, finder: &mut Finder, number: u64) -> Option<()> {
        match &mut *self.state() {
            state if state.sounds != number => return None,
            state => state.sound.as_mut()?.waker = Some(listener.waker()),
        }
        let mut last = LastFault::default();
        let mut limit = self.look(finder, number, |_| {})?;
        loop {
            let block = listener.next(limit);
            let link = listener.link();
            limit = self.look(finder, number, |finder| match &block {
                Some(block) => {
                    // Only a rate that no interface has can do this.
                    if let Err(error) = finder.hear(block)
                        && last.is_news(&error)
                    {
                        eprintln!("chords: {error}");
                    }
                }
                None if link != Link::Linked => finder.close(),
                None => {}
            })?;
        }
    }

    /// Tells the finder what came, and the readers what it knows then. Returns when to look again,
    /// or `None` when the sound isn't the newest one any more.
    fn look(
        &self,
        finder: &mut Finder,
        number: u64,
        act: impl FnOnce(&mut Finder),
    ) -> Option<Duration> {
        let mut state = self.state();
        if state.sounds != number {
            return None;
        }
        if state.rests_at.is_some_and(|at| at <= Instant::now()) {
            state.stop();
            return None;
        }
        state.works_since = Some(Instant::now());
        let told = mem::take(&mut state.told);
        drop(state);

        for (at, told) in told {
            match told {
                Told::Said(said) => finder.take(&said, at),
                Told::Lost => finder.lose(at),
            }
        }
        act(finder);
        let line = finder.line(now());

        let mut state = self.state();
        if state.sounds != number {
            return None;
        }
        state.works_since = None;
        let mut pairs = line.inputs.iter().zip(&state.said.inputs);
        let is_news = pairs.any(|(input, before)| input.is_news(before));
        state.said = line;
        state.news += u64::from(is_news);
        // The next chord can become the one of now without any sound.
        let rests_at = state.rests_at;
        drop(state);
        if is_news {
            self.0.changed.notify_all();
        }
        let left = rests_at.map(|at| at.saturating_duration_since(Instant::now()));
        Some(left.map_or(LONGEST, |left| left.min(LONGEST)))
    }

    fn follow_splitter(&self, state: &mut State, address: SocketAddr) {
        match &state.splitter {
            Some((before, _)) if *before == address => return,
            Some((_, stop)) => {
                stop.stop();
                state.tell(Told::Lost);
            }
            None => {}
        }
        let (chords, stop) = (self.clone(), Stop::default());
        state.splitter = Some((address, stop.clone()));
        thread::spawn(move || {
            let mut is_silent = false;
            splitter::follow(address, &stop, |news| {
                chords.told(&stop, &news, &mut is_silent)
            });
        });
    }

    /// Takes what a splitter said, or that it's gone. A NetworkPolicy can keep the finder from it,
    /// and only the log says so.
    fn told(&self, stop: &Stop, news: &News, is_silent: &mut bool) {
        let mut state = self.state();
        let address = match &state.splitter {
            Some((address, _)) if !stop.is_stopped() => *address,
            _ => return,
        };
        state.tell(match news {
            News::Said(said) => Told::Said(said.clone()),
            News::Ended(_) => Told::Lost,
        });
        drop(state);
        match news {
            News::Said(_) if *is_silent => {
                eprintln!("chords: the splitter at {address} answers again");
            }
            News::Ended(error) if !*is_silent => eprintln!(
                "chords: the splitter at {address} doesn't answer, so nobody knows when a chord is heard: {error}"
            ),
            _ => {}
        }
        *is_silent = matches!(news, News::Ended(_));
    }

    /// Returns what `GET /model` says, once a second.
    pub fn model(&self) -> ModelReader {
        ModelReader {
            chords: self.clone(),
            has_one: false,
        }
    }

    /// Answers a question about a take. One runs at a time, because the names that are on the
    /// screen now come first. `goes_on` says whether somebody still waits for the answer. A bug here
    /// must not end those names, nor come back with each time that `control` asks.
    pub fn of_take(
        &self,
        question: &Question,
        goes_on: impl Fn() -> bool,
    ) -> Result<TakeAnswer, NoAnswer> {
        let Some(outbox) = &self.0.outbox else {
            return Err(NoAnswer::no_outbox());
        };
        let _turn = self.0.taking.lock().unwrap_or_else(PoisonError::into_inner);
        bug::alone(|| question.answer(outbox, &self.0.model, goes_on))
            .unwrap_or_else(|| Err(NoAnswer::bug()))
    }
}

/// Reads the state. The sound ends some time after the last reader.
pub struct Reader {
    chords: Chords,
    seen: Option<u64>,
}

impl Iterator for Reader {
    type Item = Line;

    /// Waits for news, or for [`LONGEST`]. The first line comes at once, and `None` means that the
    /// program ends.
    fn next(&mut self) -> Option<Line> {
        let shared = &self.chords.0;
        let has_none = |state: &mut State| !state.closed && self.seen == Some(state.news);
        let (state, _) = shared
            .changed
            .wait_timeout_while(self.chords.state(), LONGEST, has_none)
            .unwrap_or_else(PoisonError::into_inner);
        if state.closed {
            return None;
        }
        self.seen = Some(state.news);
        Some(Line {
            time: now().wall,
            ..state.said.clone()
        })
    }
}

impl Drop for Reader {
    fn drop(&mut self) {
        let mut state = self.chords.state();
        state.readers -= 1;
        if state.readers > 0 {
            return;
        }
        state.rests_at = Some(Instant::now() + PATIENCE);
        // The thread waits for a block, and has to know until when.
        state.wake();
    }
}

/// Reads what the program says about its model.
pub struct ModelReader {
    chords: Chords,
    has_one: bool,
}

impl Iterator for ModelReader {
    type Item = model::Line;

    fn next(&mut self) -> Option<model::Line> {
        let shared = &self.chords.0;
        let state = self.chords.state();
        let is_open = |state: &mut State| !state.closed;
        let limit = if self.has_one {
            LONGEST
        } else {
            Duration::ZERO
        };
        let (state, _) = shared
            .changed
            .wait_timeout_while(state, limit, is_open)
            .unwrap_or_else(PoisonError::into_inner);
        self.has_one = true;
        (!state.closed).then(|| shared.model_line.clone())
    }
}

#[cfg(test)]
impl Chords {
    pub fn hears(&self) -> bool {
        self.state().sound.is_some()
    }

    /// The time without a reader is over.
    pub fn rest_soon(&self) {
        let mut state = self.state();
        state.rests_at = Some(Instant::now());
        state.wake();
    }
}
