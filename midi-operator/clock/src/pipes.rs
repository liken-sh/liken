//! Pipes that stand for the MIDI devices of a program in a test. A test that waits for
//! something that never comes fails here, and doesn't hang.

use std::fs::{File, OpenOptions};
use std::io::{ErrorKind, Read, Write};
use std::path::Path;
use std::process::{Child, Command, ExitStatus};
use std::sync::mpsc::{Receiver, channel};
use std::thread;
use std::time::{Duration, Instant};

use std::os::unix::fs::OpenOptionsExt;
use std::os::unix::net::UnixStream;

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::fs::{CWD, Mode, OFlags, mkfifoat};

use crate::Ending;

/// Longer than a busy machine ever takes.
const LIMIT: Duration = Duration::from_secs(20);

/// Makes a pipe that nobody has open. A program that opens it waits for the other side.
pub fn make(directory: &Path, name: &str) -> String {
    let path = directory.join(name);
    mkfifoat(CWD, &path, Mode::RWXU).expect("a pipe");
    path.display().to_string()
}

/// The other side of a device: the one that sends the clock, or the synthesizer.
pub struct Pipe {
    pub path: String,
    file: File,
}

impl Pipe {
    pub fn new(directory: &Path, name: &str) -> Self {
        Self::open(&make(directory, name))
    }

    /// Opened to read and write, a pipe waits for nobody.
    pub fn open(path: &str) -> Self {
        let mut how = OpenOptions::new();
        how.read(true).write(true);
        how.custom_flags(OFlags::NONBLOCK.bits().cast_signed());
        Self {
            path: path.to_owned(),
            file: how.open(path).expect("the pipe opens"),
        }
    }

    pub fn send(&mut self, bytes: &[u8]) {
        self.file.write_all(bytes).expect("the pipe has room");
    }

    /// The next bytes that the program writes.
    pub fn read<const N: usize>(&mut self) -> [u8; N] {
        let mut bytes = [0; N];
        let mut count = 0;
        while count < N {
            let mut fds = [PollFd::new(&self.file, PollFlags::IN)];
            let limit = Timespec {
                tv_sec: LIMIT.as_secs().cast_signed(),
                tv_nsec: 0,
            };
            let ready = poll(&mut fds, Some(&limit)).expect("a poll");
            assert!(ready > 0, "only {:02X?} came", &bytes[..count]);
            count += self.file.read(&mut bytes[count..]).expect("a read");
        }
        bytes
    }

    /// What the program wrote and nobody has read.
    pub fn rest(&mut self) -> Vec<u8> {
        let mut bytes = Vec::new();
        let ended = self.file.read_to_end(&mut bytes);
        assert_eq!(ended.unwrap_err().kind(), ErrorKind::WouldBlock);
        bytes
    }

    /// Writes until no more fits, so that the next write waits.
    pub fn fill(&mut self) {
        while self.file.write(&[0]).is_ok() {}
    }

    /// Waits until the program has read all that this side sent.
    pub fn wait_until_read(&self) {
        wait_until("the program reads the pipe", || {
            rustix::io::ioctl_fionread(&self.file).expect("a pipe") == 0
        });
    }
}

fn wait_until(what: &str, mut is_so: impl FnMut() -> bool) {
    let begun = Instant::now();
    while !is_so() {
        assert!(begun.elapsed() < LIMIT, "it never happens that {what}");
        thread::sleep(Duration::from_millis(1));
    }
}

/// Runs something in a thread of its own, because it can take forever when it's wrong.
pub fn limited<T: Send + 'static>(run: impl FnOnce() -> T + Send + 'static) -> T {
    in_thread(run)
        .recv_timeout(LIMIT)
        .expect("it panics, or takes too long")
}

fn in_thread<T: Send + 'static>(run: impl FnOnce() -> T + Send + 'static) -> Receiver<T> {
    let (sender, result) = channel();
    thread::spawn(move || sender.send(run()));
    result
}

/// A program that runs in the process of its test.
pub struct Running {
    told: UnixStream,
    result: Receiver<Result<(), String>>,
}

impl Running {
    pub fn start(run: impl FnOnce(&Ending) -> Result<(), String> + Send + 'static) -> Self {
        let (ending, told) = Ending::pair().expect("a pair of sockets");
        let result = in_thread(move || run(&ending));
        Self { told, result }
    }

    /// Tells the program to end, as SIGTERM does.
    pub fn tell(&mut self) {
        self.told.write_all(&[0]).expect("the program hears it");
    }

    pub fn result(self) -> Result<(), String> {
        self.result
            .recv_timeout(LIMIT)
            .expect("the program panics, or takes too long to end")
    }

    pub fn end(mut self) -> Result<(), String> {
        self.tell();
        self.result()
    }
}

/// A program that runs in a process of its own.
pub struct Process(Child);

impl Process {
    pub fn start(program: &mut Command) -> Self {
        Self(program.spawn().expect("the program starts"))
    }

    /// Ends the program as the kubelet does. In a container, the program is process 1, and
    /// Linux drops a signal that this one has no handler for. So it has to have one.
    pub fn tell(&self) {
        const SIGTERM_BIT: u64 = 1 << 14;
        let status = format!("/proc/{}/status", self.0.id());
        wait_until("the program has a handler for SIGTERM", || {
            let text = std::fs::read_to_string(&status).unwrap_or_default();
            let caught = text.lines().find_map(|line| line.strip_prefix("SigCgt:"));
            caught
                .and_then(|caught| u64::from_str_radix(caught.trim(), 16).ok())
                .is_some_and(|caught| caught & SIGTERM_BIT != 0)
        });
        let kill = Command::new("kill").arg(self.0.id().to_string()).status();
        assert!(kill.expect("kill").success());
    }

    pub fn result(mut self) -> ExitStatus {
        let mut ended = None;
        wait_until("the program ends", || {
            ended = self.0.try_wait().expect("a child");
            ended.is_some()
        });
        ended.expect("the program ended")
    }

    pub fn end(self) -> ExitStatus {
        self.tell();
        self.result()
    }
}

/// A test that fails leaves no program behind.
impl Drop for Process {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}
