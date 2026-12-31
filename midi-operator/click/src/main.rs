//! The click plays a wood block on each beat of a MIDI clock. It's the smallest useful
//! sequencer, and any language that can read and write a file can do the same.

mod click;

use std::env;
use std::fs::{File, OpenOptions};
use std::io::{self, ErrorKind, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::process::ExitCode;
use std::time::{Duration, Instant};

use click::Click;
use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::fs::{OFlags, fcntl_getfl, fcntl_setfl};
use signal_hook::consts::{SIGINT, SIGTERM};
use signal_hook::low_level::pipe;

/// How long a write may wait once the program has to end.
const FAREWELL: Duration = Duration::from_millis(500);

fn main() -> ExitCode {
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("click: {error}");
            ExitCode::FAILURE
        }
    }
}

/// Opens what the claim gave this container, and plays until SIGTERM comes.
fn run() -> Result<(), String> {
    let variable = |name: &str| env::var(name).unwrap_or_default();
    let channel = variable("MIDI_CHANNEL_OUT");
    let channel = channel
        .parse()
        .ok()
        .filter(|number| (1..=16).contains(number))
        .ok_or_else(|| {
            format!("MIDI_CHANNEL_OUT is {channel:?}, want a MIDI channel from 1 to 16")
        })?;

    // A signal writes a byte to this socket, so one poll can wait for it too. This comes
    // first, because an open can wait, and Linux drops a signal that process 1 of a
    // container doesn't handle.
    let (ending, signal) = UnixStream::pair().map_err(|error| error.to_string())?;
    for each in [SIGTERM, SIGINT] {
        let signal = signal.try_clone().map_err(|error| error.to_string())?;
        pipe::register(each, signal).map_err(|error| error.to_string())?;
    }

    // One virtual cable can carry both directions, and the two names are then the same.
    let (from, to) = (variable("MIDI_DEVICE_CLOCK"), variable("MIDI_DEVICE_OUT"));
    let clock = open(&from, OpenOptions::new().read(true).write(from == to))
        .map_err(|error| format!("opening the clock in MIDI_DEVICE_CLOCK: open {from}: {error}"))?;
    let out = if from == to {
        clock.try_clone()
    } else {
        open(&to, OpenOptions::new().write(true))
    }
    .map_err(|error| format!("opening the output in MIDI_DEVICE_OUT: open {to}: {error}"))?;
    Cables {
        clock,
        out,
        ending,
        limit: None,
    }
    .play(&mut Click::new(channel))
}

/// Opens a device whose reads and writes return at once.
fn open(path: &str, how: &OpenOptions) -> io::Result<File> {
    let device = how.open(path)?;
    fcntl_setfl(&device, fcntl_getfl(&device)? | OFlags::NONBLOCK)?;
    Ok(device)
}

struct Cables<Out> {
    clock: File,
    out: Out,
    ending: UnixStream,
    limit: Option<Instant>, // when a write has to give up
}

impl<Out: Write + AsFd> Cables<Out> {
    fn play(&mut self, click: &mut Click) -> Result<(), String> {
        let played = self.follow(click);
        // The note ends, also after a write that failed.
        click.stop();
        self.limit = Some(Instant::now() + FAREWELL);
        played.and(self.send(click))
    }

    fn follow(&mut self, click: &mut Click) -> Result<(), String> {
        let mut bytes = [0; 256];
        loop {
            let mut ready = [
                PollFd::new(&self.ending, PollFlags::IN),
                PollFd::new(&self.clock, PollFlags::IN),
            ];
            // Without a patience, the poll waits forever.
            let count = match poll(&mut ready, click.patience().map(timespec).as_ref()) {
                Err(_) => continue, // A signal came, and its byte is there now.
                Ok(count) => count,
            };
            if !ready[0].revents().is_empty() {
                return Ok(());
            }
            if count == 0 {
                click.nothing_came();
            } else {
                match self.clock.read(&mut bytes) {
                    Ok(0) => return Err("reading the clock: EOF".into()),
                    Ok(length) => bytes[..length].iter().for_each(|&byte| click.receive(byte)),
                    Err(error) if error.kind() == ErrorKind::WouldBlock => {}
                    Err(error) => return Err(format!("reading the clock: {error}")),
                }
            }
            self.send(click)?;
        }
    }

    /// Writes the messages of the click. A write waits while the device is full.
    fn send(&mut self, click: &mut Click) -> Result<(), String> {
        for message in click.messages.drain(..) {
            let mut rest = &message[..];
            while !rest.is_empty() {
                match self.out.write(rest) {
                    Ok(0) => return Err("sending a note to the output: it takes nothing".into()),
                    Ok(length) => rest = &rest[length..],
                    Err(error) if error.kind() == ErrorKind::WouldBlock => self.wait_for_room()?,
                    Err(error) => return Err(format!("sending a note to the output: {error}")),
                }
            }
        }
        Ok(())
    }

    /// Waits until the device takes more, and gives up soon after SIGTERM.
    fn wait_for_room(&mut self) -> Result<(), String> {
        let left = self
            .limit
            .map(|limit| limit.saturating_duration_since(Instant::now()));
        if left == Some(Duration::ZERO) {
            return Err("sending a note to the output: i/o timeout".into());
        }
        let mut ready = [
            PollFd::new(&self.out, PollFlags::OUT),
            PollFd::new(&self.ending, PollFlags::IN),
        ];
        let watched = if self.limit.is_none() { 2 } else { 1 };
        let _ = poll(&mut ready[..watched], left.map(timespec).as_ref());
        if self.limit.is_none() && !ready[1].revents().is_empty() {
            self.limit = Some(Instant::now() + FAREWELL);
        }
        Ok(())
    }
}

fn timespec(time: Duration) -> Timespec {
    Timespec {
        tv_sec: time.as_secs() as i64,
        tv_nsec: i64::from(time.subsec_nanos()),
    }
}

#[cfg(test)]
mod tests;
