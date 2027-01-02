//! A directory for one test, and a shell script in the place of a daemon.

use std::ffi::OsString;
use std::fs::{self, File};
use std::io::Read;
use std::os::fd::AsFd;
use std::path::PathBuf;
use std::process::Command;
use std::time::{Duration, Instant};

use rustix::fs::{CWD, FileType, Mode, OFlags, mknodat, open};
use rustix::process::{Pid, Signal, kill_process, test_kill_process};

use crate::daemon::ready;

/// How long a test waits for something that has to happen.
pub const LIMIT: Duration = Duration::from_secs(20);

pub struct Scene {
    directory: tempfile::TempDir,
    /// The daemon writes a line here when it runs.
    starts: File,
}

impl Default for Scene {
    fn default() -> Scene {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("starts");
        mknodat(CWD, &path, FileType::Fifo, Mode::from(0o600), 0).unwrap();
        // With both ends open here, neither side waits for the other.
        let starts = open(
            &path,
            OFlags::RDWR | OFlags::NONBLOCK | OFlags::CLOEXEC,
            Mode::empty(),
        )
        .unwrap();
        Scene {
            directory,
            starts: starts.into(),
        }
    }
}

impl Scene {
    pub fn path(&self, name: &str) -> PathBuf {
        self.directory.path().join(name)
    }

    /// Writes the script as a program, and returns its path. `$STARTS` is where the script says
    /// that it runs. With no script, no program is there.
    pub fn daemon(&self, script: &str) -> OsString {
        let program = self.path("daemon");
        if !script.is_empty() {
            let (text, starts, pid) = (self.path("script"), self.path("starts"), self.path("pid"));
            let header = format!(
                "#!/bin/sh\nSTARTS={}\necho $$ > {}\n",
                starts.display(),
                pid.display()
            );
            fs::write(&text, header + script).unwrap();
            // Another process writes the program. Linux runs no program that is open for
            // writing, and a child that another test starts can hold a file of this process open.
            let installed = Command::new("install")
                .args(["-m", "755"])
                .args([&text, &program])
                .status();
            assert!(installed.unwrap().success());
        }
        program.into()
    }

    /// Waits for the next start of the daemon.
    pub fn started(&mut self) {
        let until = Instant::now() + LIMIT;
        // One byte at a time, because two starts can be in the pipe.
        let mut byte = [0];
        loop {
            match self.starts.read(&mut byte) {
                Ok(1) if byte == *b"\n" => return,
                Ok(_) => {}
                Err(_) => {
                    assert!(Instant::now() < until, "the daemon did not start");
                    ready(&[self.starts.as_fd()], Some(until));
                }
            }
        }
    }

    /// The starts that nobody waited for.
    pub fn more_starts(&mut self) -> usize {
        let mut lines = Vec::new();
        let _ = self.starts.read_to_end(&mut lines);
        lines.iter().filter(|byte| **byte == b'\n').count()
    }

    /// The process id of the daemon that started last.
    pub fn pid(&self) -> i32 {
        fs::read_to_string(self.path("pid"))
            .unwrap()
            .trim()
            .parse()
            .unwrap()
    }

    /// Waits until the daemon that started last has ended, and its parent knows its status. The
    /// kernel has no event for the second.
    pub fn reaped(&self) {
        let until = Instant::now() + LIMIT;
        while test_kill_process(Pid::from_raw(self.pid()).unwrap()).is_ok() {
            assert!(Instant::now() < until, "nobody waited for the daemon");
            std::thread::yield_now();
        }
    }

    /// Sends a signal to the daemon that started last.
    pub fn signal(&self, signal: Signal) {
        kill_process(Pid::from_raw(self.pid()).unwrap(), signal).unwrap();
    }
}
