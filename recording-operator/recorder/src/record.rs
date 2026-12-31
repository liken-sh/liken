//! The recording of one session, from the ring to the finished files.

use std::collections::VecDeque;
use std::io;
use std::sync::{Arc, OnceLock};
use std::time::Duration;

use crate::backlog::{Backlog, Level};
use crate::capture::Link;
use crate::clock::Readings;
use crate::ring::{Block, Consumer};
use crate::state::{Board, Reason, State};
use crate::volume::Volume;
use crate::writer::{Now, Writer};

const SECOND: u64 = 1_000_000_000;

/// How often the storage gets the audio, in nanoseconds. A power loss
/// loses at most this much, and the time of one sync.
const SYNC_NANOSECONDS: u64 = 2 * SECOND;

/// The most audio that waits for one sync, in nanoseconds. The kernel takes
/// a backlog from the ring at the speed of memory, and the sync after it
/// would then take as long as the disk needs for all of it. Nothing can
/// interrupt a sync, so a recorder that should stop would run out of time
/// in it, and couldn't log what it still had in the ring.
const MOST_UNSYNCED_NANOSECONDS: u64 = 3 * SECOND;

/// How long the source may deliver nothing before the state says so, in
/// nanoseconds. PipeWire's longest cycle at 48 kHz is under a fifth of
/// this.
const SILENT_NANOSECONDS: u64 = SECOND;

/// How long to wait when nothing is due. Every event ends the wait, so
/// this only bounds the damage of one that was missed.
const IDLE: Duration = Duration::from_secs(60);

/// How long one turn may write, in nanoseconds. A disk that's slower than
/// the audio would otherwise keep a turn from ever ending, and nothing
/// would see that the recorder should stop.
const TURN_NANOSECONDS: u64 = SECOND / 4;

/// How long the recorder may write after it was told to stop, in
/// nanoseconds. The rest of the pod's grace period of 60 seconds is for
/// the write that is running at that moment, and for the last sync.
const STOP_NANOSECONDS: u64 = 30 * SECOND;

/// Whether the recorder was told to stop, and when.
#[derive(Clone, Default)]
pub struct Stop(Arc<OnceLock<u64>>);

impl Stop {
    /// `monotonic` is the time of the request, in nanoseconds.
    pub fn request(&self, monotonic: u64) {
        // Only the first request counts, because the kubelet counts from
        // there too.
        let _ = self.0.set(monotonic);
    }

    pub fn requested(&self) -> Option<u64> {
        self.0.get().copied()
    }
}

/// Moves blocks from the ring to the files, and publishes the state.
pub struct Recording<V: Volume, C: Fn() -> Now> {
    writer: Writer<V>,
    ring: Consumer,
    board: Board,
    /// The name of the source's node, for messages.
    node: String,
    clock: C,
    stop: Stop,
    /// The newest blocks and their samples. They wait here for the block
    /// after them, which can show that their clock readings are late.
    held: VecDeque<(Block, Vec<f32>)>,
    readings: Readings,
    /// The memory of samples that were written, for the next blocks.
    spare: Vec<Vec<f32>>,
    backlog: Backlog,
    last_block: Option<u64>,
    /// When the next sync is due, once a block is waiting for one.
    sync_at: Option<u64>,
    /// The length of the audio that waits for the next sync, in
    /// nanoseconds.
    unsynced: u64,
    published: Option<State>,
}

impl<V: Volume, C: Fn() -> Now> Recording<V, C> {
    pub fn new(
        writer: Writer<V>,
        ring: Consumer,
        board: Board,
        node: String,
        clock: C,
        stop: Stop,
    ) -> Self {
        Self {
            writer,
            ring,
            published: None,
            board,
            node,
            clock,
            stop,
            held: VecDeque::new(),
            readings: Readings::default(),
            spare: Vec::new(),
            backlog: Backlog::default(),
            last_block: None,
            sync_at: None,
            unsynced: 0,
        }
    }

    /// Waits until there's something for [`turn`](Self::turn) to do.
    pub fn wait(&self) {
        // A turn can end before the ring is empty.
        if !self.ring.is_empty() || self.stop.requested().is_some() {
            return;
        }
        let now = (self.clock)().monotonic;
        let silent_at = self
            .last_block
            .map(|at| at + SILENT_NANOSECONDS)
            .filter(|at| *at > now);
        let due = [silent_at, self.sync_at].into_iter().flatten().min();
        self.ring
            .wait(due.map_or(IDLE, |due| Duration::from_nanos(due.saturating_sub(now))));
    }

    /// Writes the blocks that have arrived, syncs when a sync is due, and
    /// publishes the state when it says something new.
    pub fn turn(&mut self, link: &Link) {
        self.board.begin_step();
        let ends_at = (self.clock)().monotonic + TURN_NANOSECONDS;
        while self.stop.requested().is_none() && (self.clock)().monotonic < ends_at {
            if !self.take_block() {
                break;
            }
        }
        if self.is_silent() && self.stop.requested().is_none() {
            self.write_held();
        }
        self.sync_if_due();
        // The writer reaches a loss only after everything that came before
        // it, which can take minutes on a slow disk. The ring knows now.
        let level = self.backlog.observe(&self.ring.fill());
        let waiting = self.waiting(link, level);
        self.publish(waiting, level);
        self.board.end_step();
    }

    /// Moves one block out of the ring, and writes the one before it.
    fn take_block(&mut self) -> bool {
        let mut samples = self.spare.pop().unwrap_or_default();
        let Some(block) = self.ring.pop(&mut samples) else {
            self.spare.push(samples);
            return false;
        };
        let held = self.held.iter_mut().map(|(block, _)| &mut block.arrival);
        if self
            .readings
            .settle(held, &block.arrival, block.sample_rate)
        {
            self.write_held();
        }
        self.held.push_back((block, samples));
        self.last_block = Some((self.clock)().monotonic);
        true
    }

    fn write_held(&mut self) {
        while let Some((block, samples)) = self.held.pop_front() {
            self.write(&block, &samples);
            self.readings.pass(&block.arrival);
            self.spare.push(samples);
        }
    }

    fn write(&mut self, block: &Block, samples: &[f32]) {
        // Every block reads the clock again, because a slow disk can make
        // each of them take long.
        let now = (self.clock)();
        self.writer
            .accept(&block.arrival, block.sample_rate, samples, now);
        self.board.begin_step();
        self.sync_at.get_or_insert(now.monotonic + SYNC_NANOSECONDS);
        self.unsynced +=
            u64::from(block.arrival.frames) * SECOND / u64::from(block.sample_rate.max(1));
        self.sync_if_due();
    }

    fn sync_if_due(&mut self) {
        let now = (self.clock)();
        if self.sync_at.is_some_and(|at| at <= now.monotonic)
            || self.unsynced >= MOST_UNSYNCED_NANOSECONDS
        {
            self.writer.sync(now);
            self.board.begin_step();
            self.sync_at = None;
            self.unsynced = 0;
        }
    }

    fn is_silent(&self) -> bool {
        let now = (self.clock)().monotonic;
        // A sync can take longer than this limit, and then the ring has what
        // arrived meanwhile.
        self.ring.is_empty()
            && self
                .last_block
                .is_some_and(|at| now >= at + SILENT_NANOSECONDS)
    }

    /// Why no audio is being saved, or `None` while it is.
    fn waiting(&self, link: &Link, level: Level) -> Option<(Reason, String)> {
        match link {
            Link::Waiting(wait, message) => Some(((*wait).into(), message.clone())),
            Link::SourceMissing(message) => Some((Reason::SignalLost, message.clone())),
            Link::Linked if self.is_silent() => Some((
                Reason::SignalLost,
                format!("No audio has arrived from {} for 1 second", self.node),
            )),
            Link::Linked if self.last_block.is_none() || !self.writer.has_started() => {
                Some((
                    Reason::Connecting,
                    format!("Waiting for the first audio from {}", self.node),
                ))
            }
            Link::Linked if level == Level::Dropping => Some((
                Reason::OutboxStalled,
                "The outbox is slower than the audio. The recorder's memory is full, and audio is being lost"
                    .into(),
            )),
            Link::Linked => None,
        }
    }

    /// Adds what a reader should know while the recorder still captures.
    fn warn(&self, mut state: State, level: Level) -> State {
        if let (true, Level::Behind, Some(rate)) = (state.capturing, level, state.sample_rate) {
            state.message = Some(format!(
                "The outbox is falling behind, and the recorder has memory for {} more seconds of audio",
                self.ring.fill().seconds_left(rate)
            ));
        }
        state
    }

    fn publish(&mut self, waiting: Option<(Reason, String)>, level: Level) {
        // The free space can take a network request to read, so this
        // compares with the last known one, and reads it only for a state
        // that a reader gets.
        if let Some(published) = &self.published {
            let free = published.outbox_free_bytes;
            let state = self.warn(self.writer.state(waiting.clone(), free), level);
            if !is_news(&state, published) {
                return;
            }
        }
        let state = self.warn(self.writer.state(waiting, self.writer.free_bytes()), level);
        self.board.publish(state.clone());
        self.published = Some(state);
    }

    /// Writes what the ring still has, for as long as there is time, and
    /// finishes the files. The capture must have ended before this.
    /// `message` tells a reader of the state why the recorder ends.
    pub fn finish(mut self, message: &str) -> io::Result<()> {
        self.board.begin_step();
        let asked_at = self.stop.requested();
        let stop_at = asked_at.unwrap_or_else(|| (self.clock)().monotonic) + STOP_NANOSECONDS;
        while (self.clock)().monotonic < stop_at && self.take_block() {}
        if (self.clock)().monotonic < stop_at {
            self.write_held();
        }
        // The rest becomes a gap, which takes no time to write.
        let mut skipped = 0;
        let mut samples = Vec::new();
        while let Some(block) = self
            .held
            .pop_front()
            .map(|(block, _)| block)
            .or_else(|| self.ring.pop(&mut samples))
        {
            self.writer
                .skip(&block.arrival, block.sample_rate, (self.clock)());
            skipped += 1;
        }
        if skipped > 0 {
            eprintln!(
                "recorder: the outbox was too slow, and {skipped} blocks of audio became a gap"
            );
        }
        self.writer.finish(self.ring.dropped_after_last())?;
        let stopped = Some((Reason::Stopped, message.to_owned()));
        self.board
            .publish(self.writer.state(stopped, self.writer.free_bytes()));
        self.board.end_step();
        Ok(())
    }
}

/// Whether a reader should get this state: something changed, or a
/// second of audio passed. A gap that grows with each block counts as
/// progress, like the audio.
fn is_news(state: &State, published: &State) -> bool {
    let second = u64::from(state.sample_rate.unwrap_or(u32::MAX));
    let grown = State {
        gap_frames: published.gap_frames,
        ..state.clone()
    };
    state.frames.saturating_sub(published.frames) >= second || grown.differs_from(published)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::capture::Wait;
    use crate::clock::{self, Arrival, Reading};
    use crate::gaps::Cause;
    use crate::gaps::uncovered;
    use crate::levels::Levels;
    use crate::outbox::Outbox;
    use crate::outbox::Position;
    use crate::ring::{Producer, ring};
    use crate::volume::limited::LimitedDisk;
    use crate::volume::{Disk, StoredFile};
    use crate::wav::{self, reader};
    use std::cell::Cell;
    use std::fs::File;
    use std::ops::Range;
    use std::path::Path;
    use std::rc::Rc;
    use std::time::Instant;
    use tempfile::TempDir;

    const RATE: u32 = 1000;
    const BLOCK: u32 = 100;

    /// A recording of one track, with a clock that the test moves.
    struct Rig<V: Volume, C: Fn() -> Now> {
        directory: TempDir,
        recording: Recording<V, C>,
        producer: Producer,
        board: Board,
        nanoseconds: Rc<Cell<u64>>,
        position: u64,
        stop: Stop,
    }

    fn rig<V: Volume>(volume: V) -> Rig<V, impl Fn() -> Now> {
        rig_with_clock(volume, Rc::new(Cell::new(SECOND)), 1000)
    }

    fn rig_with_clock<V: Volume>(
        volume: V,
        nanoseconds: Rc<Cell<u64>>,
        ring_samples: usize,
    ) -> Rig<V, impl Fn() -> Now> {
        let directory = tempfile::tempdir().unwrap();
        let outbox = Outbox::open(volume, directory.path(), &["kick.wav".into()]).unwrap();
        let writer = Writer::new(outbox, 1).unwrap();
        let (producer, consumer) = ring(ring_samples, Levels::new(1).meter()).unwrap();
        let board = Board::new(State::not_capturing(Reason::Connecting, "Starting"));
        let clock = {
            let nanoseconds = Rc::clone(&nanoseconds);
            move || Now {
                wall: "2026-12-21T19:15:00Z".parse().unwrap(),
                monotonic: nanoseconds.get(),
            }
        };
        let stop = Stop::default();
        let recording = Recording::new(
            writer,
            consumer,
            board.clone(),
            "mixer".into(),
            clock,
            stop.clone(),
        );
        Rig {
            directory,
            recording,
            producer,
            board,
            nanoseconds,
            position: 0,
            stop,
        }
    }

    impl<V: Volume, C: Fn() -> Now> Rig<V, C> {
        /// One block arrives after the time that it covers.
        fn block(&mut self) {
            self.nanoseconds.set(self.nanoseconds.get() + SECOND / 10);
            self.block_of(BLOCK, u64::from(BLOCK));
            self.position += u64::from(BLOCK);
        }

        /// A block arrives now, with the reading of a cycle that starts at
        /// the rig's position and is `duration` long.
        fn block_of(&mut self, frames: u32, duration: u64) {
            let arrival = Arrival {
                connection: 1,
                stream: 1,
                cookie: 9,
                reopened: clock::Cause::SignalLost,
                reading: Reading {
                    clock_id: 1,
                    discontinuity: false,
                    position: self.position,
                    duration,
                    rate: RATE,
                    nanoseconds: self.nanoseconds.get(),
                    overrun: 0,
                },
                frames,
                dropped: 0,
            };
            let samples = [0.5; 2 * BLOCK as usize];
            self.producer
                .push(arrival, RATE, |_| &samples[..frames as usize]);
        }

        /// Plays 40 cycles whose length changes from `before` to `after`
        /// frames at cycle 20, as PipeWire does it: each position is the one
        /// of the cycle before it plus that cycle's length. The time between
        /// two cycles is the length of the first one, or of the second one
        /// when the driver `waits_for_new` length. `seen` gives the cycle
        /// whose reading a block has, or `None` when it's lost. Returns the
        /// number of frames that were played.
        fn change_quantum(
            &mut self,
            (before, after): (u32, u32),
            waits_for_new: bool,
            seen: impl Fn(usize) -> Option<usize>,
        ) -> u64 {
            let length = |cycle| if cycle < 20 { before } else { after };
            let start = |cycle| {
                (0..cycle)
                    .map(|cycle| u64::from(length(cycle)))
                    .sum::<u64>()
            };
            for cycle in 0..40 {
                if let Some(seen) = seen(cycle) {
                    self.position = start(seen);
                    let elapsed = start(seen + usize::from(waits_for_new));
                    self.nanoseconds
                        .set(SECOND + elapsed * SECOND / u64::from(RATE));
                    self.block_of(length(cycle), u64::from(length(seen)));
                    self.turn();
                }
            }
            start(40)
        }

        fn turn(&mut self) -> State {
            self.recording.turn(&Link::Linked);
            self.board.current()
        }
    }

    #[test]
    fn a_reader_hears_of_the_first_audio_and_then_of_each_second() {
        let mut rig = rig(Disk);
        assert_eq!(rig.turn().reason, Some(Reason::Connecting));
        let mut heard = Vec::new();
        for _ in 0..25 {
            rig.block();
            heard.push(rig.turn().frames);
        }
        heard.dedup();
        assert_eq!(heard, [0, 100, 1100, 2100]);
        assert!(rig.board.current().capturing);
    }

    #[test]
    fn a_source_that_goes_quiet_is_a_lost_signal_until_it_returns() {
        let mut rig = rig(Disk);
        rig.block();
        rig.block();
        assert!(rig.turn().capturing);
        rig.nanoseconds.set(rig.nanoseconds.get() + SECOND);
        let state = rig.turn();
        assert_eq!(
            (state.capturing, state.reason),
            (false, Some(Reason::SignalLost))
        );
        // The last block before the silence is in the files too.
        assert_eq!(state.frames, 200);
        rig.block();
        assert!(rig.turn().capturing);
    }

    #[test]
    fn a_link_that_is_waiting_gives_its_own_reason() {
        let mut rig = rig(Disk);
        rig.block();
        rig.turn();
        let waiting = Link::Waiting(
            Wait::ChannelMissing { has: 2 },
            "mixer has 2 channels".into(),
        );
        rig.recording.turn(&waiting);
        let state = rig.board.current();
        assert_eq!(state.reason, Some(Reason::ChannelMissing));
        assert_eq!(state.message.as_deref(), Some("mixer has 2 channels"));
    }

    #[test]
    fn a_full_outbox_is_reported_once_a_second_with_the_space_that_is_left() {
        let disk = LimitedDisk::with_free(1000);
        let mut rig = rig(disk);
        let mut heard = Vec::new();
        for _ in 0..25 {
            rig.block();
            let state = rig.turn();
            heard.push((state.frames, state.reason));
        }
        heard.dedup();
        let full = Some(Reason::OutboxFull);
        assert_eq!(
            heard,
            [
                (0, Some(Reason::Connecting)),
                (100, None),
                (200, full),
                (1200, full),
                (2200, full)
            ]
        );
        let state = rig.board.current();
        let free = state.outbox_free_bytes.unwrap();
        let message = state.message.unwrap();
        assert!(
            message.starts_with(&format!("The outbox has {free} bytes free")),
            "{message}"
        );
    }

    #[test]
    fn the_header_counts_the_audio_two_seconds_after_it_arrives() {
        let mut rig = rig(Disk);
        let mut counted = Vec::new();
        rig.block();
        rig.turn();
        for _ in 0..21 {
            rig.block();
            rig.turn();
            counted.push(reader::read(&rig.directory.path().join("kick.wav")).data_bytes / 3);
        }
        assert_eq!((counted[19], counted[20]), (0, 2100));
    }

    #[test]
    fn the_end_saves_what_the_ring_still_has_and_counts_what_it_dropped() {
        let mut rig = rig(Disk);
        // The ring has space for 10 blocks.
        for _ in 0..12 {
            rig.block();
        }
        rig.recording.finish("Done").unwrap();
        let state = rig.board.current();
        assert_eq!((state.reason, state.frames), (Some(Reason::Stopped), 1200));
        assert_eq!((state.gaps, state.gap_frames), (1, 200));
        let kick = reader::read(&rig.directory.path().join("kick.wav"));
        assert_eq!(kick.data_bytes, 3600);
    }

    /// A disk on which every write takes some time.
    #[derive(Clone, Default)]
    struct SlowDisk {
        nanoseconds: Rc<Cell<u64>>,
        write_takes: Rc<Cell<u64>>,
        /// The bytes that were written since the last sync, and the most
        /// that there ever were.
        unsynced: Rc<Cell<u64>>,
        most_unsynced: Rc<Cell<u64>>,
        syncs: Rc<Cell<u32>>,
    }

    struct SlowFile {
        file: File,
        disk: SlowDisk,
    }

    impl Volume for SlowDisk {
        type File = SlowFile;

        fn open(&self, path: &Path) -> io::Result<SlowFile> {
            Ok(SlowFile {
                file: Disk.open(path)?,
                disk: self.clone(),
            })
        }

        fn free_bytes(&self, directory: &Path) -> io::Result<u64> {
            Disk.free_bytes(directory)
        }
    }

    impl StoredFile for SlowFile {
        fn read_part(&self, bytes: Range<u64>) -> io::Result<Vec<u8>> {
            self.file.read_part(bytes)
        }

        fn holes(&self, start: u64) -> Vec<Range<u64>> {
            self.file.holes(start)
        }

        fn put(&self, bytes: &[u8], offset: u64) -> io::Result<()> {
            let SlowDisk {
                nanoseconds,
                write_takes,
                unsynced,
                most_unsynced,
                syncs: _,
            } = &self.disk;
            nanoseconds.set(nanoseconds.get() + write_takes.get());
            unsynced.set(unsynced.get() + bytes.len() as u64);
            most_unsynced.set(most_unsynced.get().max(unsynced.get()));
            self.file.put(bytes, offset)
        }

        fn byte_len(&self) -> io::Result<u64> {
            self.file.byte_len()
        }

        fn resize(&self, bytes: u64) -> io::Result<()> {
            self.file.resize(bytes)
        }

        fn reserve(&self, bytes: u64) -> io::Result<()> {
            self.file.reserve(bytes)
        }

        fn begin_sync(&self) -> io::Result<()> {
            Ok(())
        }

        fn wait_for_contents(&self) -> io::Result<()> {
            Ok(())
        }

        fn sync(&self) -> io::Result<()> {
            self.disk.unsynced.set(0);
            self.disk.syncs.set(self.disk.syncs.get() + 1);
            self.file.sync()
        }
    }

    #[test]
    fn a_backlog_is_synced_in_parts_so_no_sync_takes_long() {
        let disk = SlowDisk::default();
        let mut rig = rig_with_clock(disk.clone(), Rc::clone(&disk.nanoseconds), 20_000);
        // A slow sync just ended, and 20 seconds of audio arrived meanwhile.
        for _ in 0..200 {
            rig.block();
        }
        rig.stop.request(rig.nanoseconds.get());
        rig.recording.finish("Done").unwrap();
        assert_eq!(rig.board.current().frames, 20_000);
        let most = disk.most_unsynced.get();
        assert!(
            most < 4 * u64::from(RATE) * 3,
            "wrote {most} bytes without a sync"
        );
    }

    #[test]
    fn the_end_syncs_each_file_once_because_a_sync_can_take_long() {
        let disk = SlowDisk::default();
        let mut rig = rig_with_clock(disk.clone(), Rc::clone(&disk.nanoseconds), 1000);
        for _ in 0..3 {
            rig.block();
            rig.turn();
        }
        disk.syncs.set(0);
        rig.recording.finish("Done").unwrap();
        // The track and the position.
        assert_eq!(disk.syncs.get(), 2);
    }

    /// A rig that has saved one block and has 10 more in its ring, and
    /// from now on each write takes this long.
    fn slow_rig(write_takes: u64) -> Rig<SlowDisk, impl Fn() -> Now> {
        let disk = SlowDisk {
            nanoseconds: Rc::new(Cell::new(SECOND)),
            ..SlowDisk::default()
        };
        let mut rig = rig_with_clock(disk.clone(), Rc::clone(&disk.nanoseconds), 1000);
        rig.block();
        rig.turn();
        for _ in 0..10 {
            rig.block();
        }
        disk.write_takes.set(write_takes);
        rig
    }

    #[test]
    fn a_turn_on_a_slow_disk_ends_before_the_ring_is_empty() {
        let mut rig = slow_rig(SECOND / 10);
        rig.turn();
        assert!(!rig.recording.ring.is_empty());
        // The next turn doesn't wait for another block.
        let before = Instant::now();
        rig.recording.wait();
        assert!(before.elapsed() < IDLE / 2);
    }

    #[test]
    fn a_turn_writes_nothing_more_once_the_recorder_should_stop() {
        let mut rig = slow_rig(0);
        rig.stop.request(rig.nanoseconds.get());
        assert_eq!(rig.turn().frames, 0);
    }

    #[test]
    fn audio_that_there_is_no_time_to_write_becomes_a_gap_at_the_end() {
        let rig = slow_rig(10 * SECOND);
        rig.stop.request(rig.nanoseconds.get());
        rig.recording.finish("Done").unwrap();
        let state = rig.board.current();
        // The first block needs a header, a position, a line in the log, and
        // its own write. That's more than 30 seconds, so there is no time
        // for the other 10 blocks.
        assert_eq!((state.reason, state.frames), (Some(Reason::Stopped), 1100));
        assert_eq!((state.gaps, state.gap_frames), (1, 1000));
        let kick = reader::samples(&rig.directory.path().join("kick.wav"));
        let silent = kick.iter().filter(|sample| **sample == 0).count();
        assert_eq!((kick.len(), silent as u64), (1100, state.gap_frames));
    }

    #[test]
    fn a_clock_that_was_read_one_cycle_late_adds_no_time() {
        let mut rig = rig(Disk);
        for cycle in 0..100 {
            // Every tenth block comes after the driver has started the next
            // cycle, so it has the same reading as the block after it.
            let seen = if cycle % 10 == 5 { cycle + 1 } else { cycle };
            rig.position = seen * u64::from(BLOCK);
            rig.nanoseconds.set(SECOND + seen * SECOND / 10);
            rig.block();
            rig.turn();
        }
        rig.recording.finish("Done").unwrap();
        let state = rig.board.current();
        assert_eq!((state.frames, state.gaps), (10_000, 0));
    }

    /// Puts `blocks` blocks in a ring that holds 20 seconds, behind a disk
    /// on which each write takes longer than a turn.
    fn rig_with_backlog(blocks: usize) -> (Rig<SlowDisk, impl Fn() -> Now>, SlowDisk) {
        let disk = SlowDisk::default();
        let mut rig = rig_with_clock(disk.clone(), Rc::clone(&disk.nanoseconds), 20_000);
        for _ in 0..2 {
            rig.block();
            rig.turn();
        }
        for _ in 0..blocks {
            rig.block();
        }
        disk.write_takes.set(SECOND / 2);
        (rig, disk)
    }

    #[test]
    fn a_disk_that_falls_behind_is_reported_before_anything_is_lost() {
        let (mut rig, disk) = rig_with_backlog(121);
        let state = rig.turn();
        assert_eq!((state.capturing, state.reason), (true, None));
        let message = state.message.unwrap();
        assert!(message.contains("8 more seconds"), "got {message:?}");

        disk.write_takes.set(0);
        let state = rig.turn();
        assert_eq!((state.capturing, state.message), (true, None));
    }

    #[test]
    fn audio_that_is_being_dropped_is_reported_before_the_writer_gets_there() {
        let (mut rig, disk) = rig_with_backlog(210);
        let played_until = rig.nanoseconds.get();
        for _ in 0..3 {
            let state = rig.turn();
            assert_eq!(
                (state.capturing, state.reason, state.gaps),
                (false, Some(Reason::OutboxStalled), 0)
            );
        }
        disk.write_takes.set(0);
        rig.turn();
        // The interface goes on where it was.
        rig.nanoseconds.set(played_until);
        rig.block();
        rig.block();
        let state = rig.turn();
        assert_eq!((state.capturing, state.message), (true, None));
        assert_eq!((state.gaps, state.gap_frames), (1, 1000));
    }

    #[test]
    fn a_run_of_late_clock_readings_adds_no_time() {
        for run in 1..=6 {
            let mut rig = rig(Disk);
            for cycle in 0..100 {
                // From cycle 15 on, `run` blocks have the reading of the
                // cycle after theirs.
                let seen = if (15..15 + run).contains(&cycle) {
                    cycle + 1
                } else {
                    cycle
                };
                rig.position = seen * u64::from(BLOCK);
                rig.nanoseconds.set(SECOND + seen * SECOND / 10);
                rig.block();
                rig.turn();
            }
            rig.recording.finish("Done").unwrap();
            let state = rig.board.current();
            assert_eq!((state.frames, state.gaps), (10_000, 0), "{run} in a row");
        }
    }

    #[test]
    fn a_missing_cycle_is_a_gap_whose_length_is_not_certain() {
        let mut rig = rig(Disk);
        for cycle in 0..100 {
            if cycle == 15 {
                rig.position += u64::from(BLOCK);
                rig.nanoseconds.set(rig.nanoseconds.get() + SECOND / 10);
            }
            rig.block();
            rig.turn();
        }
        let directory = rig.directory;
        rig.recording.finish("Done").unwrap();
        let outbox = Outbox::open(Disk, directory.path(), &["kick.wav".into()]).unwrap();
        let gap = outbox.log().gaps()[0];
        assert_eq!(
            (gap.offset, gap.frames, gap.cause, gap.exact),
            (1500, 100, Cause::ClockJumped, false)
        );
        assert_eq!(outbox.frames(), 10_100);
    }

    #[test]
    fn a_late_clock_reading_at_a_change_of_the_quantum_adds_no_time() {
        let changes = [(100, 50), (50, 100), (200, 10), (10, 200)];
        for (change, waits) in changes
            .into_iter()
            .flat_map(|change| [(change, false), (change, true)])
        {
            for (first, run) in [(19, 1), (18, 2), (17, 3), (18, 4), (20, 1), (21, 1)] {
                let mut rig = rig(Disk);
                let played = rig.change_quantum(change, waits, |cycle| {
                    let late = (first..first + run).contains(&cycle);
                    Some(if late { cycle + 1 } else { cycle })
                });
                rig.recording.finish("Done").unwrap();
                let state = rig.board.current();
                assert_eq!(
                    (state.frames, state.gaps),
                    (played, 0),
                    "{run} late readings from cycle {first}, and a change of {change:?}"
                );
            }
        }
    }

    #[test]
    fn a_cycle_that_is_lost_at_a_change_of_the_quantum_is_a_gap() {
        for (lost, frames) in [(18, 100), (19, 100), (20, 50), (21, 50)] {
            let mut rig = rig(Disk);
            let played =
                rig.change_quantum((100, 50), false, |cycle| (cycle != lost).then_some(cycle));
            rig.recording.finish("Done").unwrap();
            let state = rig.board.current();
            assert_eq!(
                (state.frames, state.gaps, state.gap_frames),
                (played, 1, frames),
                "without cycle {lost}"
            );
        }
    }

    #[test]
    fn a_first_block_with_a_late_reading_at_a_change_of_the_quantum_adds_no_time() {
        let mut rig = rig(Disk);
        let mut samples = 0;
        // The block of 100 frames has the reading of the cycle of 50 after it.
        for (frames, position) in [(100, 100), (50, 100), (50, 150), (50, 200)] {
            rig.nanoseconds.set(SECOND + position * SECOND / 1000);
            rig.position = position;
            rig.block_of(frames, 50);
            rig.turn();
            samples += u64::from(frames);
        }
        rig.recording.finish("Done").unwrap();
        let state = rig.board.current();
        assert_eq!((state.frames, state.gaps), (samples, 0));
    }

    /// A sync takes longer than the ring has space for. The files then have
    /// audio, a long gap, and new audio, and none of it is synced.
    #[test]
    fn audio_that_a_power_loss_took_before_a_long_gap_is_a_gap_too() {
        // The ring has space for 2.5 seconds.
        let mut rig = rig_with_clock(Disk, Rc::new(Cell::new(SECOND)), 2500);
        rig.block();
        rig.turn();
        while rig.recording.sync_at.is_some() {
            rig.block();
            rig.turn();
        }
        for _ in 0..180 {
            rig.block();
        }
        for _ in 0..3 {
            rig.turn();
            rig.block();
        }
        rig.turn();
        let position = std::fs::read(rig.directory.path().join("position.json")).unwrap();
        let saved = serde_json::from_slice::<Position>(&position)
            .unwrap()
            .frames;

        // The disk has the new length, and of the new audio only the last block.
        let kick = Disk.open(&rig.directory.path().join("kick.wav")).unwrap();
        let end = kick.byte_len().unwrap();
        let last = end / 4096 * 4096;
        let block = kick.read_part(last..end).unwrap();
        kick.resize(wav::file_bytes(saved)).unwrap();
        kick.put(&block, last).unwrap();

        let outbox = Outbox::open(Disk, rig.directory.path(), &["kick.wav".into()]).unwrap();
        assert!(outbox.frames() - saved > 10 * u64::from(RATE));
        let lost = saved..wav::frames_in(last);
        assert_eq!(uncovered(lost, outbox.log().gaps()), []);
    }
}
