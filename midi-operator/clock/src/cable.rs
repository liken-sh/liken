use std::array;
use std::io::{self, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use signal_hook::consts::{SIGINT, SIGTERM};

use crate::{MILLISECOND, Time};

/// How long a write may wait once the program has to end.
pub const FAREWELL: Time = 500 * MILLISECOND;

/// What a wait ended with. The bytes are in the buffer of the call.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Event {
    /// So many bytes of the clock.
    Clock(usize),
    /// So many bytes of another input, with its name, such as the keyboard in `chords`.
    Other(&'static str, usize),
    Deadline,
    /// The program has to end.
    Ended,
}

/// The open devices that a program reads, and its time.
pub trait Inputs {
    fn now(&self) -> Time;
    /// Whether the program has to end.
    fn ended(&self) -> bool;
    /// Waits until bytes come, the deadline passes, or the program has to end. A
    /// deadline that passed already gives no bytes of the clock, also when some wait.
    fn wait(&mut self, deadline: Option<Time>, buffer: &mut [u8]) -> Result<Event, String>;
}

/// An open device to send to. A write waits while the device is full.
pub trait Output {
    fn write(&mut self, message: &[u8]) -> Result<(), String>;
    /// Limits the writes from now on, because the program has to end.
    fn farewell(&mut self);
}

/// Hears that the program has to end: SIGTERM from the kubelet, or SIGINT.
pub struct Ending(UnixStream);

impl Ending {
    pub fn on_signals() -> Result<Self, String> {
        let failed = |error: io::Error| format!("waiting for SIGTERM: {}", error_text(&error));
        let (ending, told) = Self::pair().map_err(failed)?;
        for signal in [SIGTERM, SIGINT] {
            signal_hook::low_level::pipe::register(signal, told.try_clone().map_err(failed)?)
                .map_err(failed)?;
        }
        Ok(ending)
    }

    /// The program ends when a byte comes from the second one.
    pub fn pair() -> io::Result<(Self, UnixStream)> {
        let (hears, told) = UnixStream::pair()?;
        Ok((Self(hears), told))
    }

    pub fn try_clone(&self) -> Result<Self, String> {
        self.0
            .try_clone()
            .map(Self)
            .map_err(|error| error_text(&error))
    }

    fn came(&self) -> bool {
        // Nobody reads the byte, so the answer stays the same.
        let mut fds = [PollFd::new(&self.0, PollFlags::IN)];
        poll(&mut fds, Some(&Timespec::default())).is_ok_and(|ready| ready > 0)
    }

    /// Waits until the program has to end, or until a time passed. It returns
    /// whether the program has to end.
    pub fn wait(&self, time: Duration) -> bool {
        let deadline = Instant::now() + time;
        loop {
            let mut fds = [PollFd::new(&self.0, PollFlags::IN)];
            let left = deadline.saturating_duration_since(Instant::now());
            match poll(&mut fds, Some(&timespec(left))) {
                Ok(0) => return false,
                Ok(_) => return true,
                Err(_) => {} // A signal came, and its byte is there now.
            }
        }
    }
}

/// How many inputs a cable can have beside the clock.
const MOST_OTHERS: usize = 4;

/// An open MIDI device, or any file that a poll can wait for.
pub struct Cable<F> {
    device: F,
    path: String,
    others: Vec<(&'static str, F, String)>,
    ending: Ending,
    begun: Instant,
    limit: Option<Instant>,
}

impl<F: AsFd> Cable<F> {
    pub fn new(device: F, path: &str, ending: Ending) -> Self {
        Self {
            device,
            path: path.to_owned(),
            others: Vec::new(),
            ending,
            begun: Instant::now(),
            limit: None,
        }
    }

    /// Hears one more input, up to 4. The name is for its bytes and its errors.
    pub fn with_other(mut self, name: &'static str, device: F, path: &str) -> Self {
        assert!(
            self.others.len() < MOST_OTHERS,
            "{name} is one input too many"
        );
        self.others.push((name, device, path.to_owned()));
        self
    }
}

impl<F: AsFd> Inputs for Cable<F>
where
    for<'a> &'a F: Read,
{
    fn now(&self) -> Time {
        self.begun.elapsed().as_nanos() as Time
    }

    fn ended(&self) -> bool {
        self.ending.came()
    }

    fn wait(&mut self, deadline: Option<Time>, buffer: &mut [u8]) -> Result<Event, String> {
        loop {
            let left = deadline
                .map(|deadline| Duration::from_nanos((deadline - self.now()).max(0) as u64));
            let late = left == Some(Duration::ZERO);
            // The poll leaves out the places that no input has. An array, because no wait for
            // a tick may allocate.
            let mut fds: [PollFd; 2 + MOST_OTHERS] = array::from_fn(|place| match place {
                0 => PollFd::new(&self.ending.0, PollFlags::IN),
                _ => {
                    let other = place
                        .checked_sub(2)
                        .and_then(|other| self.others.get(other));
                    let device = other.map_or(&self.device, |(_, device, _)| device);
                    PollFd::new(device, PollFlags::IN)
                }
            });
            let count = 2 + self.others.len();
            if poll(&mut fds[..count], left.map(timespec).as_ref()).is_err() {
                continue; // A signal came, and its byte is there now.
            }
            let ready = fds.map(|fd| !fd.revents().is_empty());
            if ready[0] {
                return Ok(Event::Ended);
            }
            for ((name, other, path), _) in self
                .others
                .iter()
                .zip(&ready[2..])
                .filter(|(_, ready)| **ready)
            {
                let failed = |error| format!("reading the {name}: {error}");
                if let Some(length) = read(other, path, buffer).map_err(failed)? {
                    return Ok(Event::Other(name, length));
                }
            }
            if late {
                return Ok(Event::Deadline);
            }
            if ready[1]
                && let Some(length) = read(&self.device, &self.path, buffer)
                    .map_err(|error| format!("reading the clock: {error}"))?
            {
                return Ok(Event::Clock(length));
            }
        }
    }
}

/// Reads what is there. It returns nothing when another reader was faster.
fn read<F>(device: &F, path: &str, buffer: &mut [u8]) -> Result<Option<usize>, String>
where
    for<'a> &'a F: Read,
{
    let mut device = device;
    match device.read(buffer) {
        Ok(0) => Err("EOF".into()),
        Ok(length) => Ok(Some(length)),
        Err(error)
            if matches!(
                error.kind(),
                io::ErrorKind::WouldBlock | io::ErrorKind::Interrupted
            ) =>
        {
            Ok(None)
        }
        Err(error) => Err(format!("read {path}: {}", error_text(&error))),
    }
}

impl<F: AsFd> Output for Cable<F>
where
    for<'a> &'a F: Write,
{
    fn write(&mut self, mut message: &[u8]) -> Result<(), String> {
        while !message.is_empty() {
            let mut device = &self.device;
            match device.write(message) {
                Ok(0) => return Err(format!("write {}: unexpected EOF", self.path)),
                Ok(length) => message = &message[length..],
                Err(error) if error.kind() == io::ErrorKind::Interrupted => {}
                Err(error) if error.kind() == io::ErrorKind::WouldBlock => {
                    if !self.wait_for_room() {
                        return Err(format!("write {}: i/o timeout", self.path));
                    }
                }
                Err(error) => return Err(format!("write {}: {}", self.path, error_text(&error))),
            }
        }
        Ok(())
    }

    fn farewell(&mut self) {
        self.limit = Some(Instant::now() + Duration::from_nanos(FAREWELL as u64));
    }
}

impl<F: AsFd> Cable<F> {
    /// Waits until the device takes more, and returns false when the limit passed.
    fn wait_for_room(&mut self) -> bool {
        if self.limit.is_none() && self.ending.came() {
            self.limit = Some(Instant::now() + Duration::from_nanos(FAREWELL as u64));
        }
        let left = self
            .limit
            .map(|limit| limit.saturating_duration_since(Instant::now()));
        if left == Some(Duration::ZERO) {
            return false;
        }
        let mut fds = [
            PollFd::new(&self.device, PollFlags::OUT),
            PollFd::new(&self.ending.0, PollFlags::IN),
        ];
        let count = if left.is_none() { 2 } else { 1 };
        // Whatever ended the wait, the next write or the next wait finds it out.
        let _ = poll(&mut fds[..count], left.map(timespec).as_ref());
        true
    }
}

fn timespec(time: Duration) -> Timespec {
    Timespec {
        tv_sec: time.as_secs() as i64,
        tv_nsec: i64::from(time.subsec_nanos()),
    }
}

/// Says what the system said, such as "no such file or directory".
pub fn error_text(error: &io::Error) -> String {
    let text = error.to_string();
    let text = text.split(" (os error").next().unwrap_or_default();
    let mut letters = text.chars();
    match letters.next() {
        Some(first) => first.to_lowercase().chain(letters).collect(),
        None => text.to_owned(),
    }
}
