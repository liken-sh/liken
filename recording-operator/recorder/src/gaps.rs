//! The gap log, `gaps.jsonl`, which is a record of the session beside
//! its audio: when the audio starts, and each place where silence stands
//! for audio that is missing.

use std::fs;
use std::io;
use std::ops::Range;
use std::path::Path;

use jiff::Timestamp;
use rustix::io::Errno;
use serde::{Deserialize, Serialize};

use crate::clock;
use crate::volume::StoredFile;

/// The name of the gap log in the session's outbox directory.
pub const FILE_NAME: &str = "gaps.jsonl";

/// The space that the log keeps for itself, in bytes. The last gap of a
/// session is often one that a full outbox caused, and logging it must
/// not need space that the outbox doesn't have.
const RESERVED_BYTES: u64 = 64 * 1024;

/// More than the longest line of a gap, in bytes. The log keeps this much
/// of its space for [`Log::append_last`].
const LINE_BYTES: u64 = 128;

/// The most gaps that can wait for one [`Log::append`], so that all of
/// them fit in the reserved space.
pub const MOST_WAITING: usize = 500;

/// Why audio is missing.
#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Cause {
    /// PipeWire's clock jumped, or PipeWire marked a discontinuity.
    ClockJumped,
    /// The sound card's buffer filled before PipeWire read it.
    Overrun,
    /// The outbox was so slow that the recorder's own buffer filled, or
    /// that the recorder had to stop before it wrote everything.
    RecorderBehind,
    /// The interface delivered no audio, as when it's switched off, or
    /// the recorder lost its link to it.
    SignalLost,
    /// The connection to PipeWire ended.
    ConnectionLost,
    /// Another clock took over PipeWire's graph, or the graph changed its
    /// sample rate.
    ClockChanged,
    /// The outbox had no space left, or only what another session needs.
    OutboxFull,
    /// The outbox failed a write for another reason.
    OutboxFailed,
    /// The recorder itself wasn't running.
    RecorderStopped,
}

impl From<clock::Cause> for Cause {
    fn from(cause: clock::Cause) -> Self {
        match cause {
            clock::Cause::ClockJumped => Self::ClockJumped,
            clock::Cause::Overrun => Self::Overrun,
            clock::Cause::Behind => Self::RecorderBehind,
            clock::Cause::SignalLost => Self::SignalLost,
            clock::Cause::ConnectionLost => Self::ConnectionLost,
            clock::Cause::ClockChanged => Self::ClockChanged,
        }
    }
}

/// A stretch of silence that stands for missing audio.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Gap {
    /// Where the silence starts, in frames from the start of every
    /// track.
    pub offset: u64,
    pub frames: u64,
    pub cause: Cause,
    /// False when the length is an estimate.
    pub exact: bool,
}

impl Gap {
    pub fn end(&self) -> u64 {
        self.offset + self.frames
    }

    /// Whether the length is a time of the machine's clock, which the
    /// recorder turned into frames at the nominal rate. The other lengths
    /// are a number of frames that the sound card played.
    ///
    /// For these causes, the detector measures how long no audio came
    /// (`Losses::add_lead` in clock.rs of the crate `hearing`), and the writer measures how long no
    /// recorder ran. Such a length is never exact. The detector also uses
    /// `ClockJumped` for one cycle that may be missing, and while PipeWire
    /// resamples, and `ClockChanged` stands for blocks of another rate too.
    /// Those are frames of the card, and nothing in the log tells them from
    /// the others. The mistake is the drift during the gap, which is
    /// a millisecond for ten seconds at 100 ppm.
    pub fn is_a_time(&self) -> bool {
        !self.exact
            && match self.cause {
                Cause::ClockJumped
                | Cause::Overrun
                | Cause::SignalLost
                | Cause::ConnectionLost
                | Cause::ClockChanged
                | Cause::RecorderStopped => true,
                Cause::RecorderBehind | Cause::OutboxFull | Cause::OutboxFailed => false,
            }
    }
}

/// The start of a session's audio.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Start {
    /// The time of the first frame.
    pub started_at: Timestamp,
    pub sample_rate: u32,
    /// The first block on PipeWire's clock, so that another recorder can
    /// start its files at the same frame. Absent when PipeWire resampled the
    /// block, and unless the session file has `logClock`. A recorder from
    /// before this field can't read a log that has it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub clock: Option<Clock>,
}

/// A moment on the clock of a PipeWire graph.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Clock {
    /// The clock of the graph's driver. Another daemon can give the same
    /// number to another clock.
    pub id: u32,
    /// The number that PipeWire's daemon chose when it started.
    pub cookie: u32,
    /// In frames at the sample rate of the session.
    pub position: u64,
    /// The same moment on `CLOCK_MONOTONIC`, in nanoseconds.
    pub nanoseconds: u64,
}

/// Reads the start and the gaps of a session from a log that another process
/// writes. Returns `None` until the log has a whole start. It changes nothing
/// in the file, which only the process with the session's lock may do.
pub fn read(path: &Path) -> io::Result<Option<(Start, Vec<Gap>)>> {
    let contents = match fs::read(path) {
        Ok(contents) => contents,
        Err(error) if error.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(error),
    };
    // Another writer's append can be on its way, and has no newline or
    // zeros for its bytes until then.
    let mut lines = contents
        .split_inclusive(|byte| *byte == b'\n')
        .filter(|line| line.ends_with(b"\n"))
        .map_while(|line| serde_json::from_slice(line).ok());
    let Some(Line::Start(start)) = lines.next() else {
        return Ok(None);
    };
    let gaps = lines.filter_map(|line| match line {
        Line::Gap(gap) => Some(gap),
        Line::Start(_) => None,
    });
    Ok(Some((start, gaps.collect())))
}

/// One line of the log.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Line {
    Start(Start),
    Gap(Gap),
}

/// The open log, and what it says.
#[derive(Debug)]
pub struct Log<F> {
    file: F,
    bytes: u64,
    /// The part of the file for which there is space, in bytes from its
    /// start.
    reserved: u64,
    start: Option<Start>,
    gaps: Vec<Gap>,
}

impl<F: StoredFile> Log<F> {
    /// Reads the log, and removes a last line that a crash cut short.
    pub fn open(file: F) -> io::Result<Self> {
        let contents = file.read_all()?;
        let mut log = Self {
            file,
            bytes: 0,
            reserved: 0,
            start: None,
            gaps: Vec::new(),
        };
        let mut lines = contents.split_inclusive(|byte| *byte == b'\n').peekable();
        while let Some(line) = lines.next() {
            match serde_json::from_slice::<Line>(line) {
                Ok(parsed) if line.ends_with(b"\n") => {
                    log.bytes += line.len() as u64;
                    log.keep(parsed);
                }
                // An append that never finished has no newline, or has
                // zeros where its bytes were still on the way to the disk.
                _ if lines.peek().is_none() => log.file.resize(log.bytes)?,
                Ok(_) => unreachable!("only the last line can end without a newline"),
                Err(error) => {
                    return Err(io::Error::new(
                        io::ErrorKind::InvalidData,
                        format!("{FILE_NAME}: byte {}: {error}", log.bytes),
                    ));
                }
            }
        }
        // A full outbox can still be read, and it can get space later.
        let _ = log.reserve(log.bytes);
        Ok(log)
    }

    /// Makes sure that the file has space for `bytes` and one more line,
    /// and better for many more.
    fn reserve(&mut self, bytes: u64) -> io::Result<()> {
        for more in [RESERVED_BYTES, LINE_BYTES] {
            if self.reserved >= bytes + more {
                return Ok(());
            }
            match self.file.reserve(bytes + more) {
                Ok(()) => {
                    self.reserved = bytes + more;
                    return Ok(());
                }
                Err(error)
                    if matches!(
                        error.kind(),
                        io::ErrorKind::StorageFull | io::ErrorKind::QuotaExceeded
                    ) => {}
                // Some filesystems can't reserve space. The log works
                // without it, and a full outbox can then lose the last
                // lines.
                Err(_) => return Ok(()),
            }
        }
        Err(Errno::NOSPC.into())
    }

    fn keep(&mut self, line: Line) {
        match line {
            Line::Start(start) => self.start = Some(start),
            Line::Gap(gap) => self.gaps.push(gap),
        }
    }

    pub fn start(&self) -> Option<Start> {
        self.start
    }

    pub fn gaps(&self) -> &[Gap] {
        &self.gaps
    }

    /// Adds lines, and returns when the storage has them. When the write
    /// fails, the log is as it was. In a full outbox this leaves space for
    /// one more line, which only [`append_last`](Self::append_last) uses.
    ///
    /// Every gap is logged before a file grows over it. In the other
    /// order, a crash between the two would leave silence that nothing
    /// explains.
    pub fn append(&mut self, lines: &[Line]) -> io::Result<()> {
        let bytes = to_json_lines(lines)?;
        self.reserve(self.bytes + bytes.len() as u64)?;
        self.put(&bytes, lines)
    }

    /// Adds the last line of a recorder that ends, which can take the space
    /// that `append` leaves.
    pub fn append_last(&mut self, line: Line) -> io::Result<()> {
        self.put(&to_json_lines(&[line])?, &[line])
    }

    fn put(&mut self, bytes: &[u8], lines: &[Line]) -> io::Result<()> {
        let written = self
            .file
            .put(bytes, self.bytes)
            .and_then(|()| self.file.sync());
        if let Err(error) = written {
            // When this fails too, the next append writes over the same
            // bytes, and a restart removes a line that was cut. It gives up
            // the reserved space too, so this asks for it again.
            let _ = self.file.resize(self.bytes);
            self.reserved = 0;
            let _ = self.reserve(self.bytes);
            return Err(error);
        }
        self.bytes += bytes.len() as u64;
        // While the outbox has space, the log keeps all of its reserve.
        let _ = self.reserve(self.bytes);
        for line in lines {
            self.keep(*line);
        }
        Ok(())
    }
}

fn to_json_lines(lines: &[Line]) -> io::Result<Vec<u8>> {
    let mut bytes = Vec::new();
    for line in lines {
        serde_json::to_writer(&mut bytes, line)?;
        bytes.push(b'\n');
    }
    Ok(bytes)
}

/// Returns the parts of `range` that no gap covers, in order.
pub fn uncovered(range: Range<u64>, gaps: &[Gap]) -> Vec<Range<u64>> {
    let mut covered: Vec<Range<u64>> = gaps.iter().map(|gap| gap.offset..gap.end()).collect();
    covered.sort_by_key(|gap| gap.start);
    let mut parts = Vec::new();
    let mut next = range.start;
    for gap in covered {
        if next < gap.start.min(range.end) {
            parts.push(next..gap.start.min(range.end));
        }
        next = next.max(gap.end);
    }
    if next < range.end {
        parts.push(next..range.end);
    }
    parts
}

/// Makes one range of those that overlap or touch, and returns them in order.
pub fn merged(mut ranges: Vec<Range<u64>>) -> Vec<Range<u64>> {
    ranges.sort_by_key(|range| range.start);
    let mut parts: Vec<Range<u64>> = Vec::new();
    for range in ranges {
        match parts.last_mut() {
            Some(last) if range.start <= last.end => last.end = last.end.max(range.end),
            _ => parts.push(range),
        }
    }
    parts
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::volume::limited::LimitedDisk;
    use crate::volume::{Disk, Volume};

    fn start() -> Line {
        Line::Start(Start {
            started_at: "2026-12-21T19:15:02.12Z".parse().unwrap(),
            sample_rate: 48_000,
            clock: None,
        })
    }

    fn gap(offset: u64, frames: u64) -> Gap {
        Gap {
            offset,
            frames,
            cause: Cause::Overrun,
            exact: false,
        }
    }

    #[test]
    fn the_example_log_is_what_the_recorder_writes() {
        let example = include_str!("../testdata/gaps.jsonl");
        let lines: Vec<Line> = example
            .lines()
            .map(|line| serde_json::from_str(line).unwrap())
            .collect();
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join(FILE_NAME);
        let mut log = Log::open(Disk.open(&path).unwrap()).unwrap();
        log.append(&lines).unwrap();
        assert_eq!(fs::read_to_string(path).unwrap(), example);
    }

    #[test]
    fn another_process_reads_the_lines_that_are_whole() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join(FILE_NAME);
        assert_eq!(read(&path).unwrap(), None);
        let example = include_str!("../testdata/gaps.jsonl");
        let line = example.lines().next().unwrap();
        for unfinished in ["", &line[..40], line, "\0\0\0\n"] {
            fs::write(&path, unfinished).unwrap();
            assert_eq!(read(&path).unwrap(), None, "from {unfinished:?}");
        }
        for unfinished in ["", "{\"gap\":{\"off", "\0\0\0\n"] {
            let contents = format!("{example}{unfinished}");
            fs::write(&path, &contents).unwrap();
            let (start, gaps) = read(&path).unwrap().unwrap();
            assert_eq!(start.clock.unwrap().position, 61_440_000);
            assert_eq!(gaps.len(), example.lines().count() - 1);
            assert_eq!(fs::read_to_string(&path).unwrap(), contents);
        }
    }

    #[test]
    fn a_line_that_a_crash_cut_short_is_removed_and_the_next_one_replaces_it() {
        let directory = tempfile::tempdir().unwrap();
        for (name, tail) in [
            ("cut", "{\"gap\":{\"off"),
            ("zeros", "\0\0\0\n"),
            ("unended", "{}"),
        ] {
            let path = directory.path().join(name);
            Log::open(Disk.open(&path).unwrap())
                .unwrap()
                .append(&[start()])
                .unwrap();
            let whole = fs::read_to_string(&path).unwrap();
            fs::write(&path, format!("{whole}{tail}")).unwrap();

            let mut log = Log::open(Disk.open(&path).unwrap()).unwrap();
            log.append(&[Line::Gap(gap(5, 6))]).unwrap();

            let log = Log::open(Disk.open(&path).unwrap()).unwrap();
            assert_eq!(Line::Start(log.start().unwrap()), start());
            assert_eq!(log.gaps(), [gap(5, 6)]);
        }
    }

    #[test]
    fn a_damaged_line_before_the_last_one_is_an_error() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join(FILE_NAME);
        fs::write(&path, "{\"gap\":{}}\n{}\n").unwrap();
        let error = Log::open(Disk.open(&path).unwrap()).unwrap_err();
        assert!(
            error.to_string().starts_with("gaps.jsonl: byte 0: "),
            "got {error}"
        );
    }

    #[test]
    fn an_append_that_runs_out_of_space_leaves_the_log_as_it_was() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join(FILE_NAME);
        let disk = LimitedDisk::with_free(200);
        let mut log = Log::open(disk.open(&path).unwrap()).unwrap();
        log.append(&[start()]).unwrap();
        let before = fs::read(&path).unwrap();
        disk.free.set(10);
        log.append(&[Line::Gap(gap(5, 6))]).unwrap_err();
        assert_eq!((fs::read(&path).unwrap(), log.gaps().len()), (before, 0));
    }

    #[test]
    fn ranges_that_overlap_or_touch_become_one() {
        let ranges = vec![7..9, 0..4, 4..5, 1..2, 8..12];
        assert_eq!(merged(ranges), [0..5, 7..12]);
    }

    #[test]
    fn the_parts_that_no_gap_covers_are_found_whatever_the_order_of_the_gaps() {
        let gaps = [gap(50, 10), gap(5, 10), gap(12, 8)];
        assert_eq!(uncovered(0..70, &gaps), [0..5, 20..50, 60..70]);
        assert_eq!(uncovered(6..19, &gaps), []);
        assert_eq!(uncovered(30..41, &gaps[1..]), vec![30..41]);
        assert_eq!(uncovered(9..9, &gaps), []);
    }
}
