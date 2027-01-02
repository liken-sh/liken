//! The frames of one capture, from the compositor into ffmpeg. It runs in a thread of its own,
//! because each frame is megabytes and goes through a pipe.

use crate::compositor::{Change, Fault, PIXEL, Screen, Session};
use crate::region::Crop;
use std::fs::File;
use std::io::{self, IoSlice, Write};
use std::path::Path;
use std::sync::mpsc::{Receiver, RecvTimeoutError};
use std::time::{Duration, Instant};
use tokio::sync::oneshot;

/// What to write, once ffmpeg runs.
pub struct Feed {
    /// The stdin of ffmpeg.
    pub encoder: File,
    /// The part of each frame.
    pub crop: Crop,
    /// The time of the first frame.
    pub begins: Instant,
    /// The time from which there is none.
    pub ends: Option<Instant>,
    /// The time between two frames, or nothing for a still.
    pub period: Option<Duration>,
}

/// Opens the output, sends what it is with the first frame taken, and then writes frames as `feed`
/// says. The compositor refuses a client only with its answer to the first frame, so that answer
/// comes before the response. The end of `feed` ends the run, also in the middle of a wait.
pub fn run(
    socket: &Path,
    connector: &str,
    change: Change,
    opened: oneshot::Sender<Result<Screen, Fault>>,
    feed: &Receiver<Feed>,
    framed: impl Fn(),
) -> Result<(), String> {
    let first = Session::open(socket, connector, change).and_then(|mut session| {
        session.frame()?;
        Ok(session)
    });
    let mut session = match first {
        Ok(session) => session,
        Err(fault) => {
            let _ = opened.send(Err(fault));
            return Ok(());
        }
    };
    framed();
    let _ = opened.send(Ok(session.screen().clone()));
    let Ok(mut capture) = feed.recv() else {
        return Ok(());
    };
    match capture.period {
        None => still(&mut session, &mut capture, feed, framed),
        Some(period) => clip(&mut session, &mut capture, period, feed, framed),
    }
}

fn still(
    session: &mut Session,
    capture: &mut Feed,
    stop: &Receiver<Feed>,
    framed: impl Fn(),
) -> Result<(), String> {
    let wait = capture.begins.saturating_duration_since(Instant::now());
    if !wait.is_zero() {
        if stopped(stop, wait) {
            return Ok(());
        }
        let was = session.screen().clone();
        session.frame().map_err(why)?;
        framed();
        // ffmpeg has the size of the first frame.
        if *session.screen() != was {
            let (from, to) = (was.size, session.screen().size);
            return Err(format!(
                "the screen changed from {}x{} to {}x{}",
                from.width, from.height, to.width, to.height
            ));
        }
    }
    capture.write(session);
    Ok(())
}

/// Takes a frame at each tick, and writes those from the begin on.
fn clip(
    session: &mut Session,
    capture: &mut Feed,
    period: Duration,
    stop: &Receiver<Feed>,
    framed: impl Fn(),
) -> Result<(), String> {
    let mut ticks = Ticks::new(Instant::now(), period);
    loop {
        let now = Instant::now();
        if capture.ends.is_some_and(|ends| now >= ends) {
            return Ok(());
        }
        if now >= capture.begins {
            capture.write(session);
        }
        if stopped(stop, ticks.wait(Instant::now())) {
            return Ok(());
        }
        session.frame().map_err(why)?;
        framed();
    }
}

fn why(fault: Fault) -> String {
    match fault {
        Fault::Refused(why) => format!("the compositor refused the capture: {why}"),
        Fault::Lost(why) => why,
    }
}

/// Waits, and says whether the capture ended meanwhile.
fn stopped(stop: &Receiver<Feed>, wait: Duration) -> bool {
    !matches!(stop.recv_timeout(wait), Err(RecvTimeoutError::Timeout))
}

/// The times of the frames of a clip.
struct Ticks {
    next: Instant,
    period: Duration,
}

impl Ticks {
    fn new(now: Instant, period: Duration) -> Self {
        Ticks {
            next: now + period,
            period,
        }
    }

    /// How long until the next frame. When frames are late, the next one comes at once, and the
    /// others that are late never come. So a slow machine has fewer frames and no delay.
    fn wait(&mut self, now: Instant) -> Duration {
        let wait = self.next.saturating_duration_since(now);
        while self.next <= now {
            self.next += self.period;
        }
        if !wait.is_zero() {
            self.next += self.period;
        }
        wait
    }
}

impl Feed {
    /// Writes the part of the frame. A write fails when ffmpeg ended, and its exit status says more
    /// than the error. The end of its output then ends the capture.
    fn write(&mut self, session: &Session) {
        let _ = write_part(
            &mut self.encoder,
            session.pixels(),
            session.screen().stride(),
            self.crop,
        );
    }
}

/// Writes the rows of the part with few system calls, and copies nothing.
fn write_part(to: &mut impl Write, frame: &[u8], stride: usize, crop: Crop) -> io::Result<()> {
    /// How many pieces Linux takes in one call (IOV_MAX).
    const PIECES: usize = 1024;
    let from = crop.x as usize * PIXEL;
    let width = crop.width as usize * PIXEL;
    let rows = frame
        .chunks_exact(stride)
        .skip(crop.y as usize)
        .take(crop.height as usize);
    if width == stride {
        let first = crop.y as usize * stride;
        return to.write_all(&frame[first..first + crop.height as usize * stride]);
    }
    let rows: Vec<&[u8]> = rows.map(|row| &row[from..from + width]).collect();
    for rows in rows.chunks(PIECES) {
        let mut pieces: Vec<IoSlice> = rows.iter().map(|row| IoSlice::new(row)).collect();
        let mut left = &mut pieces[..];
        while !left.is_empty() {
            match to.write_vectored(left) {
                Ok(0) => return Err(io::ErrorKind::WriteZero.into()),
                Ok(written) => IoSlice::advance_slices(&mut left, written),
                Err(error) if error.kind() == io::ErrorKind::Interrupted => {}
                Err(error) => return Err(error),
            }
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A frame of 4 by 3 pixels, where each byte is its own place.
    fn frame() -> Vec<u8> {
        (0..48).collect()
    }

    #[test]
    fn only_the_part_goes_to_ffmpeg() {
        for ([x, y, width, height], want) in [
            ([0, 0, 4, 3], (0..48).collect::<Vec<u8>>()),
            ([0, 1, 4, 2], (16..48).collect()),
            ([1, 1, 2, 2], (20..28).chain(36..44).collect()),
        ] {
            let mut written = Vec::new();
            let crop = Crop {
                x,
                y,
                width,
                height,
            };
            write_part(&mut written, &frame(), 16, crop).expect("writing");
            assert_eq!(written, want, "{crop:?}");
        }
    }

    /// A pipe takes a part of the pieces at a time.
    struct Slow(Vec<u8>);

    impl Write for Slow {
        fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
            let count = bytes.len().min(3);
            self.0.extend_from_slice(&bytes[..count]);
            Ok(count)
        }

        fn flush(&mut self) -> io::Result<()> {
            Ok(())
        }
    }

    #[test]
    fn a_pipe_that_is_full_gets_the_rest_later() {
        let mut slow = Slow(Vec::new());
        let crop = Crop {
            x: 1,
            y: 0,
            width: 2,
            height: 3,
        };
        write_part(&mut slow, &frame(), 16, crop).expect("writing");
        assert_eq!(
            slow.0,
            (4..12).chain(20..28).chain(36..44).collect::<Vec<u8>>()
        );
    }

    #[test]
    fn late_frames_go_away_and_the_others_keep_their_times() {
        let start = Instant::now();
        let at = |milliseconds| start + Duration::from_millis(milliseconds);
        let mut ticks = Ticks::new(start, Duration::from_millis(100));
        for (now, wait) in [
            (10, 90),
            (110, 90),
            // 300, 400, and 500 are late. One frame comes at once, and the next one at 600.
            (540, 0),
            (550, 50),
            (600, 100),
        ] {
            assert_eq!(
                ticks.wait(at(now)),
                Duration::from_millis(wait),
                "at {now} ms"
            );
        }
    }
}
