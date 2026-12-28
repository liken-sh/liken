//! What the player does: the song that is loaded, the run that plays, and the
//! state that `control` reads.
//!
//! The deck has no thread and no clock of its own. The requests change it, and
//! [`Deck::turn`] writes the tape a fraction of a second ahead of the Sink.

use std::collections::VecDeque;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use playback::client::Trouble;
use playback::profiler::Heard;

use crate::player::board::Board;
use crate::player::compare::{Break, Compare, Pass};
use crate::player::contract::{Anchor, Cause, Command, Dropout, Load, Mix, Phase, State};
use crate::player::mixdown::{Lost, Mixdown, Take};
use crate::player::shelf::{Shelf, Strip};
use crate::player::tape::{Played, Tape};

/// How long a run waits for its files, and a layer for its new ones.
const PATIENCE: Duration = Duration::from_secs(2);

/// How far ahead of the Sink the tape is written. A busy machine can hold up
/// the mixdown for that long.
const LEAD: Duration = Duration::from_millis(200);

/// How long the last sound of a song that is unloaded can take.
const FADE: Duration = Duration::from_millis(20);

/// How long the Sink can take nothing before the run is over.
const SILENCE: Duration = Duration::from_secs(1);

/// The time between two lines of the state.
const WHILE_PLAYING: Duration = Duration::from_millis(50);
const OTHERWISE: Duration = Duration::from_secs(1);

/// The fewest frames between what the Sink takes next and a change.
const LEAST_MARGIN: u64 = 240;

const MOST_DROPOUTS: usize = 32;

/// The last cycle of the inputs' clock. PipeWire's thread writes it.
pub type Ear = Arc<Mutex<Option<Heard>>>;

/// Opens the stream to the Sink at a rate, or closes it.
pub type Open = Box<dyn Fn(Option<u32>) + Send>;

/// Why a command wasn't done.
#[derive(Debug, PartialEq)]
pub enum Refused {
    NotNow(&'static str),
    NoSink(String),
}

#[derive(Clone, Debug, PartialEq)]
enum Kind {
    Listen,
    Take(Take),
}

#[derive(Debug)]
struct Run {
    name: String,
    kind: Kind,
    passes: Vec<Pass>,
    /// The place at which the run ended.
    ended: Option<i64>,
    /// Whether the compare that is running is still the one of this run.
    is_compared: bool,
    anchors: Vec<Anchor>,
    dropouts: VecDeque<Dropout>,
}

/// A run or a jump that waits for its files.
struct Waiting {
    name: String,
    kind: Kind,
    from: i64,
    beat_one: i64,
    until: u64,
}

/// The parts of the state whose change is worth a line at once.
type Mark = (Phase, usize, usize, Option<String>, Option<i64>, usize);

pub struct Deck {
    tape: Tape,
    shelf: Shelf,
    board: Board,
    trouble: Trouble,
    ear: Ear,
    open: Open,
    sample_rate: u32,
    compare: Compare,
    mixdown: Mixdown,
    mix: Mix,
    loaded: Option<(String, i64)>,
    strips: Vec<Arc<Strip>>,
    /// The frame after which the stream to the Sink closes.
    leaving: Option<u64>,
    /// The song changed since the last run.
    is_new: bool,
    run: Option<Run>,
    waiting: Option<Waiting>,
    /// Nothing before this frame changes anymore.
    edge: u64,
    /// The frames before this one have a plan, and the tape has them.
    written: u64,
    last: Option<Played>,
    /// When the Sink took something, on `CLOCK_MONOTONIC`.
    heard_at: u64,
    shown: Option<(Mark, u64)>,
}

impl Deck {
    pub fn new(
        tape: Tape,
        shelf: Shelf,
        board: Board,
        trouble: Trouble,
        ear: Ear,
        open: Open,
    ) -> Self {
        Self {
            tape,
            shelf,
            board,
            trouble,
            ear,
            open,
            sample_rate: 48_000,
            compare: Compare::new(48_000),
            mixdown: Mixdown::new(48_000),
            mix: Mix::default(),
            loaded: None,
            strips: Vec::new(),
            leaving: None,
            is_new: false,
            run: None,
            waiting: None,
            edge: 0,
            written: 0,
            last: None,
            heard_at: 0,
            shown: None,
        }
    }

    pub fn load(&mut self, load: &Load, now: u64) {
        self.advance(now);
        let is_other = self
            .loaded
            .as_ref()
            .is_none_or(|(song, _)| *song != load.song);
        if is_other {
            self.cancel();
            self.finish(self.edge);
        }
        if self.loaded.is_none() || self.sample_rate != load.sample_rate {
            // Places of another rate mean nothing here.
            self.finish(self.edge);
            self.cancel();
            self.sample_rate = load.sample_rate;
            self.mixdown = Mixdown::new(load.sample_rate);
            self.mixdown.mix(self.edge, self.mix.clone());
            self.compare = Compare::new(load.sample_rate);
            if let Some(run) = &mut self.run {
                run.is_compared = false;
            }
            (self.open)(Some(load.sample_rate));
        }
        self.leaving = None;
        self.loaded = Some((load.song.clone(), load.generation));
        self.is_new = true;
        let place = self.place_ahead();
        self.strips = self.shelf.load(load, place);
        let patience = self.frames(PATIENCE);
        self.mixdown.load(self.edge, &self.strips, patience);
        self.set_end();
        self.write(self.edge);
        self.publish(now);
    }

    /// Forgets the song. The stream to the Sink closes after the sound has
    /// faded out.
    pub fn unload(&mut self, now: u64) {
        self.advance(now);
        self.cancel();
        self.finish(self.edge);
        if self.loaded.take().is_some() {
            self.strips = self.shelf.clear();
            self.leaving = Some(self.edge + self.frames(FADE));
        }
        self.write(self.edge);
        self.publish(now);
    }

    pub fn mix(&mut self, mix: Mix, now: u64) {
        self.advance(now);
        self.mix = mix.clone();
        self.mixdown.mix(self.edge, mix);
        self.write(self.edge);
        self.publish(now);
    }

    pub fn play(&mut self, command: Command, now: u64) -> Result<(), Refused> {
        self.advance(now);
        let playing = self
            .playing()
            .map(|run| (run.name.clone(), run.kind.clone()));
        let waiting = self
            .waiting
            .as_ref()
            .map(|w| (w.name.clone(), w.kind.clone()));
        let current = waiting.or(playing);
        if let Command::Stop { run } = &command {
            if current.is_some_and(|(name, _)| name == *run) {
                self.stop(run);
                self.write(self.edge);
                self.publish(now);
            }
            return Ok(());
        }
        if self.loaded.is_none() {
            return Err(Refused::NotNow("No song is loaded"));
        }
        let is_take = matches!(current, Some((_, Kind::Take(_))));
        let is_known = current.is_some_and(|(name, _)| name == command.run());
        let (kind, name, from, beat_one) = match command {
            Command::Take {
                run,
                from,
                at,
                beat_one,
                silent,
            } => (Kind::Take(Take { at, silent }), run, from, beat_one),
            _ if is_take && !(is_known && matches!(command, Command::Listen { .. })) => {
                return Err(Refused::NotNow("A take runs. Stop it first"));
            }
            Command::Listen {
                run,
                from,
                beat_one,
            } => (Kind::Listen, run, from, beat_one),
            Command::Jump {
                run,
                from,
                beat_one,
            } => {
                if !is_known {
                    return Ok(());
                }
                self.wait_for(run, Kind::Listen, from, beat_one, now);
                return Ok(());
            }
            Command::Stop { .. } => return Ok(()),
        };
        if is_known {
            return Ok(());
        }
        if let Some(trouble) = self.trouble.get() {
            return Err(Refused::NoSink(trouble));
        }
        self.wait_for(name, kind, from, beat_one, now);
        Ok(())
    }

    /// Catches up with the Sink, and writes the tape. This runs after each
    /// cycle, each block that was read, and each change.
    pub fn turn(&mut self, now: u64) {
        self.advance(now);
        self.publish(now);
    }

    /// How long until the next line of the state.
    pub fn rest(&self) -> Duration {
        if self.playing().is_some() || self.waiting.is_some() {
            WHILE_PLAYING
        } else {
            OTHERWISE
        }
    }

    fn playing(&self) -> Option<&Run> {
        self.run.as_ref().filter(|run| run.ended.is_none())
    }

    fn frames(&self, time: Duration) -> u64 {
        (time.as_secs_f64() * f64::from(self.sample_rate)) as u64
    }

    fn wait_for(&mut self, name: String, kind: Kind, from: i64, beat_one: i64, now: u64) {
        self.waiting = Some(Waiting {
            name,
            kind,
            from,
            beat_one,
            until: now + PATIENCE.as_nanos() as u64,
        });
        self.look();
        self.begin(now);
        self.write(self.written);
        self.publish(now);
    }

    fn advance(&mut self, now: u64) {
        let heard = *self.ear.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(heard) = heard {
            self.compare.hear(heard);
        }
        while let Some(played) = self.tape.next_cycle() {
            self.hear(played, now);
        }
        // Every thread and every request passes here, so the time can be a
        // little older than the last one.
        let is_gone = now.saturating_sub(self.heard_at) > SILENCE.as_nanos() as u64;
        if is_gone && self.playing().is_some() {
            self.finish(self.tape.taken());
        }
        let has_faded = |end: u64| end <= self.tape.taken() || is_gone;
        if self.leaving.take_if(|end| has_faded(*end)).is_some() {
            (self.open)(None);
        }
        let cycle = self.tape.cycle();
        let margin = cycle.max(LEAST_MARGIN);
        self.edge = self.edge.max(self.tape.taken() + margin);
        self.mixdown.forget(self.tape.taken());
        self.look();
        self.begin(now);
        self.end();
        if self.mixdown.swap(self.edge) {
            self.write(self.edge);
        } else {
            self.write(self.written);
        }
    }

    /// Takes in one cycle of the Sink.
    fn hear(&mut self, played: Played, now: u64) {
        self.heard_at = now;
        self.last = Some(played);
        let broken = self.compare.observe(&played);
        let end = played.frame + u64::from(played.frames);
        if played.late > 0 {
            let from = end - u64::from(played.late);
            self.drop_all(from, end, Cause::Underrun);
        }
        if let Some(Break { frame, cause }) = broken {
            // The song stood still. So nobody lost a place, but the sound
            // before this one ended early.
            self.drop_all(frame.saturating_sub(u64::from(played.frames)), frame, cause);
        }
        if let Some(run) = &mut self.run
            && run.is_compared
        {
            run.anchors = self.compare.anchors(&run.passes);
        }
    }

    /// Notes that nobody heard anything between two frames.
    fn drop_all(&mut self, from: u64, to: u64, cause: Cause) {
        let Some(run) = &mut self.run else { return };
        let first = run.passes.first().map_or(u64::MAX, |pass| pass.begin);
        let last = run
            .passes
            .last()
            .and_then(|pass| pass.end)
            .unwrap_or(u64::MAX);
        let (from, to) = (from.max(first), to.min(last));
        if from < to {
            let (from, to) = (run.place(from), run.place(to));
            run.note(Dropout {
                layer: None,
                from,
                to,
                cause,
            });
        }
    }

    /// The place that is written next, or the one at which something begins.
    fn place_ahead(&self) -> i64 {
        match (&self.waiting, self.playing()) {
            (Some(waiting), _) => waiting.from,
            (None, Some(run)) => run.place(self.edge),
            (None, None) => 0,
        }
    }

    /// Tells the readers what comes next.
    fn look(&self) {
        let playing = self.playing().map(|run| run.place(self.tape.taken()));
        match &self.waiting {
            Some(waiting) => self.shelf.look(waiting.from, playing),
            None if self.playing().is_some() => {
                self.shelf.look(self.place_ahead(), playing);
            }
            // The song is read from its start, which is where most runs
            // begin.
            None => {}
        }
    }

    /// Begins what waits, when its files are there or it waited long enough.
    fn begin(&mut self, now: u64) {
        let Some(waiting) = &self.waiting else { return };
        let is_alive = now.saturating_sub(self.heard_at) < SILENCE.as_nanos() as u64;
        if !(self.shelf.is_ready() && is_alive || now >= waiting.until) {
            return;
        }
        let Some(waiting) = self.waiting.take() else {
            return;
        };
        let at = self.edge;
        let take = match &waiting.kind {
            Kind::Take(take) => Some(take.clone()),
            Kind::Listen => None,
        };
        self.mixdown.start(at, waiting.from, waiting.beat_one, take);
        // A Sink that comes late has its second from here on.
        self.heard_at = self.heard_at.max(now.min(waiting.until));
        let pass = Pass {
            begin: at,
            end: None,
            from: waiting.from,
        };
        let jumps = self.playing().is_some_and(|run| run.name == waiting.name);
        match &mut self.run {
            Some(run) if jumps => {
                if let Some(last) = run.passes.last_mut() {
                    last.end = Some(at);
                }
                run.passes.push(pass);
                // The operator needs only the last entries.
                if run.passes.len() > 32 {
                    run.passes.remove(0);
                }
            }
            _ => {
                self.is_new = false;
                self.run = Some(Run {
                    name: waiting.name,
                    kind: waiting.kind,
                    passes: vec![pass],
                    ended: None,
                    is_compared: true,
                    anchors: Vec::new(),
                    dropouts: VecDeque::new(),
                });
            }
        }
        if let Some(run) = &mut self.run {
            run.anchors = self.compare.anchors(&run.passes);
        }
        self.set_end();
        self.written = self.written.min(at);
    }

    /// The place at which a run that listens is over.
    fn song_end(&self) -> Option<i64> {
        self.strips.iter().filter_map(|strip| strip.end()).max()
    }

    /// Tells the mixdown where the run ends.
    fn set_end(&mut self) {
        let Some(run) = self.playing() else { return };
        let end = match run.kind {
            Kind::Listen => self.song_end().map(|end| run.frame(end)),
            Kind::Take(_) => None,
        };
        self.mixdown.end_at(self.edge, end);
    }

    /// Ends a run that listens after the last layer.
    fn end(&mut self) {
        let end = self.song_end();
        let taken = self.tape.taken();
        let is_over = self.playing().is_some_and(|run| {
            run.kind == Kind::Listen && end.is_some_and(|end| run.frame(end) <= taken)
        });
        if is_over && let Some(end) = end {
            let at = self.playing().map_or(0, |run| run.frame(end));
            self.finish(at.max(self.playing().map_or(0, Run::begin)));
        }
    }

    /// Ends the run at a frame.
    fn finish(&mut self, at: u64) {
        self.mixdown.stop(self.edge);
        let edge = self.edge;
        if let Some(run) = self.run.as_mut().filter(|run| run.ended.is_none()) {
            run.ended = Some(run.place(at.max(run.begin())));
            if let Some(pass) = run.passes.last_mut() {
                pass.end = Some(at.max(pass.begin));
            }
            self.written = self.written.min(edge);
        }
    }

    /// Gives up what waits. A run that never began is over at its start.
    fn cancel(&mut self) {
        let Some(waiting) = self.waiting.take() else {
            return;
        };
        if self.playing().is_none_or(|run| run.name != waiting.name) {
            self.finish(self.edge);
            self.run = Some(Run {
                name: waiting.name,
                kind: waiting.kind,
                passes: Vec::new(),
                ended: Some(waiting.from),
                is_compared: false,
                anchors: Vec::new(),
                dropouts: VecDeque::new(),
            });
        }
    }

    fn stop(&mut self, name: &str) {
        self.cancel();
        if self.playing().is_some_and(|run| run.name == name) {
            self.finish(self.edge);
        }
        self.is_new = false;
    }

    /// Writes the tape from a frame on.
    fn write(&mut self, from: u64) {
        let taken = self.tape.taken();
        let lead = self.frames(LEAD).max(4 * self.tape.cycle()).min(Tape::MOST);
        let from = if self.written < taken {
            // The mixdown was held up, and the Sink took frames that weren't
            // there. The ones up to the edge come too soon for a sound, and the
            // tape still has old ones in their slots.
            let missed = self.edge.saturating_sub(taken);
            self.tape.write(taken, &vec![[0.0; 2]; missed as usize]);
            self.drop_all(taken, self.edge, Cause::Underrun);
            self.edge
        } else {
            // Nothing may stay unwritten before the change.
            from.min(self.written)
        };
        let to = (taken + lead).max(self.edge + 1);
        if from >= to {
            return;
        }
        let lost = self.mixdown.plan(from, to);
        let mut frames = vec![[0.0; 2]; (to - from) as usize];
        self.mixdown.render(from, &mut frames);
        self.tape.write(from, &frames);
        self.written = to;
        if let Some(run) = self.run.as_mut().filter(|run| run.ended.is_none()) {
            for Lost {
                layer,
                from,
                to,
                cause,
            } in lost
            {
                run.note(Dropout {
                    layer: Some(layer),
                    from,
                    to,
                    cause,
                });
            }
        }
    }

    /// The place that the Sink plays at a moment.
    fn place_at(&self, run: &Run, now: u64) -> i64 {
        if let Some(ended) = run.ended {
            return ended;
        }
        let Some(played) = &self.last else {
            return run.place(run.begin());
        };
        let reading = &played.reading;
        let waiting = (reading.delay.unsigned_abs() + played.buffered) as f64;
        let out = waiting / f64::from(reading.rate.max(1));
        let passed = (now as f64 - reading.nanoseconds as f64) / 1e9 - out;
        // Nobody knows more than the tape has.
        let frame = played.frame as f64 + passed * f64::from(self.sample_rate);
        run.place((frame.max(0.0) as u64).clamp(run.begin(), self.written.max(run.begin())))
    }

    fn phase(&self, at: Option<i64>) -> Phase {
        match self.playing() {
            Some(run) => match (&run.kind, at) {
                (Kind::Listen, _) => Phase::Listening,
                (Kind::Take(take), Some(at)) if at < take.at => {
                    if self.mix.click.is_some() {
                        Phase::CountIn
                    } else {
                        Phase::LeadIn
                    }
                }
                (Kind::Take(_), _) => Phase::Taking,
            },
            None if self.loaded.is_none() => Phase::Idle,
            None if self.waiting.is_some() || !self.shelf.is_ready() => Phase::Loading,
            None if self.run.is_some() && !self.is_new => Phase::Stopped,
            None => Phase::Ready,
        }
    }

    fn state(&self, now: u64) -> State {
        // Without a song, nobody needs the Sink.
        let message = self.trouble.get().filter(|_| self.loaded.is_some());
        let at = self.run.as_ref().map(|run| self.place_at(run, now));
        let state = match &message {
            Some(_) => Phase::Failed,
            None => self.phase(at),
        };
        let run = self.run.as_ref();
        State {
            now: now as f64 / 1e6,
            state,
            message,
            song: self.loaded.as_ref().map(|(song, _)| song.clone()),
            generation: self.loaded.as_ref().map(|(_, generation)| *generation),
            missing: self.shelf.missing(),
            run: run.map(|run| run.name.clone()),
            at,
            anchors: run.map(|run| run.anchors.clone()).unwrap_or_default(),
            dropouts: run
                .map(|run| run.dropouts.iter().cloned().collect())
                .unwrap_or_default(),
        }
    }

    /// Shows the state when something changed, or when it's time.
    fn publish(&mut self, now: u64) {
        let state = self.state(now);
        let mark = (
            state.state,
            state.anchors.len(),
            state.dropouts.len(),
            state.run.clone(),
            state.generation,
            state.missing.len(),
        );
        let rest = self.rest().as_nanos() as u64;
        let is_due = self
            .shown
            .as_ref()
            .is_none_or(|(shown, at)| *shown != mark || now.saturating_sub(*at) >= rest);
        if is_due {
            self.board.publish(&state);
            self.shown = Some((mark, now));
        }
    }
}

impl Run {
    fn begin(&self) -> u64 {
        self.passes.last().map_or(0, |pass| pass.begin)
    }

    /// The place of a frame.
    fn place(&self, frame: u64) -> i64 {
        let passes = self.passes.iter().rev();
        let pass = passes.clone().find(|pass| pass.begin <= frame);
        let Some(pass) = pass.or(self.passes.first()) else {
            return self.ended.unwrap_or_default();
        };
        let frame = frame.min(pass.end.unwrap_or(u64::MAX));
        pass.from + frame as i64 - pass.begin as i64
    }

    /// The frame of a place in the newest pass.
    fn frame(&self, place: i64) -> u64 {
        let pass = self.passes.last();
        pass.map_or(0, |pass| {
            (pass.begin as i64 + place - pass.from).max(0) as u64
        })
    }

    fn note(&mut self, dropout: Dropout) {
        let same = self.dropouts.iter_mut().rev().find(|last| {
            last.layer == dropout.layer && last.cause == dropout.cause && last.to == dropout.from
        });
        if let Some(last) = same {
            last.to = dropout.to;
            return;
        }
        if self.dropouts.len() == MOST_DROPOUTS {
            self.dropouts.pop_front();
        }
        self.dropouts.push_back(dropout);
    }
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;
    use crate::player::board::Next;
    use crate::player::contract::{Click, Layer, Piece};
    use crate::player::files::Store;
    use crate::player::files::tests::{Disk, disk};
    use crate::player::piece::tests::{piece, song};
    use crate::player::tape::{Bell, Frame, Reel, tape};
    use playback::client::Reading;

    const SECOND: i64 = 48_000;
    const CYCLE: u64 = 1_024;

    /// A deck, and a card whose inputs were at 9,000,000 when frame 0 went
    /// out.
    struct Rig {
        deck: Deck,
        reel: Reel,
        disk: Disk,
        now: u64,
        /// Frames that the card took, also before the deck had a stream.
        clock: u64,
        out: Vec<Frame>,
    }

    fn whole(seconds: i64) -> Vec<Piece> {
        vec![piece(0, (seconds * SECOND) as u64, 0)]
    }

    fn a_load(pieces: Vec<Piece>) -> Load {
        song(pieces, 48_000, 60 * SECOND as u64)
    }

    fn rig() -> Rig {
        let disk = disk();
        let samples = vec![0.5; 60 * SECOND as usize];
        disk.track(Store::Outbox, "session", "guitar", 48_000, &samples);
        let bell = Bell::new().unwrap();
        let shelf = Shelf::new(disk.files.clone(), bell.clone());
        let (tape, reel) = tape(0, 1, bell);
        let deck = Deck::new(
            tape,
            shelf,
            Board::default(),
            Trouble::new("player", "The player is connected"),
            Ear::default(),
            Box::new(|_| {}),
        );
        Rig {
            deck,
            reel,
            disk,
            now: 1_000_000_000,
            clock: 0,
            out: Vec::new(),
        }
    }

    /// A deck that is ready to play.
    fn loaded(pieces: Vec<Piece>) -> Rig {
        let mut rig = rig();
        rig.deck.load(&a_load(pieces), rig.now);
        rig.deck.mix(mix(1.0, None), rig.now);
        rig.run(0.2);
        rig
    }

    fn mix(level: f32, muted: Option<bool>) -> Mix {
        Mix {
            layers: [("l1".to_owned(), level)].into(),
            click: muted.map(|muted| Click {
                beats_per_minute: 120.0,
                beats: 4,
                unit: 4,
                muted,
            }),
        }
    }

    fn listen(run: &str, from: i64) -> Command {
        Command::Listen {
            run: run.into(),
            from,
            beat_one: 0,
        }
    }

    fn jump(run: &str, from: i64) -> Command {
        Command::Jump {
            run: run.into(),
            from,
            beat_one: 0,
        }
    }

    fn take(run: &str, from: i64, at: i64) -> Command {
        Command::Take {
            run: run.into(),
            from,
            at,
            beat_one: 0,
            silent: None,
        }
    }

    fn stop(run: &str) -> Command {
        Command::Stop { run: run.into() }
    }

    impl Rig {
        fn play(&mut self, command: Command) -> Result<(), Refused> {
            self.deck.play(command, self.now)
        }

        /// The card takes cycles for some seconds, and the disk is fast.
        fn run(&mut self, seconds: f64) {
            for _ in 0..(seconds * SECOND as f64 / CYCLE as f64).ceil() as u64 {
                self.deck.shelf.read_all();
                self.cycle();
            }
        }

        fn cycle(&mut self) {
            let reading = |clock_id, position| Reading {
                clock_id,
                position,
                rate: 48_000,
                nanoseconds: self.now,
                duration: CYCLE,
                delay: 0,
            };
            *self.deck.ear.lock().unwrap() = Some(Heard {
                cookie: 5,
                reading: reading(52, 9_000_000 + self.clock),
            });
            let out = self.reel.play(CYCLE as usize, reading(60, self.clock));
            self.out.extend(out);
            self.deck.turn(self.now + 100_000);
            self.clock += CYCLE;
            self.now += CYCLE * 1_000_000_000 / 48_000;
        }

        /// The Sink takes cycles, and the mixdown doesn't run.
        fn stall(&mut self, cycles: u64) {
            for _ in 0..cycles {
                let reading = Reading {
                    clock_id: 60,
                    position: self.clock,
                    rate: 48_000,
                    nanoseconds: self.now,
                    duration: CYCLE,
                    delay: 0,
                };
                let out = self.reel.play(CYCLE as usize, reading);
                self.out.extend(out);
                self.clock += CYCLE;
                self.now += CYCLE * 1_000_000_000 / 48_000;
            }
        }

        fn state(&self) -> State {
            match self.deck.board.next(0, Duration::ZERO) {
                Next::State(_, state) => *state,
                other => panic!("{other:?}"),
            }
        }

        fn first_sound(&self) -> Option<usize> {
            self.out.iter().position(|frame| frame[0] != 0.0)
        }
    }

    #[test]
    fn a_song_goes_from_idle_to_ready_and_plays_to_its_end() {
        let mut rig = rig();
        rig.deck.turn(rig.now);
        assert_eq!(rig.state().state, Phase::Idle);
        assert_eq!(
            rig.play(listen("r1", 0)),
            Err(Refused::NotNow("No song is loaded"))
        );
        rig.deck.load(&a_load(whole(2)), rig.now);
        assert_eq!(rig.state().state, Phase::Loading);
        rig.deck.mix(mix(1.0, None), rig.now);
        rig.run(0.2);
        assert_eq!(rig.state().state, Phase::Ready);
        rig.play(listen("r1", SECOND)).unwrap();
        rig.run(0.5);
        let state = rig.state();
        assert_eq!(
            (state.state, state.run.as_deref()),
            (Phase::Listening, Some("r1"))
        );
        assert!((SECOND..2 * SECOND).contains(&state.at.unwrap()));
        rig.run(1.0);
        let state = rig.state();
        assert_eq!(
            (state.state, state.at),
            (Phase::Stopped, Some(2 * SECOND + 240))
        );
        assert_eq!(state.dropouts, []);
        let heard = rig.out.iter().filter(|frame| frame[0] != 0.0).count() as i64;
        assert!((heard - SECOND - 240).abs() <= 2, "{heard}");
    }

    /// What `control` works out, for a recorder whose files begin when its
    /// clock was at 9,000,000.
    fn place(anchor: &Anchor, frame: u64) -> i64 {
        anchor.at + frame as i64 - (anchor.position as i64 - 9_000_000)
    }

    #[test]
    fn a_click_that_is_recorded_belongs_to_its_beat() {
        let mut rig = loaded(Vec::new());
        rig.deck.mix(mix(1.0, Some(false)), rig.now);
        rig.play(take("r1", -SECOND, 0)).unwrap();
        rig.run(0.5);
        assert_eq!(rig.state().state, Phase::CountIn);
        rig.run(2.0);
        let state = rig.state();
        assert_eq!(state.state, Phase::Taking);
        let [anchor] = state.anchors[..] else {
            panic!("{state:?}");
        };
        assert_eq!((anchor.at, anchor.id, anchor.cookie), (-SECOND, 52, 5));
        // The first sample of a click is 0.
        let first = rig.first_sound().unwrap() as u64 - 1;
        assert!((place(&anchor, first) + SECOND).abs() <= 1, "{anchor:?}");
        // A take goes on after the end of the song.
        rig.run(20.0);
        assert_eq!(rig.state().state, Phase::Taking);
        rig.play(stop("r1")).unwrap();
        let state = rig.state();
        assert_eq!(state.state, Phase::Stopped);
        rig.deck.load(&a_load(whole(3)), rig.now);
        rig.run(0.2);
        let later = rig.state();
        assert_eq!((later.state, later.at), (Phase::Ready, state.at));
        assert_eq!(later.anchors.len(), 1);
    }

    #[test]
    fn a_take_without_a_tempo_has_a_lead_in() {
        let mut rig = loaded(whole(5));
        rig.play(take("r1", -SECOND, 0)).unwrap();
        rig.run(0.1);
        assert_eq!(rig.state().state, Phase::LeadIn);
    }

    #[test]
    fn a_jump_goes_on_from_another_place_with_an_anchor_of_its_own() {
        let mut rig = loaded(whole(50));
        rig.play(listen("r1", SECOND)).unwrap();
        rig.run(1.0);
        rig.play(jump("r1", 30 * SECOND)).unwrap();
        rig.run(1.0);
        let state = rig.state();
        assert_eq!(state.state, Phase::Listening);
        assert!((30 * SECOND..32 * SECOND).contains(&state.at.unwrap()));
        let places: Vec<i64> = state.anchors.iter().map(|anchor| anchor.at).collect();
        assert_eq!(places, [SECOND, 30 * SECOND]);
        assert_eq!(state.dropouts, []);
        // The sound never stops between the two.
        let first = rig.first_sound().unwrap() + 300;
        assert!(rig.out[first..].iter().all(|frame| frame[0] > 0.225));
    }

    #[test]
    fn a_command_at_the_wrong_time_starts_nothing() {
        let mut rig = loaded(whole(50));
        rig.play(jump("r0", SECOND)).unwrap();
        rig.run(0.1);
        assert_eq!(rig.state().run, None);
        rig.play(take("r1", 0, SECOND)).unwrap();
        rig.run(0.1);
        for command in [listen("r2", 0), jump("r1", 0), jump("r0", 0)] {
            let refused = rig.play(command);
            assert!(matches!(refused, Err(Refused::NotNow(_))), "{refused:?}");
        }
        let at = rig.state().at;
        // The same one again changes nothing, and neither does a late stop.
        rig.play(take("r1", 0, SECOND)).unwrap();
        rig.play(stop("r0")).unwrap();
        rig.run(0.1);
        let state = rig.state();
        assert_eq!(state.run.as_deref(), Some("r1"));
        assert!(state.at > at);
        rig.play(stop("r1")).unwrap();
        rig.play(listen("r2", 0)).unwrap();
        rig.run(0.1);
        assert_eq!(rig.state().state, Phase::Listening);
    }

    #[test]
    fn a_change_of_the_mix_is_heard_within_fifty_milliseconds() {
        let mut rig = loaded(whole(50));
        rig.play(listen("r1", 0)).unwrap();
        rig.run(1.0);
        let from = rig.out.len();
        rig.deck.mix(mix(0.0, None), rig.now);
        rig.run(0.2);
        let quiet = rig.out[from..].iter().position(|frame| frame[0] == 0.0);
        assert!(quiet.unwrap() < 2_400, "{quiet:?}");
    }

    #[test]
    fn a_load_goes_on_with_the_same_song_and_stops_for_another() {
        let mut rig = loaded(whole(50));
        rig.play(listen("r1", 0)).unwrap();
        rig.run(1.0);
        let mut load = a_load(whole(50));
        load.generation = 2;
        load.layers.push(Layer {
            id: "l2".into(),
            pieces: Vec::new(),
        });
        rig.deck.load(&load, rig.now);
        rig.run(0.5);
        let state = rig.state();
        assert_eq!((state.state, state.generation), (Phase::Listening, Some(2)));
        assert_eq!(state.dropouts, []);
        load.song = "another".into();
        rig.deck.load(&load, rig.now);
        rig.run(0.2);
        let state = rig.state();
        assert_eq!(
            (state.state, state.run.as_deref()),
            (Phase::Ready, Some("r1"))
        );
        assert_eq!(rig.out.last(), Some(&[0.0; 2]));
        let steps = rig.out.windows(2).map(|w| (w[1][0] - w[0][0]).abs());
        assert!(steps.fold(0.0, f32::max) < 0.005);
    }

    #[test]
    fn a_song_that_is_unloaded_fades_out_and_then_the_stream_closes() {
        let mut rig = loaded(whole(50));
        let (opened, opens) = std::sync::mpsc::channel();
        rig.deck.open = Box::new(move |rate| opened.send(rate).unwrap());
        rig.play(take("r1", 0, 0)).unwrap();
        rig.run(1.5);
        rig.deck.unload(rig.now);
        let state = rig.state();
        assert_eq!((state.state, state.song), (Phase::Idle, None));
        // Its take still needs the place.
        assert_eq!((state.run.as_deref(), state.anchors.len()), (Some("r1"), 1));
        assert!(opens.try_recv().is_err());
        rig.run(0.2);
        assert_eq!(opens.try_recv(), Ok(None));
        let steps = rig.out.windows(2).map(|w| (w[1][0] - w[0][0]).abs());
        assert!(steps.fold(0.0, f32::max) < 0.005);
        rig.deck.unload(rig.now);
        rig.deck.load(&a_load(whole(50)), rig.now);
        assert_eq!(opens.try_iter().collect::<Vec<_>>(), [Some(48_000)]);
    }

    #[test]
    fn a_song_at_another_rate_stops_the_run_and_keeps_its_anchors() {
        let mut rig = loaded(whole(50));
        rig.play(take("r1", 0, 0)).unwrap();
        rig.run(1.5);
        let mut load = a_load(Vec::new());
        load.sample_rate = 96_000;
        rig.deck.load(&load, rig.now);
        rig.run(0.2);
        let state = rig.state();
        assert_eq!((state.state, state.anchors.len()), (Phase::Ready, 1));
    }

    #[test]
    fn a_run_waits_for_its_files_for_two_seconds() {
        let mut rig = rig();
        rig.deck.load(&a_load(whole(50)), rig.now);
        rig.deck.mix(mix(1.0, None), rig.now);
        rig.play(listen("r1", 0)).unwrap();
        for _ in 0..90 {
            rig.cycle();
        }
        assert_eq!((rig.state().state, rig.state().run), (Phase::Loading, None));
        for _ in 0..10 {
            rig.cycle();
        }
        assert_eq!(rig.state().state, Phase::Listening);
        rig.run(0.5);
        let state = rig.state();
        assert_eq!(state.dropouts[0].cause, Cause::FileLate);
        assert_eq!(state.dropouts[0].from, 0);
        assert!(rig.out.last().unwrap()[0] > 0.0);
    }

    #[test]
    fn a_run_that_is_stopped_before_it_began_is_over() {
        let mut rig = rig();
        rig.deck.load(&a_load(whole(50)), rig.now);
        rig.play(take("r1", 100, 200)).unwrap();
        rig.play(stop("r1")).unwrap();
        rig.run(0.2);
        let state = rig.state();
        assert_eq!((state.state, state.at), (Phase::Stopped, Some(100)));
        assert_eq!(rig.first_sound(), None);
    }

    #[test]
    fn a_run_ends_when_the_sink_takes_nothing_anymore() {
        let mut rig = loaded(whole(50));
        rig.play(take("r1", 0, 0)).unwrap();
        rig.run(1.0);
        rig.now += 1_500_000_000;
        rig.deck.turn(rig.now);
        assert_eq!(rig.state().state, Phase::Stopped);
        rig.deck
            .trouble
            .set(Some("PipeWire has no node named mixer".into()));
        rig.now += 1_500_000_000;
        rig.deck.turn(rig.now);
        let state = rig.state();
        assert_eq!(
            (state.state, state.message.is_some()),
            (Phase::Failed, true)
        );
        assert!(matches!(rig.play(listen("r2", 0)), Err(Refused::NoSink(_))));
    }

    #[test]
    fn cycles_without_sound_are_dropouts() {
        let mut rig = loaded(whole(50));
        rig.play(take("r1", 0, 0)).unwrap();
        rig.run(1.5);
        rig.stall(20);
        rig.run(1.5);
        let state = rig.state();
        assert_eq!(state.dropouts.len(), 1, "{:?}", state.dropouts);
        assert_eq!(state.dropouts[0].cause, Cause::Underrun);
        let length = state.dropouts[0].to - state.dropouts[0].from;
        assert!((9_000..13_000).contains(&length), "{length}");
        // The song went on, so the take is still at one place.
        assert_eq!(state.anchors.len(), 1);
        assert!(rig.out.last().unwrap()[0] > 0.0);
    }

    #[test]
    fn a_stall_never_plays_what_the_tape_had_before() {
        let mut rig = loaded(whole(2));
        rig.play(take("r1", 0, 0)).unwrap();
        // The tape comes around after 2.7 seconds. So the slots that come next
        // have the layer from then, and the song is silent here.
        rig.run(3.7);
        let from = rig.out.len();
        rig.stall(15);
        rig.run(0.5);
        let loud = rig.out[from..].iter().position(|frame| frame[0] != 0.0);
        assert_eq!(loud, None);
        let state = rig.state();
        assert_eq!(state.dropouts.len(), 1, "{:?}", state.dropouts);
    }

    #[test]
    fn the_sink_can_pass_the_edge_while_the_mixdown_writes() {
        let mut rig = loaded(whole(50));
        rig.play(take("r1", 0, 0)).unwrap();
        rig.run(1.0);
        rig.stall(15);
        rig.deck.write(rig.deck.written);
        rig.run(1.0);
        assert_eq!(rig.state().dropouts.len(), 1);
        assert!(rig.out.last().unwrap()[0] > 0.0);
    }

    #[test]
    fn a_missing_file_is_in_the_state_and_in_the_dropouts() {
        let mut rig = rig();
        let mut pieces = whole(50);
        pieces[0].tracks[0].name = "vocal".into();
        rig.deck.load(&a_load(pieces), rig.now);
        rig.deck.mix(mix(1.0, None), rig.now);
        rig.run(0.2);
        let state = rig.state();
        assert_eq!((state.state, state.missing.len()), (Phase::Ready, 1));
        rig.play(listen("r1", 0)).unwrap();
        rig.run(1.0);
        let state = rig.state();
        assert_eq!(state.dropouts.len(), 1, "{:?}", state.dropouts);
        assert_eq!(state.dropouts[0].cause, Cause::FileMissing);
        let samples = vec![0.5; 60 * SECOND as usize];
        rig.disk
            .track(Store::Outbox, "session", "vocal", 48_000, &samples);
    }
}
