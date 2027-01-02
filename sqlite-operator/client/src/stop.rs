//! When a call that waits gives up.

use std::io;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::sync::Arc;
use std::time::{Duration, Instant};

use rustix::event::{EventfdFlags, PollFd, PollFlags, Timespec, eventfd, poll};
use rustix::io::Errno;

use crate::error::Ended;

/// The end of a program. Its clones are the same end, so the thread that gets
/// the signal ends the calls of every other thread.
#[derive(Clone, Debug)]
pub struct Stop {
    // It is readable from the stop on, for every poll of every thread.
    told: Arc<OwnedFd>,
}

impl Stop {
    /// It fails only when the process can open no more files.
    pub fn new() -> io::Result<Self> {
        let told = eventfd(0, EventfdFlags::CLOEXEC | EventfdFlags::NONBLOCK)?;
        Ok(Self {
            told: Arc::new(told),
        })
    }

    /// Ends every call that waits now, and every later one.
    pub fn stop(&self) {
        // The write fails only when the counter is full, and then the file is
        // readable already.
        let _ = rustix::io::write(&*self.told, &1u64.to_ne_bytes());
    }

    pub fn stopped(&self) -> bool {
        self.pause(Duration::ZERO)
    }

    /// Sleeps, and answers whether the program was told to stop.
    pub fn pause(&self, length: Duration) -> bool {
        self.within(length).sleep() == Ended::Stopped
    }

    /// A wait with no deadline.
    pub fn only(&self) -> Until {
        Until {
            stop: self.clone(),
            deadline: None,
        }
    }

    /// A wait that gives up after this time.
    pub fn within(&self, length: Duration) -> Until {
        self.only().within(length)
    }
}

/// How long a call waits: until the program stops, or until a deadline if
/// there is one. Calls that get the same `Until` share the deadline.
#[derive(Clone, Debug)]
pub struct Until {
    stop: Stop,
    deadline: Option<Instant>,
}

impl Until {
    /// The same with a deadline after this time, if that is sooner.
    pub fn within(&self, length: Duration) -> Self {
        // A time too far away for the clock is no deadline.
        let sooner = Instant::now()
            .checked_add(length)
            .map(|at| self.deadline.map_or(at, |held| held.min(at)));
        Self {
            stop: self.stop.clone(),
            deadline: sooner.or(self.deadline),
        }
    }

    /// Why a wait ends now, or `None` while it can go on.
    pub fn ended(&self) -> Option<Ended> {
        if self.stop.stopped() {
            Some(Ended::Stopped)
        } else if self.deadline.is_some_and(|at| at <= Instant::now()) {
            Some(Ended::Deadline)
        } else {
            None
        }
    }

    /// Sleeps until the wait ends.
    pub(crate) fn sleep(&self) -> Ended {
        loop {
            if let Err(ended) = self.poll(None) {
                return ended;
            }
        }
    }

    /// Returns once the file can be read.
    pub(crate) fn readable(&self, file: BorrowedFd<'_>) -> Result<(), Ended> {
        self.poll(Some(file))
    }

    fn poll(&self, file: Option<BorrowedFd<'_>>) -> Result<(), Ended> {
        let mut files = vec![PollFd::from_borrowed_fd(
            self.stop.told.as_fd(),
            PollFlags::IN,
        )];
        files.extend(file.map(|file| PollFd::from_borrowed_fd(file, PollFlags::IN)));
        loop {
            let left = self
                .deadline
                .map(|at| at.saturating_duration_since(Instant::now()));
            let timeout = left.and_then(|left| Timespec::try_from(left).ok());
            match poll(&mut files, timeout.as_ref()) {
                Ok(0) => return Err(Ended::Deadline),
                // Only a broken argument gives another error. The caller then
                // reads the file, and gets the error of the file.
                Err(error) if error != Errno::INTR => return Ok(()),
                Ok(_) if !files[0].revents().is_empty() => return Err(Ended::Stopped),
                Ok(_) => return Ok(()),
                Err(_) => {}
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::thread;

    #[test]
    fn a_stop_ends_a_wait_on_every_clone() {
        let stop = Stop::new().unwrap();
        let waiting = stop.clone();
        let thread = thread::spawn(move || waiting.pause(Duration::from_secs(60)));
        assert!(!stop.stopped());

        stop.stop();
        stop.stop();

        assert!(thread.join().unwrap());
        assert!(stop.stopped());
        assert_eq!(stop.only().ended(), Some(Ended::Stopped));
    }

    #[test]
    fn a_pause_ends_by_itself() {
        let stop = Stop::new().unwrap();
        assert!(!stop.pause(Duration::from_millis(1)));
    }

    #[test]
    fn the_sooner_deadline_counts() {
        let stop = Stop::new().unwrap();
        let past = stop.within(Duration::ZERO);
        let cases = [
            (
                "a longer time after it",
                past.within(Duration::from_secs(60)),
                Some(Ended::Deadline),
            ),
            (
                "a time the clock cannot hold",
                past.within(Duration::MAX),
                Some(Ended::Deadline),
            ),
            (
                "a shorter time",
                stop.within(Duration::from_secs(60)).within(Duration::ZERO),
                Some(Ended::Deadline),
            ),
            ("no deadline", stop.only(), None),
            (
                "a later deadline",
                stop.within(Duration::from_secs(60)),
                None,
            ),
        ];
        for (name, until, ended) in cases {
            assert_eq!(until.ended(), ended, "{name}");
        }
    }
}
