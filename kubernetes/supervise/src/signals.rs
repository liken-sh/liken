//! SIGTERM and SIGINT as something that a poll can wait for.

use std::io::{self, ErrorKind, Read};
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::UnixStream;

use rustix::process::Signal;
use signal_hook::consts::{SIGINT, SIGTERM};
use signal_hook::low_level::pipe;

/// One socket for each signal. A byte in it means that the signal arrived.
pub struct Signals {
    terminate: UnixStream,
    interrupt: UnixStream,
}

impl Signals {
    /// Linux drops a signal for process 1 that has no handler, so a program installs the
    /// handlers before everything else.
    pub fn install() -> io::Result<Signals> {
        let (terminate, told_to_terminate) = UnixStream::pair()?;
        let (interrupt, told_to_interrupt) = UnixStream::pair()?;
        pipe::register(SIGTERM, told_to_terminate)?;
        pipe::register(SIGINT, told_to_interrupt)?;
        Signals::from_sockets(terminate, interrupt)
    }

    /// Signals that arrive as a byte in one of these sockets.
    pub fn from_sockets(terminate: UnixStream, interrupt: UnixStream) -> io::Result<Signals> {
        terminate.set_nonblocking(true)?;
        interrupt.set_nonblocking(true)?;
        Ok(Signals {
            terminate,
            interrupt,
        })
    }

    pub fn descriptors(&self) -> [BorrowedFd<'_>; 2] {
        [self.terminate.as_fd(), self.interrupt.as_fd()]
    }

    /// The signal that arrived since the last call. SIGTERM wins over SIGINT.
    pub fn arrived(&self) -> Option<Signal> {
        let interrupted = drain(&self.interrupt).then_some(Signal::INT);
        drain(&self.terminate)
            .then_some(Signal::TERM)
            .or(interrupted)
    }
}

fn drain(mut socket: &UnixStream) -> bool {
    let mut buffer = [0; 64];
    let mut any = false;
    loop {
        match socket.read(&mut buffer) {
            Ok(0) => return any,
            Ok(_) => any = true,
            Err(error) if error.kind() == ErrorKind::Interrupted => {}
            Err(_) => return any,
        }
    }
}
