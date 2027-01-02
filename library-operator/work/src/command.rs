//! A command that ends with the limit of the work.

use std::fmt;
use std::io::{self, Read};
use std::os::unix::process::ExitStatusExt;
use std::process::{Child, Command, ExitStatus, Stdio};
use std::thread;

use rustix::process::{Pid, PidfdFlags, pidfd_open};

use crate::limit::{Cut, Limit};

/// What a command wrote, and how it ended.
pub struct Output {
    pub status: ExitStatus,
    pub stdout: Vec<u8>,
    pub stderr: String,
}

/// Why there is no output.
#[derive(Debug)]
pub enum Failed {
    /// The command could not be started.
    Start(io::Error),
    /// The limit ended it.
    Cut(Cut),
}

impl fmt::Display for Failed {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Failed::Start(error) => error.fmt(text),
            Failed::Cut(cut) => cut.fmt(text),
        }
    }
}

impl std::error::Error for Failed {}

/// Runs a command to its end and returns what it wrote. The limit kills it.
pub fn output(command: &mut Command, limit: &Limit) -> Result<Output, Failed> {
    limit.check().map_err(Failed::Cut)?;
    let mut child = Killed(
        command
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .map_err(Failed::Start)?,
    );
    // Each pipe has a reader of its own, so the command never waits for a full one.
    let stdout = reader(child.0.stdout.take());
    let stderr = reader(child.0.stderr.take());
    let ended = pidfd_open(Pid::from_child(&child.0), PidfdFlags::empty())
        .map_err(|error| Failed::Start(error.into()))?;
    limit.ready(&ended).map_err(Failed::Cut)?;
    let status = child.0.wait().map_err(Failed::Start)?;
    Ok(Output {
        status,
        stdout: stdout.join().unwrap_or_default(),
        stderr: String::from_utf8_lossy(&stderr.join().unwrap_or_default()).into(),
    })
}

fn reader(pipe: Option<impl Read + Send + 'static>) -> thread::JoinHandle<Vec<u8>> {
    thread::spawn(move || {
        let mut bytes = Vec::new();
        if let Some(mut pipe) = pipe {
            let _ = pipe.read_to_end(&mut bytes);
        }
        bytes
    })
}

/// A child that doesn't outlive the value. A decode that nobody reads any more would hold its
/// memory beside the next one.
pub struct Killed(pub Child);

impl Drop for Killed {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

/// How a command ended, for a message: `exit status 1`, or `signal 9` for one that the kernel
/// killed.
pub fn ended(status: ExitStatus) -> String {
    match (status.code(), status.signal()) {
        (Some(code), _) => format!("exit status {code}"),
        (None, Some(signal)) => format!("signal {signal}"),
        (None, None) => status.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use container::ending::Ending;
    use std::time::Duration;

    fn shell(script: &str) -> Command {
        let mut command = Command::new("sh");
        command.args(["-c", script]);
        command
    }

    #[test]
    fn a_command_returns_what_it_wrote_and_how_it_ended() {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let limit = Limit::until_the_end(&ending);
        for (script, text) in [
            ("echo out; echo err >&2; exit 3", "exit status 3"),
            ("echo out; echo err >&2; kill -KILL $$", "signal 9"),
        ] {
            let output = output(&mut shell(script), &limit).unwrap();

            assert_eq!(output.stdout, b"out\n");
            assert_eq!(output.stderr, "err\n");
            assert_eq!(ended(output.status), text);
        }
    }

    #[test]
    fn a_command_that_is_not_there_says_so() {
        let (ending, _end_now) = Ending::by_hand().unwrap();

        let failed = output(
            &mut Command::new("/no/such/program"),
            &Limit::until_the_end(&ending),
        );

        assert!(matches!(failed, Err(Failed::Start(_))));
    }

    #[test]
    fn the_limit_kills_a_command_that_goes_on() {
        let (ending, end_now) = Ending::by_hand().unwrap();
        let limit = Limit::of(&ending, Duration::from_millis(50));

        let late = output(&mut shell("exec sleep 600"), &limit);
        assert!(matches!(late, Err(Failed::Cut(Cut::TookTooLong(_)))));
        drop(end_now);
        let stopped = output(&mut shell("exec sleep 600"), &Limit::until_the_end(&ending));
        assert!(matches!(stopped, Err(Failed::Cut(Cut::Stopped))));
    }
}
