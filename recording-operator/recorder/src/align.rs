//! Where a recording starts in the files of another session.
//!
//! Two recorders can each write files of their own in one outbox, and a
//! person who drops both into an audio editor wants them to line up. So the
//! second one begins its files with silence for the time since the first
//! frame of the other's. Both recorders read one PipeWire clock, which counts
//! every frame, so this length is exact. When it isn't one clock, the time is
//! left to go by.

use std::io;
use std::path::{Path, PathBuf};

use jiff::Timestamp;

use crate::clock::{DRIFT_PPM, SECOND, TOLERANCE};
use crate::gaps::{self, Cause, Clock, Start};
use crate::writer::MOST_STOPPED_SECONDS;

/// The place of a block in the files of the other session.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Place {
    /// Negative for a block from before the first frame of the session.
    pub frames: i128,
    /// False when the time gave it.
    pub exact: bool,
}

/// A session whose first frame is the first frame of these files too.
#[derive(Clone, Debug)]
pub struct Reference {
    pub start: Start,
    log: PathBuf,
}

impl Reference {
    /// Reads the gap log of the session, and returns `None` until it has a
    /// start.
    pub fn read(log: &Path) -> io::Result<Option<Self>> {
        Ok(gaps::read(log)?.map(|(start, _)| Self {
            start,
            log: log.to_owned(),
        }))
    }

    /// Finds the place of a block, as [`place`] does. The log is read again,
    /// because the session can have had an overrun by now.
    pub fn place(&self, clock: Option<Clock>, time: Timestamp) -> Place {
        let overrun = match gaps::read(&self.log) {
            Ok(Some((_, gaps))) => Some(
                gaps.iter()
                    .filter(|gap| gap.cause == Cause::Overrun)
                    .map(|gap| gap.frames)
                    .sum(),
            ),
            Ok(None) | Err(_) => None,
        };
        place(&self.start, overrun, clock, time)
    }
}

/// Finds the place of a block that began at `time` on the wall clock.
/// `overrun` is how many frames the session lost to overruns, or `None` when
/// nobody knows. `clock` is the block's reading of PipeWire's clock at the
/// session's sample rate, or `None` when it has another rate.
fn place(session: &Start, overrun: Option<u64>, clock: Option<Clock>, time: Timestamp) -> Place {
    let rate = i128::from(session.sample_rate);
    let most = i128::from(MOST_STOPPED_SECONDS) * rate;
    let by_time = |nanoseconds: i128| Place {
        // The recorder that asks started after the session did, so an
        // earlier time comes from a clock that was changed.
        frames: (nanoseconds * rate / SECOND).clamp(0, most),
        exact: false,
    };
    // One daemon runs during one boot, so its times are comparable.
    if let (Some(ours), Some(theirs)) = (clock, session.clock)
        && ours.cookie == theirs.cookie
    {
        let passed = i128::from(ours.nanoseconds) - i128::from(theirs.nanoseconds);
        let moved = i128::from(ours.position) - i128::from(theirs.position);
        // The position doesn't count the frames of an overrun. The session's
        // log has an estimate of them. The number of a clock can also be used
        // again after an interface was plugged in again, and the time then
        // disagrees with the position. The time alone isn't enough, because it
        // drifts, and it tells nothing about an overrun that is shorter than
        // this tolerance.
        if let Some(overrun) = overrun {
            let frames = moved + i128::from(overrun);
            let apart = (frames * SECOND / rate - passed).abs();
            if ours.id == theirs.id && apart <= TOLERANCE + passed.abs() * DRIFT_PPM / 1_000_000 {
                return Place {
                    frames,
                    exact: overrun == 0,
                };
            }
        }
        return by_time(passed);
    }
    by_time(time.as_nanosecond() - session.started_at.as_nanosecond())
}

#[cfg(test)]
mod tests {
    use super::*;

    const RATE: u32 = 48_000;

    fn clock(position: u64, milliseconds: u64) -> Clock {
        Clock {
            id: 52,
            cookie: 7,
            position,
            nanoseconds: milliseconds * 1_000_000,
        }
    }

    /// The place of a block ten seconds after the start of the session by the
    /// wall clock. `overrun` is how many frames of the session the log says
    /// were lost to overruns.
    fn place_of(ours: Option<Clock>, theirs: Option<Clock>, overrun: Option<u64>) -> (i128, bool) {
        let started_at: Timestamp = "2026-12-22T00:15:02Z".parse().unwrap();
        let session = Start {
            started_at,
            sample_rate: RATE,
            clock: theirs,
        };
        let found = place(
            &session,
            overrun,
            ours,
            started_at + std::time::Duration::from_secs(10),
        );
        (found.frames, found.exact)
    }

    #[test]
    fn a_block_has_its_place_by_the_clock_or_else_by_the_time() {
        let theirs = clock(1_000_000, 5_000);
        let other_id = Clock {
            id: 53,
            ..clock(1_432_008, 14_000)
        };
        let other_daemon = Clock {
            cookie: 8,
            ..clock(1_432_008, 14_000)
        };
        for (case, ours, theirs, want) in [
            (
                "one clock, whose card is a little fast",
                Some(clock(1_432_008, 14_000)),
                Some(theirs),
                (432_008, true),
            ),
            (
                "before the session",
                Some(clock(999_000, 4_979)),
                Some(theirs),
                (-1000, true),
            ),
            (
                "an overrun that the position hides",
                Some(clock(1_384_000, 14_000)),
                Some(theirs),
                (432_000, false),
            ),
            (
                "another driver",
                Some(other_id),
                Some(theirs),
                (432_000, false),
            ),
            (
                "PipeWire started again",
                Some(other_daemon),
                Some(theirs),
                (480_000, false),
            ),
            ("a resampled block", None, Some(theirs), (480_000, false)),
            (
                "a log without a clock",
                Some(clock(1_432_008, 14_000)),
                None,
                (480_000, false),
            ),
        ] {
            assert_eq!(place_of(ours, theirs, Some(0)), want, "{case}");
        }
    }

    #[test]
    fn frames_that_the_session_lost_to_overruns_count() {
        let ours = Some(clock(1_432_008, 14_100));
        for (case, overrun, want) in [
            ("a short one", Some(4800), (436_808, false)),
            (
                "one that disagrees with the time",
                Some(48_000),
                (436_800, false),
            ),
            ("a log that can't be read", None, (436_800, false)),
        ] {
            let found = place_of(ours, Some(clock(1_000_000, 5_000)), overrun);
            assert_eq!(found, want, "{case}");
        }
    }

    #[test]
    fn a_time_that_can_not_be_right_stays_within_a_day() {
        let started_at: Timestamp = "2026-12-22T00:15:02Z".parse().unwrap();
        let session = Start {
            started_at,
            sample_rate: RATE,
            clock: None,
        };
        let frames = ["2026-12-21T00:00:00Z", "2036-12-22T00:15:02Z"]
            .map(|time| place(&session, Some(0), None, time.parse().unwrap()).frames);
        assert_eq!(frames, [0, 24 * 3600 * 48_000]);
    }
}
