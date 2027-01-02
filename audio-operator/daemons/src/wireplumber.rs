//! The first process of the WirePlumber container.
//!
//! WirePlumber exits when its PipeWire goes away. This process starts it again when a new
//! PipeWire took the place of the old one. It also watches the registration of WirePlumber's
//! Bluetooth endpoints, and ends the container when the registration is lost, so that the kubelet
//! starts it again.

use std::ffi::OsString;
use std::io;
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, Instant};

use crate::registration::{INTERVAL, MISSES};
use supervise::arrivals::Arrivals;
use supervise::daemon::{Daemon, code, ready};
use supervise::signals::Signals;
use supervise::{say, warn};

/// How long WirePlumber waits for a PipeWire to accept connections again. When PipeWire crashes,
/// its container starts again only after the kubelet's crash backoff, which doubles up to 5
/// minutes.
const RETURN_LIMIT: Duration = Duration::from_secs(6 * 60);

/// A server creates its socket file before it accepts connections, so a connection right after
/// the file arrives can be refused. The pause before the next try doubles from this one.
const FIRST_PAUSE: Duration = Duration::from_millis(20);

/// The longest pause. Without inotify, a try is all that finds a PipeWire that is back, and the
/// machine has no sound until then.
const LONGEST_PAUSE: Duration = Duration::from_secs(2);

/// How long WirePlumber has to end after SIGTERM when its registration is lost.
const END_GRACE: Duration = Duration::from_secs(5);

pub struct Paths {
    pub program: OsString,
    pub socket: PathBuf,
    /// The kubelet copies the text of this file into the status of the container.
    pub termination_log: PathBuf,
}

impl Default for Paths {
    fn default() -> Paths {
        Paths {
            program: "/usr/bin/wireplumber".into(),
            socket: "/var/run/audio.liken.sh/pipewire-0".into(),
            termination_log: "/dev/termination-log".into(),
        }
    }
}

/// Watches the registration of one WirePlumber's Bluetooth endpoints.
pub trait Watch {
    /// The socket to poll, while there is a connection to the bus.
    fn socket(&self) -> Option<BorrowedFd<'_>>;

    /// When `is_lost` has to run, if nothing arrives at the socket before.
    fn deadline(&self) -> Instant;

    /// Handles what arrived and what is due, and reports whether the registration is lost. It
    /// never waits.
    fn is_lost(&mut self, now: Instant) -> bool;
}

/// Runs WirePlumber until it ends for another reason than a new PipeWire, and returns the status
/// that the container exits with. `watch` returns the watch of a new WirePlumber, or nothing when
/// the claim has no Bluetooth media bus.
pub fn run<W: Watch>(
    paths: &Paths,
    arguments: &[OsString],
    signals: &Signals,
    watch: impl Fn() -> Option<W>,
) -> i32 {
    loop {
        match serve(paths, arguments, signals, &watch) {
            Ok(Some(status)) => return status,
            Ok(None) => {}
            Err(error) => {
                warn!("starting WirePlumber: {error}");
                return 1;
            }
        }
    }
}

/// Runs one WirePlumber. It returns no status when WirePlumber has to start again.
fn serve<W: Watch>(
    paths: &Paths,
    arguments: &[OsString],
    signals: &Signals,
    watch: impl Fn() -> Option<W>,
) -> io::Result<Option<i32>> {
    let before = PipeWire::at(&paths.socket);
    let mut daemon = Daemon::start(Command::new(&paths.program).args(arguments))?;
    let Some(stops) = until_end(paths, signals, &mut daemon, watch()) else {
        return Ok(Some(1));
    };
    let status = daemon.wait()?;
    if stops {
        return Ok(Some(code(status)));
    }
    match next_pipewire(&paths.socket, signals) {
        Next::Stop(status) => return Ok(Some(status)),
        Next::Serves(now) if Some(now) != before => {
            say!(
                "WirePlumber at pid {} exited because a new PipeWire started, so it starts again",
                daemon.pid()
            );
            return Ok(None);
        }
        Next::Serves(_) => {}
        Next::Nobody => warn!(
            "PipeWire accepted no connection within {} seconds",
            RETURN_LIMIT.as_secs()
        ),
    }
    warn!(
        "WirePlumber at pid {} exited, so its container exits: {status}",
        daemon.pid()
    );
    Ok(Some(code(status)))
}

/// Waits for the end of WirePlumber, and reports whether a signal to this process asked for it.
/// It returns nothing when it ended WirePlumber itself, after a lost registration.
///
/// The watch of the registration belongs to this one WirePlumber and ends here, so a loss that
/// it was about to report can't end the next one.
fn until_end<W: Watch>(
    paths: &Paths,
    signals: &Signals,
    daemon: &mut Daemon,
    mut registration: Option<W>,
) -> Option<bool> {
    let [terminate, interrupt] = signals.descriptors();
    let mut stops = false;
    loop {
        let mut descriptors = vec![daemon.as_fd(), terminate, interrupt];
        descriptors.extend(registration.as_ref().and_then(W::socket));
        let deadline = registration.as_ref().map(W::deadline);
        let ended = ready(&descriptors, deadline)[0];
        if let Some(signal) = signals.arrived() {
            stops = true;
            registration = None;
            daemon.signal(signal);
        }
        if ended {
            return Some(stops);
        }
        if registration
            .as_mut()
            .is_some_and(|watch| watch.is_lost(Instant::now()))
        {
            end_unregistered(paths, daemon);
            return None;
        }
    }
}

fn end_unregistered(paths: &Paths, daemon: &mut Daemon) {
    let message = format!(
        "WirePlumber has no Bluetooth media endpoint registration after {MISSES} checks {} seconds apart, so its container will restart",
        INTERVAL.as_secs()
    );
    warn!("{message}");
    if let Err(error) = std::fs::write(&paths.termination_log, &message) {
        warn!("recording the reason for the WirePlumber restart: {error}");
    }
    daemon.end(END_GRACE);
}

/// One PipeWire, known by the socket file that it bound. The kernel can give a new socket the
/// inode of the one it replaced, so the change time tells the two apart.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct PipeWire {
    device: u64,
    inode: u64,
    changed: (i64, i64),
}

impl PipeWire {
    /// Returns the PipeWire that accepts connections at the socket. It connects before it reads
    /// the file, because a socket file can stay after PipeWire ended.
    pub fn at(socket: &Path) -> Option<PipeWire> {
        crate::socket::open(socket).ok()?;
        let file = socket.metadata().ok()?;
        Some(PipeWire {
            device: file.dev(),
            inode: file.ino(),
            changed: (file.ctime(), file.ctime_nsec()),
        })
    }
}

enum Next {
    Serves(PipeWire),
    /// A signal stops the container, which exits with this status.
    Stop(i32),
    Nobody,
}

/// The pauses between two tries to connect.
fn pauses() -> impl Iterator<Item = Duration> {
    std::iter::successors(Some(FIRST_PAUSE), |pause| {
        Some((*pause * 2).min(LONGEST_PAUSE))
    })
}

/// Waits for a PipeWire that accepts connections. Each arrival of a socket starts the tries
/// again, and the pause between two tries doubles. The tries go on without an arrival,
/// because a server can take long between the two steps, and a directory that can't be watched
/// reports nothing.
fn next_pipewire(socket: &Path, signals: &Signals) -> Next {
    let arrivals = Arrivals::of(socket).ok();
    let until = Instant::now() + RETURN_LIMIT;
    let [terminate, interrupt] = signals.descriptors();
    let mut pauses = pauses();
    loop {
        if let Some(pipewire) = PipeWire::at(socket) {
            return Next::Serves(pipewire);
        }
        if Instant::now() >= until {
            return Next::Nobody;
        }
        let mut descriptors = vec![terminate, interrupt];
        descriptors.extend(arrivals.as_ref().map(AsFd::as_fd));
        let retry = pauses
            .next()
            .map_or(until, |pause| (Instant::now() + pause).min(until));
        // The loop ends at the retry, or earlier with the event that matters.
        loop {
            ready(&descriptors, Some(retry));
            if let Some(signal) = signals.arrived() {
                return Next::Stop(128 + signal.as_raw());
            }
            if arrivals.as_ref().is_some_and(Arrivals::arrived) {
                pauses = self::pauses();
                break;
            }
            if Instant::now() >= retry {
                break;
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_pipewire_that_is_back_is_found_within_two_seconds_without_inotify() {
        assert_eq!(pauses().next(), Some(FIRST_PAUSE));
        assert_eq!(pauses().take(15).max(), Some(LONGEST_PAUSE));
    }
}
