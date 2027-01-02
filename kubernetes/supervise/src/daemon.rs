//! One child process, and the wait for its end.

use std::io;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::os::unix::process::ExitStatusExt;
use std::process::{Child, Command, ExitStatus};
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::process::{Pid, PidfdFlags, Signal, pidfd_open, pidfd_send_signal};

pub struct Daemon {
    child: Child,
    /// Readable when the process has ended.
    process: OwnedFd,
}

impl Daemon {
    /// Starts the daemon. Its output goes to the container's log.
    pub fn start(command: &mut Command) -> io::Result<Daemon> {
        let mut child = command.spawn()?;
        match pidfd_open(Pid::from_child(&child), PidfdFlags::empty()) {
            Ok(process) => Ok(Daemon { child, process }),
            Err(error) => {
                // Nobody could wait for this child, so it must not stay.
                let _ = child.kill();
                let _ = child.wait();
                Err(error.into())
            }
        }
    }

    pub fn pid(&self) -> u32 {
        self.child.id()
    }

    /// Sends a signal. A process that has ended already needs none, so there is no error.
    pub fn signal(&self, signal: Signal) {
        let _ = pidfd_send_signal(&self.process, signal);
    }

    /// Waits for the end of the process and returns its status.
    pub fn wait(&mut self) -> io::Result<ExitStatus> {
        self.child.wait()
    }

    /// Ends the process with SIGTERM, or with SIGKILL when it is still there after `grace`.
    pub fn end(&mut self, grace: Duration) {
        self.signal(Signal::TERM);
        let until = Instant::now() + grace;
        while !ready(&[self.as_fd()], Some(until))[0] {
            if Instant::now() >= until {
                self.signal(Signal::KILL);
                break;
            }
        }
        let _ = self.wait();
    }
}

impl AsFd for Daemon {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.process.as_fd()
    }
}

/// The exit status as a shell reports it: the exit code, or 128 plus the number of the signal
/// that ended the process.
pub fn code(status: ExitStatus) -> i32 {
    status
        .code()
        .unwrap_or_else(|| 128 + status.signal().unwrap_or(0))
}

/// Waits until one of the descriptors has something to read, or until the deadline. It says for
/// each descriptor whether it does.
pub fn ready(descriptors: &[BorrowedFd<'_>], deadline: Option<Instant>) -> Vec<bool> {
    let mut polled: Vec<PollFd<'_>> = descriptors
        .iter()
        .map(|descriptor| PollFd::from_borrowed_fd(*descriptor, PollFlags::IN))
        .collect();
    let left = deadline.map(|deadline| {
        let left = deadline.saturating_duration_since(Instant::now());
        Timespec {
            tv_sec: left.as_secs().try_into().unwrap_or(i64::MAX),
            tv_nsec: left.subsec_nanos().into(),
        }
    });
    // A signal interrupts the wait, and the caller's next round finds its byte. Any error at
    // all reads as nothing ready.
    let _ = poll(&mut polled, left.as_ref());
    polled
        .iter()
        .map(|descriptor| !descriptor.revents().is_empty())
        .collect()
}
