//! What the conductor does: it starts the clock, sends each tick at its frame,
//! and stops.
//!
//! The desk has no thread and no clock of its own. [`Desk::turn`] does what is
//! due, and says how long nothing else will be.

use std::io;
use std::sync::Arc;
use std::time::Duration;

use playback::client::{Reading, Trouble};

use crate::conductor::bars::{Bars, Place};
use crate::conductor::board::Board;
use crate::conductor::cable::Cable;
use crate::conductor::chords::Loop;
use crate::conductor::contract::{
    Bar, Change, Command, Entry, Listening, Phase, Reason, RunEnd, State, Tempo,
};
use crate::conductor::inbox::Inbox;
use crate::conductor::message::{START, TICK, bar_marker, loop_bar, time_signature};
use crate::conductor::prompter::Prompter;
use crate::conductor::sink::{Clock, Heard, measure};

/// How long a start waits for the Sink. Nobody expects a clock that starts
/// later than that. PipeWire's client says after 5 seconds what is missing, and
/// this is longer, so that the message has it.
const PATIENCE: Duration = Duration::from_secs(6);

/// How long the Sink's clock can say nothing. Until then the ticks go on by
/// time.
const SILENCE: Duration = Duration::from_millis(500);

/// How late a tick can be before the clock ends. After half a second without a
/// tick, the followers take the clock for gone. Until then the late ticks go out
/// at once, because the followers count them.
const LATEST: Duration = Duration::from_millis(500);

/// The time between the first Bar Marker and the first tick, in nanoseconds.
const LEAD: f64 = 20e6;

/// How long a count-in without an end goes on, in nanoseconds.
const LONGEST_COUNT_IN: u64 = 3_600_000_000_000;

/// How soon the desk publishes a state again that it couldn't. A reader has the
/// lock only for a moment, but nothing says when it gives it back.
const AGAIN: Duration = Duration::from_millis(10);

/// The most changes that the state lists.
const MOST_CHANGES: usize = 1_000;

/// Opens the MIDI device.
pub type Open = Box<dyn Fn() -> io::Result<Box<dyn Cable>> + Send>;

/// Opens the stream to the Sink, or closes it.
pub type Stream = Box<dyn Fn(bool) + Send>;

/// What the desk works with.
pub struct Room {
    pub commands: Inbox,
    pub readings: rtrb::Consumer<Reading>,
    pub open: Open,
    pub stream: Stream,
    pub trouble: Trouble,
    pub board: Board,
    /// The name of the Sink's node, for the messages.
    pub sink: String,
}

/// Why the clock ends without somebody who stops it.
type End = (Reason, String);

/// A start whose stream opens.
struct Starting {
    since: u64,
    clock: Option<Clock>,
    tempo: Tempo,
    listen: bool,
    /// The first beat of the bar 1, when somebody said it already.
    enter: Option<u32>,
    cable: Box<dyn Cable>,
}

/// The clock while it sends ticks.
struct Running {
    clock: Clock,
    /// `CLOCK_MONOTONIC` of the last reading.
    heard: u64,
    /// `CLOCK_MONOTONIC` of the first Bar Marker.
    began: u64,
    /// The Sink's clock after a break, while it's measured. `clock` counts on
    /// until then, so the ticks stay in time.
    coming: Option<Clock>,
    bars: Bars,
    prompter: Prompter,
    is_stopping: bool,
    cable: Box<dyn Cable>,
    late: Lateness,
}

impl Running {
    /// Goes over to the clock that began after a break, at the next beat after it
    /// is measured. That tick keeps its time.
    fn take_new_clock(&mut self) -> bool {
        let Some(coming) = self.coming.filter(Clock::is_settled) else {
            return false;
        };
        if !self.bars.begins_beat() {
            return false;
        }
        let time = self.clock.time(self.bars.next());
        self.bars.move_to(coming.rate, coming.frame(time));
        (self.clock, self.coming) = (coming, None);
        // The tick of this beat goes out after this. eprintln! would wait for a
        // thread that prints.
        let line = b"conductor: the clock of the Sink began anew, and the ticks follow it\n";
        let _ = rustix::io::write(io::stderr(), line);
        true
    }
}

enum Now {
    Stopped,
    Starting(Starting),
    Running(Box<Running>),
}

pub struct Desk {
    room: Room,
    now: Now,
    /// The chords, also for the next run.
    chords: Loop,
    state: State,
    /// The newest state, until it's published.
    unpublished: Option<Arc<State>>,
    /// The bars and the changes that went out in this turn.
    news: Vec<News>,
}

struct News {
    place: Place,
    nanoseconds: u64,
    sample_rate: u32,
    is_new_clock: bool,
}

/// How late the ticks were, in nanoseconds.
#[derive(Default)]
struct Lateness {
    ticks: u32,
    sum: u64,
    most: u64,
}

impl Lateness {
    fn add(&mut self, late: u64) {
        self.ticks += 1;
        self.sum += late;
        self.most = self.most.max(late);
    }

    fn describe(&self) -> String {
        let mean = self.sum as f64 / f64::from(self.ticks.max(1));
        format!(
            "{} ticks went out {:.2} ms after their time in the mean, and {:.2} ms at most",
            self.ticks,
            mean / 1e6,
            self.most as f64 / 1e6
        )
    }
}

impl Desk {
    pub fn new(room: Room) -> Self {
        room.board.publish(Arc::default());
        Self {
            room,
            now: Now::Stopped,
            chords: Loop::default(),
            state: State::default(),
            unpublished: None,
            news: Vec::new(),
        }
    }

    /// Does what is due at `now`, which is `CLOCK_MONOTONIC` in nanoseconds, and
    /// returns how long the next thing takes. A bell ends that wait early.
    ///
    /// The thread of this can have realtime priority, and the others don't. So
    /// while the clock runs, this waits for no lock of the other threads.
    pub fn turn(&mut self, now: u64) -> Duration {
        let rest = self.work(now);
        match self.pass_on() {
            true => rest,
            false => rest.min(AGAIN),
        }
    }

    fn work(&mut self, now: u64) -> Duration {
        while let Some(command) = self.room.commands.take() {
            self.obey(command, now);
        }
        let ended = match &mut self.now {
            Now::Stopped => {
                while self.room.readings.pop().is_ok() {}
                return Duration::MAX;
            }
            Now::Starting(_) => self.settle(now),
            Now::Running(_) => self.tick(now),
        };
        self.report();
        match ended {
            Ok(rest) => rest,
            Err(end) => {
                self.end(end, now);
                Duration::ZERO
            }
        }
    }

    /// Ends the clock at once, because the program ends.
    pub fn close(&mut self, now: u64) {
        if !matches!(self.now, Now::Stopped) {
            let message = "The conductor's pod is ending".into();
            self.end(Some((Reason::Ending, message)), now);
        }
        // No tick follows, so this can wait.
        if let Some(state) = self.unpublished.take() {
            self.room.board.publish(state);
        }
    }

    fn obey(&mut self, command: Command, now: u64) {
        match (command, &mut self.now) {
            (Command::Loop(chords), now) => {
                if let Now::Running(running) = now
                    && chords != self.chords
                {
                    running.prompter.hurry(running.bars.bar());
                }
                self.chords = chords;
                self.state.has_loop = self.chords != Loop::default();
                self.publish();
            }
            (Command::Start { run, tempo, listen }, Now::Stopped) => {
                if self.state.run.as_deref() != Some(&run) {
                    self.start(run, tempo, listen, now);
                }
            }
            // The clock runs already.
            (Command::Start { .. }, _) => {}
            // The server refuses another run. One could come in the meantime.
            (Command::Enter { run, beat }, now) if self.state.run.as_ref() == Some(&run) => {
                match now {
                    Now::Starting(starting) => _ = starting.enter.get_or_insert(beat),
                    Now::Running(running) => running.bars.enter(beat),
                    Now::Stopped => {}
                }
            }
            (Command::Enter { .. }, _) => {}
            (Command::Change { tempo }, Now::Starting(starting)) => starting.tempo = tempo,
            (Command::Change { tempo }, Now::Running(running)) => running.bars.wish(tempo),
            (Command::Stop { now: false }, Now::Running(running)) => {
                running.is_stopping = true;
                self.state.state = Phase::Stopping;
                self.publish();
            }
            (Command::Stop { .. }, Now::Starting(_) | Now::Running(_)) => self.end(None, now),
            (Command::Change { .. } | Command::Stop { .. }, Now::Stopped) => {}
        }
    }

    fn start(&mut self, run: String, tempo: Tempo, listen: bool, now: u64) {
        self.state = State {
            state: Phase::Starting,
            run: Some(run),
            has_loop: self.state.has_loop,
            changes: std::mem::take(&mut self.state.changes),
            ..State::default()
        };
        match (self.room.open)() {
            Ok(cable) => {
                self.now = Now::Starting(Starting {
                    since: now,
                    clock: None,
                    tempo,
                    listen,
                    enter: None,
                    cable,
                });
                (self.room.stream)(true);
                self.publish();
            }
            Err(error) => {
                let message = format!("Opening the MIDI device of the clock failed: {error}");
                self.end(Some((Reason::DeviceFailed, message)), now);
            }
        }
    }

    /// Measures the Sink's clock, and begins the count-in.
    fn settle(&mut self, now: u64) -> Result<Duration, Option<End>> {
        let Now::Starting(starting) = &mut self.now else {
            return Ok(Duration::ZERO);
        };
        while let Ok(reading) = self.room.readings.pop() {
            measure(&mut starting.clock, &reading);
        }
        let Some(clock) = starting.clock.filter(Clock::is_settled) else {
            let waited = Duration::from_nanos(now.saturating_sub(starting.since));
            if waited < PATIENCE {
                return Ok(PATIENCE - waited);
            }
            let message = self.room.trouble.get().unwrap_or_else(|| {
                let sink = &self.room.sink;
                let seconds = PATIENCE.as_secs();
                format!("The Sink {sink} gave no clock for {seconds} seconds")
            });
            return Err(Some((Reason::SinkMissing, message)));
        };
        let first = clock.frame(now as f64 + LEAD);
        let mut bars = Bars::new(starting.tempo, clock.rate, first);
        if starting.listen {
            bars.listen();
        }
        if let Some(beat) = starting.enter {
            bars.enter(beat);
        }
        let (number, meter) = bars.announce();
        let mut message = Vec::new();
        announce(&mut message, number, meter);
        starting.cable.send(&message).map_err(refused)?;

        self.state.state = Phase::Running;
        self.now = match std::mem::replace(&mut self.now, Now::Stopped) {
            Now::Starting(starting) => Now::Running(Box::new(Running {
                clock,
                heard: now,
                began: now,
                coming: None,
                bars,
                prompter: Prompter::default(),
                is_stopping: false,
                cable: starting.cable,
                late: Lateness::default(),
            })),
            other => other,
        };
        Ok(Duration::ZERO)
    }

    /// Sends the ticks that are due.
    fn tick(&mut self, now: u64) -> Result<Duration, Option<End>> {
        let Now::Running(running) = &mut self.now else {
            return Ok(Duration::ZERO);
        };
        while let Ok(reading) = self.room.readings.pop() {
            running.heard = now;
            if running.clock.hear(&reading) == Heard::Good {
                running.coming = None;
            } else {
                measure(&mut running.coming, &reading);
            }
        }
        let silent = Duration::from_nanos(now.saturating_sub(running.heard));
        if silent > SILENCE {
            // The client says what is missing only after some seconds.
            let sink = &self.room.sink;
            let message = format!("The Sink {sink} is gone, or its clock stands still");
            return Err(Some((Reason::SinkLost, message)));
        }
        let mut message = Vec::with_capacity(32);
        loop {
            let due = running.clock.time(running.bars.next()) as u64;
            if due > now {
                return Ok(Duration::from_nanos(due - now).min(SILENCE - silent));
            }
            let late = Duration::from_nanos(now - due);
            if late >= LATEST {
                let message = format!(
                    "The conductor got no time from the machine for {:.1} seconds",
                    late.as_secs_f64()
                );
                return Err(Some((Reason::Late, message)));
            }
            if running.is_stopping && running.bars.begins_bar() {
                return Err(None);
            }
            if running.bars.is_listening() && due.saturating_sub(running.began) > LONGEST_COUNT_IN {
                let message = "Nobody played the first chord of the loop for an hour".into();
                return Err(Some((Reason::NobodyPlayed, message)));
            }
            let is_new_clock = running.take_new_clock();
            message.clear();
            message.push(TICK);
            let place = running.bars.step();
            if running.bars.begins_bar() && !running.is_stopping {
                let (number, meter) = running.bars.announce();
                announce(&mut message, number, meter);
            }
            running.cable.send(&message).map_err(refused)?;
            running.late.add(now - due);
            if place.is_line() || place.changed.is_some() {
                self.news.push(News {
                    place,
                    nanoseconds: due,
                    sample_rate: running.clock.rate,
                    is_new_clock,
                });
            }
            // The next tick is due after this. A message that has no room before it
            // waits for a later tick.
            let next = running.clock.time(running.bars.next()) as u64;
            let rest = Duration::from_nanos(next.saturating_sub(now));
            let run = self.state.run.as_deref().unwrap_or_default();
            let said = running.prompter.next(
                &self.chords,
                run,
                &running.bars,
                &place,
                rest,
                running.is_stopping,
            );
            if let Some(bar) = said {
                running.cable.send(&loop_bar(&bar)).map_err(refused)?;
            }
        }
    }

    /// Tells the readers what went out. More than one place is new only after a
    /// stall.
    fn report(&mut self) {
        if self.news.is_empty() {
            return;
        }
        let run = self.state.run.clone().unwrap_or_default();
        for news in self.news.drain(..) {
            let (place, nanoseconds) = (news.place, news.nanoseconds);
            self.state.listening = place.listening.map(|beat| Listening { beat });
            if let Some(tempo) = place.changed {
                self.state.tempo = Some(tempo);
                let beats = if place.listening.is_some() {
                    1
                } else {
                    tempo.beats
                };
                let change = Entry::Change(Change {
                    run: run.clone(),
                    bar: place.bar,
                    beat: place.listening.unwrap_or(place.beat + 1),
                    position: place.frame,
                    nanoseconds,
                    sample_rate: news.sample_rate,
                    new_clock: news.is_new_clock,
                    listening: place.listening.is_some(),
                    tempo: Tempo { beats, ..tempo },
                });
                add(&mut self.state.changes, change);
            }
            if place.is_line() {
                self.state.bar = Some(Bar {
                    number: place.bar,
                    position: place.frame,
                    nanoseconds,
                });
            }
        }
        self.publish();
    }

    /// Ends what runs, with a Stop when anything went out.
    fn end(&mut self, end: Option<End>, now: u64) {
        if let Now::Running(running) = &mut self.now {
            running.cable.stop();
            eprintln!("conductor: {}", running.late.describe());
            // A run that ends before its first tick has no entry.
            let changes = &mut self.state.changes;
            if let Some(Entry::Change(Change { run, .. })) = changes.last()
                && self.state.run.as_ref() == Some(run)
            {
                let run = run.clone();
                let (next, clock) = (running.bars.next(), &running.clock);
                let position = next.min(clock.frame(now as f64));
                let end = RunEnd {
                    run,
                    end: true,
                    position,
                    nanoseconds: clock.time(position) as u64,
                };
                add(changes, Entry::End(end));
            }
        }
        self.now = Now::Stopped;
        (self.room.stream)(false);
        if let Some((_, message)) = &end {
            eprintln!("conductor: the clock ended: {message}");
        }
        self.state.state = Phase::Stopped;
        self.state.listening = None;
        (self.state.reason, self.state.message) = end.unzip();
        self.publish();
    }

    fn publish(&mut self) {
        self.unpublished = Some(Arc::new(self.state.clone()));
        self.pass_on();
    }

    /// Publishes what isn't yet, and says whether nothing is left.
    fn pass_on(&mut self) -> bool {
        let board = &self.room.board;
        self.unpublished.take_if(|state| board.try_publish(state));
        self.unpublished.is_none()
    }
}

fn add(changes: &mut Vec<Entry>, entry: Entry) {
    if changes.len() == MOST_CHANGES {
        changes.remove(0);
    }
    changes.push(entry);
}

/// Adds what the followers have to know before a bar begins. Start comes after
/// the count-in.
fn announce(message: &mut Vec<u8>, number: i32, meter: (u8, u8)) {
    message.extend(time_signature(meter));
    message.extend(bar_marker(number));
    if number == 1 {
        message.push(START);
    }
}

fn refused(error: io::Error) -> Option<End> {
    Some(match error.kind() {
        io::ErrorKind::WouldBlock => (
            Reason::DeviceFull,
            "The MIDI device of the clock takes no more bytes, because a program that follows the clock doesn't read them".into(),
        ),
        _ => (
            Reason::DeviceFailed,
            format!("Writing to the MIDI device of the clock failed: {error}"),
        ),
    })
}

#[cfg(test)]
mod tests;
