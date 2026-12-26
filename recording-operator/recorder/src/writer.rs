//! Turns the blocks from PipeWire into the files of a session.
//!
//! The writer keeps one timeline that every track shares. Each block, and
//! each loss, moves the end of the timeline forward. So a sound has the
//! same offset in every file, and its offset stays the time at which it
//! was played.

use std::io;

use jiff::Timestamp;

use crate::beside::{Anchor, Beside, Saved};
use crate::clock::{Arrival, Detector, Loss};
use crate::gaps::{self, Cause, Gap, Start, uncovered};
use crate::outbox::{Outbox, later};
use crate::samples::{SAMPLE_BYTES, encode};
use crate::state::{Reason, State};
use crate::volume::Volume;

/// How long to wait before trying a failed outbox again, in nanoseconds
/// of the monotonic clock. A filesystem sends no event when space
/// returns, so the writer has to ask.
const RETRY_NANOSECONDS: u64 = 1_000_000_000;

/// The free space that a full outbox needs before the recording resumes,
/// as seconds of audio on every track. Without it, a few bytes that
/// another program frees would each save a moment of audio between two
/// gaps.
const RESUME_SECONDS: u64 = 10;

/// The longest silence that stands for the time without a recorder, in
/// seconds. That time comes from the machine's clock, which can jump ahead
/// by years, as when it was wrong until the machine reached a time server.
/// The files would then grow past the limit of the filesystem, and neither a
/// recorder nor the archive could open them again.
///
/// A gap of this length says that the audio after it doesn't follow the
/// clock, and the markers then keep the nominal rate.
pub const MOST_STOPPED_SECONDS: u64 = 24 * 3600;

/// A moment on both clocks.
#[derive(Clone, Copy, Debug)]
pub struct Now {
    pub wall: Timestamp,
    /// `CLOCK_MONOTONIC`, in nanoseconds.
    pub monotonic: u64,
}

impl Now {
    /// The time that the wall clock showed at a moment of the monotonic
    /// clock.
    fn wall_at(&self, monotonic: u64) -> Timestamp {
        let ago = i128::from(self.monotonic) - i128::from(monotonic);
        Timestamp::from_nanosecond(self.wall.as_nanosecond() - ago).unwrap_or(self.wall)
    }
}

/// Why the outbox isn't being written.
#[derive(Clone, Debug, PartialEq)]
struct Fault {
    cause: Cause,
    message: String,
    retry_at: u64,
}

pub struct Writer<V: Volume> {
    outbox: Outbox<V>,
    tracks: usize,
    detector: Detector,
    /// The end of the timeline, in frames. Losses that the log doesn't
    /// have yet can put it past the end of the files.
    end: u64,
    /// The losses that the log doesn't have yet.
    unlogged: Vec<Gap>,
    /// The part of the files that the storage has.
    synced: u64,
    /// The time at which the audio in the files ends.
    saved_until: Option<Timestamp>,
    /// The time at which the timeline ends. This is the end of the last
    /// block, whether it was saved or not.
    ends_at: Option<Timestamp>,
    /// An earlier process recorded the files so far, and no audio has
    /// arrived since.
    resuming: bool,
    fault: Option<Fault>,
    encoded: Vec<Vec<u8>>,
    /// Who hears of each block that was saved. It never blocks or fails.
    beside: Option<Beside>,
}

impl<V: Volume> Writer<V> {
    pub fn new(outbox: Outbox<V>, tracks: usize) -> io::Result<Self> {
        let saved_until = outbox.saved_until()?;
        Ok(Self {
            tracks,
            detector: Detector::default(),
            end: outbox.frames(),
            unlogged: Vec::new(),
            synced: outbox.frames(),
            resuming: saved_until.is_some(),
            saved_until,
            ends_at: saved_until,
            fault: None,
            encoded: vec![Vec::new(); tracks],
            outbox,
            beside: None,
        })
    }

    /// Tells `beside` of the files as they are, and of each block after that.
    pub fn telling(mut self, beside: Beside) -> Self {
        beside.begin(self.end, self.sample_rate(), self.outbox.log().gaps());
        self.beside = Some(beside);
        self
    }

    /// The sample rate of the session's files, once it has any.
    pub fn sample_rate(&self) -> Option<u32> {
        self.outbox.log().start().map(|start| start.sample_rate)
    }

    /// Takes one block. `samples` has the frames of the first track, then
    /// the frames of the second, and so on.
    pub fn accept(&mut self, arrival: &Arrival, block_rate: u32, samples: &[f32], now: Now) {
        let sample_rate = self.sample_rate().unwrap_or(block_rate);
        let (frames, block_start) = self.follow(arrival, block_rate, now);
        if block_rate != sample_rate {
            // The files have one rate for the whole session. The client
            // opens another stream at that rate, so this doesn't last.
            self.lose(Loss {
                cause: Cause::ClockChanged,
                frames,
                exact: false,
            });
            return;
        }

        if self.can_try(now) {
            match self.save(arrival.frames, sample_rate, samples, block_start) {
                Ok(()) => {
                    self.saved_until = self.ends_at;
                    if let Some(beside) = &self.beside {
                        beside.saved(Saved {
                            anchor: Anchor {
                                at: arrival.reading.nanoseconds,
                                frame: self.end,
                                sample_rate,
                            },
                            frames: arrival.frames as usize,
                            samples,
                        });
                    }
                    // A write only reaches the kernel's memory, and a disk
                    // that fails every sync still accepts it. So after an
                    // error, one block has to reach the storage before the
                    // recorder says that it captures again.
                    if self.fault.is_some() && self.sync(now) {
                        self.fault = None;
                    }
                    return;
                }
                Err(error) => self.fail(&error, now),
            }
        }
        // The block couldn't be saved, so it's a gap of a known length.
        if let Some(fault) = &self.fault {
            self.lose(Loss {
                cause: fault.cause,
                frames,
                exact: true,
            });
        }
    }

    /// Counts one block as lost, because there is no time left to write
    /// it.
    pub fn skip(&mut self, arrival: &Arrival, block_rate: u32, now: Now) {
        let (frames, _) = self.follow(arrival, block_rate, now);
        self.lose(Loss {
            cause: Cause::RecorderBehind,
            frames,
            exact: self.sample_rate() == Some(block_rate),
        });
    }

    /// Counts what is missing before a block. Returns the block's length
    /// in frames of the files, and the time of its first frame.
    fn follow(&mut self, arrival: &Arrival, block_rate: u32, now: Now) -> (u64, Timestamp) {
        let sample_rate = self.sample_rate().unwrap_or(block_rate);
        let convert = |frames: u64| frames * u64::from(sample_rate) / u64::from(block_rate);
        let frames = convert(u64::from(arrival.frames));
        // A cycle starts when its audio has been captured, so the block
        // ends at the time of its reading.
        let block_end = now.wall_at(arrival.reading.nanoseconds);
        let block_start = later(block_end, -i128::from(frames), sample_rate);

        let arrival = Arrival {
            frames: frames as u32,
            dropped: convert(arrival.dropped),
            ..*arrival
        };
        for loss in self.detector.observe(&arrival, sample_rate) {
            self.lose(loss);
        }
        if let (true, Some(saved_until)) = (self.resuming, self.saved_until) {
            self.resuming = false;
            let stopped = block_start.as_nanosecond() - saved_until.as_nanosecond();
            let frames = stopped * i128::from(sample_rate) / 1_000_000_000;
            let most = MOST_STOPPED_SECONDS * u64::from(sample_rate);
            self.lose(Loss {
                cause: Cause::RecorderStopped,
                // A clock that moved backward counts as no time.
                frames: frames.clamp(0, i128::from(most)) as u64,
                exact: false,
            });
        }
        self.ends_at = Some(block_end);
        (frames, block_start)
    }

    fn save(
        &mut self,
        frames: u32,
        sample_rate: u32,
        samples: &[f32],
        block_start: Timestamp,
    ) -> io::Result<()> {
        if self.sample_rate().is_none() {
            self.outbox.start(Start {
                started_at: block_start,
                sample_rate,
            })?;
        }
        if !self.unlogged.is_empty() {
            self.outbox.log_gaps(&self.unlogged)?;
            self.unlogged.clear();
        }
        let frames = frames as usize;
        for (track, encoded) in self.encoded.iter_mut().enumerate() {
            encode(&samples[track * frames..(track + 1) * frames], encoded);
        }
        self.outbox.write(self.end, frames as u64, &self.encoded)?;
        self.end += frames as u64;
        Ok(())
    }

    /// Moves the end of the timeline over audio that is missing. Before
    /// the session's first saved audio there is no timeline, and nothing
    /// to count.
    fn lose(&mut self, loss: Loss) {
        if self.sample_rate().is_none() {
            return;
        }
        let gap = Gap {
            offset: self.end,
            frames: loss.frames,
            cause: loss.cause,
            exact: loss.exact,
        };
        self.end = gap.end();
        // A full outbox loses one block after another, and that is one
        // gap.
        let waiting = self.unlogged.len();
        match self.unlogged.last_mut() {
            Some(last)
                if last.end() == gap.offset
                    && (last.cause, last.exact) == (gap.cause, gap.exact) =>
            {
                last.frames += gap.frames;
            }
            // Many losses of different kinds become one estimate, because
            // the log must have space for all of them.
            Some(last) if waiting >= gaps::MOST_WAITING && last.end() == gap.offset => {
                last.frames += gap.frames;
                last.exact = false;
            }
            _ => self.unlogged.push(gap),
        }
    }

    fn fail(&mut self, error: &io::Error, now: Now) {
        self.fault = Some(Fault {
            cause: cause_of(error),
            message: error.to_string(),
            retry_at: now.monotonic + RETRY_NANOSECONDS,
        });
    }

    /// Whether to write the next block, which is always true unless an
    /// earlier write failed.
    fn can_try(&mut self, now: Now) -> bool {
        let needed = self.bytes_to_resume();
        let Some(fault) = &mut self.fault else {
            return true;
        };
        if now.monotonic < fault.retry_at {
            return false;
        }
        fault.retry_at = now.monotonic + RETRY_NANOSECONDS;
        fault.cause != Cause::OutboxFull
            || self.outbox.free_bytes().is_ok_and(|free| free >= needed)
    }

    fn bytes_to_resume(&self) -> u64 {
        // A full outbox before the first audio leaves no rate to read.
        let rate = u64::from(self.sample_rate().unwrap_or(48_000));
        RESUME_SECONDS * rate * SAMPLE_BYTES * self.tracks as u64
    }

    /// Writes the headers, and returns when the storage has the audio.
    /// Returns false when that failed, and the audio is lost.
    pub fn sync(&mut self, now: Now) -> bool {
        let Some(saved_until) = self.saved_until else {
            return true;
        };
        if self.synced == self.outbox.frames() {
            return true;
        }
        match self.outbox.sync(saved_until) {
            Ok(()) => {
                self.synced = self.outbox.frames();
                if let Some(beside) = &self.beside {
                    beside.synced();
                }
            }
            Err(error) => {
                self.fail(&error, now);
                self.lose_unsynced(cause_of(&error));
                return false;
            }
        }
        true
    }

    /// Counts the audio since the last sync as lost.
    ///
    /// After a sync fails, Linux marks the pages that it couldn't write
    /// as clean, so a second sync succeeds without the data. Some
    /// filesystems, such as NFS, report a full disk only here. The files
    /// go back to what the storage has, and the next block after the gap
    /// lands at its own offset.
    fn lose_unsynced(&mut self, cause: Cause) {
        let lost = uncovered(self.synced..self.outbox.frames(), self.outbox.log().gaps());
        for part in lost.into_iter().rev() {
            self.unlogged.insert(
                0,
                Gap {
                    offset: part.start,
                    frames: part.end - part.start,
                    cause,
                    exact: true,
                },
            );
        }
        self.outbox.cut(self.synced);
        if let Some(beside) = &self.beside {
            beside.cut();
        }
    }

    /// Finishes the files. `dropped` is the number of frames that arrived
    /// after the last block and didn't fit in the ring.
    pub fn finish(&mut self, dropped: u64) -> io::Result<()> {
        if dropped > 0 {
            self.lose(Loss {
                cause: Cause::RecorderBehind,
                frames: dropped,
                exact: true,
            });
        }
        if let (Some(ends_at), Some(rate)) = (self.ends_at, self.sample_rate()) {
            // The files end with the last block, which can have come long
            // before the recorder stops. With the time of now, the next
            // recorder would miss what is between the two.
            let ends_at = later(ends_at, i128::from(dropped), rate);
            // This has to come before the last sync of the audio. When that
            // fails, the disk may refuse the gap log too. The files are then
            // shorter than this position, and whoever opens them next logs
            // the gap. An error here changes nothing: the audio and the log
            // can still succeed.
            let _ = self.outbox.save_position(self.end, ends_at);
        }
        let logged = self.log_the_rest();
        let saved = self.save_the_end();
        if let Err(error) = &saved {
            // The files must not keep audio that the storage may not have,
            // because the archive's own sync would succeed without it.
            self.lose_unsynced(cause_of(error));
            if self.log_the_rest().is_ok() {
                // When this fails, the next one to open the files gives them
                // the length that the log says.
                let _ = self.save_the_end();
            }
        }
        logged.and(saved)?;
        self.fault = None;
        Ok(())
    }

    /// Gives the files the length of the timeline, and returns when the
    /// storage has them.
    fn save_the_end(&mut self) -> io::Result<()> {
        // Without the log, the files end with the audio that they have, and
        // that audio is still worth a sync.
        if self.unlogged.is_empty() && self.end > self.outbox.frames() {
            self.outbox.set_frames(self.end)?;
        }
        // The padding goes first, so that one sync covers everything. On a
        // slow disk, another one could outlast the pod's grace period.
        self.outbox.pad()?;
        self.outbox.sync_audio()
    }

    /// Logs every loss that the log doesn't have yet. When they don't fit,
    /// one gap covers all of them.
    fn log_the_rest(&mut self) -> io::Result<()> {
        let (Some(first), Some(last)) = (self.unlogged.first(), self.unlogged.last()) else {
            return Ok(());
        };
        // There is no audio after the first of them. A gap that was logged
        // before a sync failed can lie in between, and is then in both.
        let all = Gap {
            offset: first.offset,
            frames: self.end - first.offset,
            cause: last.cause,
            exact: false,
        };
        self.outbox
            .log_gaps(&self.unlogged)
            .or_else(|_| self.outbox.log_last_gap(all))?;
        self.unlogged.clear();
        Ok(())
    }

    /// The space that is left for the session's audio, or `None` when the
    /// outbox can't be read.
    pub fn free_bytes(&self) -> Option<u64> {
        self.outbox.free_bytes().ok()
    }

    /// The state of the session. `waiting` says why no audio arrives, and
    /// is `None` while it does. `free` is what
    /// [`free_bytes`](Self::free_bytes) returned.
    pub fn state(&self, waiting: Option<(Reason, String)>, free: Option<u64>) -> State {
        let fault = self.fault.as_ref().map(|fault| {
            if fault.cause == Cause::OutboxFull {
                let message = format!(
                    "The outbox has {} bytes free, and recording resumes when it has {}: {}",
                    free.unwrap_or(0),
                    self.bytes_to_resume(),
                    fault.message
                );
                (Reason::OutboxFull, message)
            } else {
                let message = format!(
                    "Writing to the outbox failed, and the recorder tries again every second: {}",
                    fault.message
                );
                (Reason::OutboxFailed, message)
            }
        });
        let (reason, message) = fault.or(waiting).unzip();
        let start = self.outbox.log().start();
        let gaps = || self.outbox.log().gaps().iter().chain(&self.unlogged);
        State {
            capturing: reason.is_none(),
            reason,
            message,
            started_at: start.map(|start| start.started_at),
            frames: self.end,
            sample_rate: start.map(|start| start.sample_rate),
            gaps: gaps().count() as u64,
            gap_frames: gaps().map(|gap| gap.frames).sum(),
            outbox_free_bytes: free,
            notes: None,
        }
    }
}

/// The cause of a gap that an error of the outbox made.
fn cause_of(error: &io::Error) -> Cause {
    match error.kind() {
        io::ErrorKind::StorageFull | io::ErrorKind::QuotaExceeded => Cause::OutboxFull,
        _ => Cause::OutboxFailed,
    }
}

#[cfg(test)]
mod tests;
