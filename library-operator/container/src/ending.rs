//! The end that the kubelet asks for with SIGTERM.

use std::fmt;
use std::io;
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::UnixStream;
use std::sync::Arc;
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use signal_hook::consts::{SIGINT, SIGTERM};
use signal_hook::low_level::pipe;

/// Says whether the program has to end. Every part of a mode that waits or that repeats holds
/// a clone. The kubelet kills the container 90 seconds after the signal, so a part that sees the
/// end finishes the write that it is in, and starts no other.
#[derive(Clone)]
pub struct Ending(Arc<UnixStream>);

/// The error of a wait that the end cut short.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Ended;

impl fmt::Display for Ended {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        text.write_str("the container was told to stop")
    }
}

impl From<Ended> for String {
    fn from(ended: Ended) -> String {
        ended.to_string()
    }
}

impl Ending {
    /// Takes SIGTERM and SIGINT. A signal writes a byte to a socket that nobody reads, so the
    /// socket stays ready from then on.
    pub fn on_signals() -> io::Result<Self> {
        let (ready, signal) = UnixStream::pair()?;
        for each in [SIGTERM, SIGINT] {
            pipe::register(each, signal.try_clone()?)?;
        }
        Ok(Ending(Arc::new(ready)))
    }

    /// An end that comes when the other value is dropped, for a test and for a part of a
    /// program that ends before the program does.
    pub fn by_hand() -> io::Result<(Self, EndNow)> {
        let (ready, end) = UnixStream::pair()?;
        Ok((Ending(Arc::new(ready)), EndNow(end)))
    }

    /// Whether the end has come.
    pub fn came(&self) -> bool {
        self.wait(Duration::ZERO).is_err()
    }

    /// Returns an error once the end has come, for a `?` before the next piece of work.
    pub fn check(&self) -> Result<(), Ended> {
        self.wait(Duration::ZERO)
    }

    /// Waits for the time to pass, and returns an error when the end comes first.
    pub fn wait(&self, time: Duration) -> Result<(), Ended> {
        self.wait_for(&[], Some(time)).map(drop)
    }

    /// Waits until one of the files is ready to read, and returns an error when the end comes
    /// first. It returns false when the time passes before that. Without a time it has no limit.
    pub fn wait_for(
        &self,
        files: &[BorrowedFd<'_>],
        time: Option<Duration>,
    ) -> Result<bool, Ended> {
        let until = time.map(|time| Instant::now() + time);
        loop {
            let mut ready: Vec<_> = std::iter::once(self.as_fd())
                .chain(files.iter().copied())
                .map(|file| PollFd::from_borrowed_fd(file, PollFlags::IN))
                .collect();
            let left = until.map(|until| until.saturating_duration_since(Instant::now()));
            let left = left.map(|left| {
                Timespec::try_from(left).unwrap_or(Timespec {
                    tv_sec: i64::MAX,
                    tv_nsec: 0,
                })
            });
            // A signal interrupts the call, and its byte is there at the next one.
            let Ok(count) = poll(&mut ready, left.as_ref()) else {
                continue;
            };
            if !ready[0].revents().is_empty() {
                return Err(Ended);
            }
            return Ok(count > 0);
        }
    }
}

impl AsFd for Ending {
    /// The file that is ready to read once the end has come. Nobody may read from it.
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.0.as_fd()
    }
}

/// Makes the end come when it is dropped.
pub struct EndNow(#[allow(dead_code)] UnixStream);

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;

    const LONG: Duration = Duration::from_secs(60);

    #[test]
    fn the_end_cuts_a_wait_short() {
        let (ending, end) = Ending::by_hand().unwrap();
        assert!(!ending.came());
        assert_eq!(ending.wait(Duration::ZERO), Ok(()));
        let clone = ending.clone();
        drop(end);
        assert_eq!(clone.wait(LONG), Err(Ended));
        assert!(ending.came());
        assert_eq!(
            String::from(ending.check().unwrap_err()),
            "the container was told to stop"
        );
    }

    #[test]
    fn a_wait_ends_when_a_file_is_ready() {
        let (ending, end) = Ending::by_hand().unwrap();
        let (file, mut other) = UnixStream::pair().unwrap();
        assert_eq!(
            ending.wait_for(&[file.as_fd()], Some(Duration::ZERO)),
            Ok(false)
        );
        other.write_all(b"x").unwrap();
        assert_eq!(ending.wait_for(&[file.as_fd()], Some(LONG)), Ok(true));
        assert_eq!(ending.wait_for(&[file.as_fd()], None), Ok(true));
        drop(end);
        assert_eq!(ending.wait_for(&[file.as_fd()], None), Err(Ended));
    }

    #[test]
    fn a_signal_ends_the_program() {
        let ending = Ending::on_signals().unwrap();
        signal_hook::low_level::raise(SIGTERM).unwrap();
        assert_eq!(ending.wait(LONG), Err(Ended));
        assert!(ending.came());
    }
}
