//! Several raw MIDI devices that one thread reads.

use std::io;
use std::os::fd::{AsFd, OwnedFd};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, Instant};

use rustix::event::{EventfdFlags, PollFd, PollFlags, Timespec, eventfd, poll};
use rustix::io::Errno;

use crate::midi::device::{Device, Stamp};
use crate::midi::parser::{Heard, Parser};
use crate::time::monotonic;

/// How long to wait before opening a device again. The node in the
/// container's `/dev` stays as it is when the device leaves and comes back,
/// and an unprivileged container gets no uevents, so there is no event to
/// wait for.
const RETRY: Duration = Duration::from_secs(5);

/// A port to read, and the path of its device, or why there is none.
#[derive(Clone, Debug)]
pub struct Source {
    pub name: String,
    pub path: Result<PathBuf, String>,
}

/// How to find and open the devices of ports.
#[derive(Clone, Copy)]
pub struct Devices {
    /// Returns the value of an environment variable, which a claim for a port
    /// sets to the path of the device.
    pub find: fn(&str) -> Option<PathBuf>,
    pub open: fn(&Path) -> io::Result<Device>,
}

impl Devices {
    /// The devices that the container's claims give it.
    pub const CLAIMED: Self = Self {
        find: |variable| std::env::var_os(variable).map(PathBuf::from),
        open: Device::open,
    };

    pub fn source(&self, name: &str, variable: &str) -> Source {
        let path = (self.find)(variable).filter(|path| !path.as_os_str().is_empty());
        Source {
            name: name.into(),
            path: path.ok_or_else(|| {
                format!("{variable} is not set, because the container has no claim for it")
            }),
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub enum Status {
    Open(Stamp),
    /// There is no device.
    Missing(String),
    /// The device refused to open, or failed a read.
    Failed(String),
}

/// Ends the wait of the thread that reads the ports.
#[derive(Clone)]
pub struct Wake(Arc<OwnedFd>);

impl Wake {
    pub fn new() -> io::Result<Self> {
        let flags = EventfdFlags::NONBLOCK | EventfdFlags::CLOEXEC;
        Ok(Self(Arc::new(eventfd(0, flags)?)))
    }

    /// Never blocks. It fails only when the counter is full, and then the
    /// reader is awake already.
    pub fn wake(&self) {
        let _ = rustix::io::write(&*self.0, &1u64.to_ne_bytes());
    }

    fn clear(&self) {
        let _ = rustix::io::read(&*self.0, &mut [0; 8]);
    }
}

struct Port {
    path: Result<PathBuf, String>,
    device: Option<Device>,
    status: Status,
    parser: Parser,
    retry_at: Option<Instant>,
}

pub struct Ports {
    /// One for each device.
    ports: Vec<Port>,
    /// The index in `ports` of each source.
    sources: Vec<usize>,
    devices: Devices,
    retry: Duration,
}

impl Ports {
    /// Opens every device that there is. Sources can name the same device,
    /// such as a keyboard that plays two instruments. It's then open once,
    /// because a hardware port refuses a second reader, and each of the
    /// sources gets all of its messages.
    pub fn new(sources: Vec<Source>, devices: Devices) -> Self {
        let mut ports = Self {
            ports: Vec::new(),
            sources: Vec::new(),
            devices,
            retry: RETRY,
        };
        for Source { path, .. } in sources {
            let known = ports.ports.iter().position(|port| port.path == path);
            ports.sources.push(known.unwrap_or(ports.ports.len()));
            if known.is_none() {
                ports.ports.push(Port {
                    status: Status::Missing(path.clone().err().unwrap_or_default()),
                    retry_at: path.is_ok().then(Instant::now),
                    path,
                    device: None,
                    parser: Parser::default(),
                });
            }
        }
        ports.open_again();
        ports
    }

    #[cfg(test)]
    pub fn with_retry(mut self, retry: Duration) -> Self {
        self.retry = retry;
        for port in &mut self.ports {
            port.retry_at = port.retry_at.map(|_| Instant::now());
        }
        self
    }

    /// The status of each source.
    pub fn statuses(&self) -> impl Iterator<Item = &Status> {
        self.sources.iter().map(|port| &self.ports[*port].status)
    }

    fn open_again(&mut self) {
        let now = Instant::now();
        for port in &mut self.ports {
            if let (Some(at), Ok(path)) = (port.retry_at, &port.path)
                && at <= now
            {
                match (self.devices.open)(path) {
                    Ok(device) => {
                        port.status = Status::Open(device.stamp());
                        port.device = Some(device);
                        port.parser = Parser::default();
                        port.retry_at = None;
                    }
                    Err(error) => {
                        port.status = status_of(&error, path);
                        port.retry_at = Some(now + self.retry);
                    }
                }
            }
        }
    }

    /// Waits until a port has something, `wake` is used, or the time is
    /// over.
    pub fn wait(&mut self, wake: &Wake, limit: Option<Duration>) {
        let now = Instant::now();
        let retry = self.ports.iter().filter_map(|port| port.retry_at).min();
        let limit = [limit, retry.map(|at| at.saturating_duration_since(now))]
            .into_iter()
            .flatten()
            .min()
            .and_then(|limit| Timespec::try_from(limit).ok());
        let open: Vec<usize> = (0..self.ports.len())
            .filter(|index| self.ports[*index].device.is_some())
            .collect();
        let mut waiting = vec![PollFd::new(&*wake.0, PollFlags::IN)];
        for device in self.ports.iter().filter_map(|port| port.device.as_ref()) {
            waiting.push(PollFd::from_borrowed_fd(device.as_fd(), PollFlags::IN));
        }
        // A signal ends the wait early, and the caller comes back.
        let _ = poll(&mut waiting, limit.as_ref());
        // A device that left without a last byte fails no read by itself.
        let gone = PollFlags::ERR | PollFlags::HUP | PollFlags::NVAL;
        let left: Vec<usize> = waiting[1..]
            .iter()
            .zip(open)
            .filter(|(ready, _)| {
                ready.revents().intersects(gone) && !ready.revents().contains(PollFlags::IN)
            })
            .map(|(_, index)| index)
            .collect();
        drop(waiting);
        for index in left {
            self.ports[index].leaving();
        }
        wake.clear();
    }

    /// Reads what every port has, and opens the ones that are due again.
    /// `heard` gets the number of the source, the time, and the message or
    /// the loss. A port that leaves is a loss, too.
    pub fn read(&mut self, mut heard: impl FnMut(usize, u64, Heard)) {
        for (index, port) in self.ports.iter_mut().enumerate() {
            let sources = || (0..).zip(&self.sources).filter(|(_, port)| **port == index);
            port.read(self.retry, &mut |at, what| {
                for (source, _) in sources() {
                    heard(source, at, what);
                }
            });
        }
        self.open_again();
    }
}

impl Port {
    /// Makes the next read fail.
    fn leaving(&mut self) {
        self.status = Status::Failed(String::new());
    }

    fn read(&mut self, retry: Duration, heard: &mut impl FnMut(u64, Heard)) {
        let Some(device) = &mut self.device else {
            return;
        };
        let parser = &mut self.parser;
        let mut last = 0;
        let result = device.read(|at, bytes| {
            last = at;
            for byte in bytes {
                parser.push(at, *byte, heard);
            }
        });
        let error = match result {
            Ok(true) => {
                if device.overruns() > 0 {
                    parser.reset();
                    heard(last, Heard::Lost);
                }
                return;
            }
            Ok(false) if matches!(self.status, Status::Open(_)) => return,
            Ok(false) => Errno::NODEV.into(),
            Err(error) => error,
        };
        self.device = None;
        if let Ok(path) = &self.path {
            self.status = status_of(&error, path);
        }
        self.retry_at = Some(Instant::now() + retry);
        heard(monotonic(), Heard::Lost);
    }
}

fn status_of(error: &io::Error, path: &Path) -> Status {
    let message = format!("reading {}: {error}", path.display());
    let missing = [Errno::NOENT, Errno::NODEV, Errno::NXIO];
    if missing
        .map(|errno| Some(errno.raw_os_error()))
        .contains(&error.raw_os_error())
    {
        Status::Missing(message)
    } else {
        Status::Failed(message)
    }
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use crate::midi::device::tests::{Cable, open_framed};
    use tempfile::TempDir;

    /// Opens FIFOs as devices with frames. The path stands in place of the
    /// variable.
    pub const FRAMED: Devices = Devices {
        find: |path| Some(path.into()),
        open: open_framed,
    };

    fn source(name: &str, path: PathBuf) -> Source {
        Source {
            name: name.into(),
            path: Ok(path),
        }
    }

    /// What the ports have now. A loss has no bytes, and no time, because
    /// the test doesn't know when it was found.
    fn heard(ports: &mut Ports) -> Vec<(usize, u64, Vec<u8>)> {
        let mut all = Vec::new();
        ports.read(|port, at, what| {
            all.push(match what {
                Heard::Message(bytes) => (port, at, bytes.to_vec()),
                Heard::Lost => (port, 0, Vec::new()),
            });
        });
        all
    }

    fn two_cables() -> (TempDir, Cable, Cable, Ports) {
        let directory = tempfile::tempdir().unwrap();
        let keys = Cable::new(directory.path(), "keys");
        let panel = Cable::new(directory.path(), "panel");
        let sources = vec![
            source("keys", keys.path.clone()),
            source("panel", panel.path.clone()),
        ];
        let ports = Ports::new(sources, FRAMED).with_retry(Duration::ZERO);
        (directory, keys, panel, ports)
    }

    #[test]
    fn each_port_has_its_own_messages_and_its_own_running_status() {
        let (_directory, mut keys, mut panel, mut ports) = two_cables();
        let wake = Wake::new().unwrap();
        keys.play(1, &[0x90, 60, 100]);
        panel.play(2, &[0xF0, 1]);
        panel.play(3, &[2, 0xF7]);
        keys.play(4, &[60, 0]);
        ports.wait(&wake, None);
        assert_eq!(
            heard(&mut ports),
            [
                (0, 1, vec![0x90, 60, 100]),
                (0, 4, vec![0x90, 60, 0]),
                (1, 2, vec![0xF0, 1, 2, 0xF7]),
            ]
        );
    }

    #[test]
    fn sources_of_one_device_each_get_every_message() {
        let directory = tempfile::tempdir().unwrap();
        let mut keys = Cable::new(directory.path(), "keys");
        let sources = ["piano", "strings"].map(|name| source(name, keys.path.clone()));
        let mut ports = Ports::new(sources.to_vec(), FRAMED);
        keys.play(1, &[0xC0, 1]);
        keys.play(2, &[0xC0, 2]);
        let first = |port| [(port, 1, vec![0xC0, 1]), (port, 2, vec![0xC0, 2])];
        let mut all = heard(&mut ports);
        all.sort();
        assert_eq!(all, [first(0), first(1)].concat());
        keys.player = None;
        ports.wait(&Wake::new().unwrap(), None);
        assert_eq!(heard(&mut ports), [(0, 0, vec![]), (1, 0, vec![])]);
        assert!(ports.statuses().all(|s| matches!(s, Status::Failed(_))));
        assert_eq!(ports.statuses().count(), 2);
    }

    #[test]
    fn a_port_that_leaves_is_a_loss_and_goes_on_when_it_is_back() {
        let (_directory, mut keys, mut panel, mut ports) = two_cables();
        let wake = Wake::new().unwrap();
        keys.player = None;
        ports.wait(&wake, None);
        assert_eq!(heard(&mut ports), [(0, 0, vec![])]);
        panel.play(5, &[0xC0, 1]);
        keys.plug_in();
        // This also opens the first port again.
        assert_eq!(heard(&mut ports).last(), Some(&(1, 5, vec![0xC0, 1])));
        keys.play(6, &[0xC0, 2]);
        ports.wait(&wake, None);
        assert_eq!(heard(&mut ports), [(0, 6, vec![0xC0, 2])]);
        assert!(ports.statuses().all(|s| *s == Status::Open(Stamp::Kernel)));
    }

    #[test]
    fn a_port_without_a_device_says_why() {
        let sources = vec![
            Devices::CLAIMED.source("keys", "MIDI_DEVICE_THAT_NO_CLAIM_SETS"),
            source("panel", "/dev/there-is-no-such-device".into()),
            source("pads", "/dev/null/pads".into()),
        ];
        let mut ports = Ports::new(sources, Devices::CLAIMED);
        assert_eq!(heard(&mut ports), []);
        let statuses: Vec<&Status> = ports.statuses().collect();
        assert!(
            matches!(
                statuses[..],
                [Status::Missing(keys), Status::Missing(panel), Status::Failed(_)]
                    if keys.starts_with("MIDI_DEVICE_THAT_NO_CLAIM_SETS is not set")
                        && panel.contains("/dev/there-is-no-such-device")
            ),
            "got {statuses:?}"
        );
    }

    #[test]
    fn another_thread_ends_the_wait() {
        let (_directory, _keys, _panel, mut ports) = two_cables();
        let wake = Wake::new().unwrap();
        wake.wake();
        ports.wait(&wake, None);
        assert_eq!(heard(&mut ports), []);
    }
}
