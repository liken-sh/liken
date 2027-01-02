//! One run of ffmpeg.

use crate::failure::words;
use crate::log;
use crate::tail::Tail;
use std::fs::File;
use std::path::{Path, PathBuf};
use std::process::{ExitStatus, Stdio};
use tokio::io::{AsyncRead, AsyncReadExt};
use tokio::process::{Child, ChildStdout, Command};
use tokio::task::JoinHandle;

/// ffmpeg, which ends at the latest when this goes away.
pub struct Encoder {
    program: PathBuf,
    child: Child,
    /// The encoded picture.
    pub output: ChildStdout,
    /// Reads what ffmpeg says.
    tail: JoinHandle<Tail>,
}

impl Encoder {
    /// Starts ffmpeg, and returns it with its stdin.
    pub fn start(program: &Path, arguments: &[String]) -> Result<(Self, File), String> {
        let failed = |error| {
            let (program, arguments) = (program.display(), arguments.join(" "));
            format!(
                "starting {program} {arguments}: fork/exec {program}: {}",
                words(error)
            )
        };
        let mut child = Command::new(program)
            .args(arguments)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .kill_on_drop(true)
            .spawn()
            .map_err(failed)?;
        let (Some(input), Some(output), Some(errors)) =
            (child.stdin.take(), child.stdout.take(), child.stderr.take())
        else {
            return Err("ffmpeg has no pipes".to_string());
        };
        // A thread writes the frames, so this end of the pipe blocks.
        let input = input.into_owned_fd().map_err(failed)?;
        let encoder = Encoder {
            program: program.to_path_buf(),
            child,
            output,
            tail: tokio::spawn(read_errors(errors)),
        };
        Ok((encoder, File::from(input)))
    }

    /// Kills it, for a client that left.
    pub fn kill(&mut self) {
        let _ = self.child.start_kill();
    }

    /// Waits for its end. An error says why it failed, or why a run with no output did.
    pub async fn end(mut self, wrote: bool) -> Result<(), String> {
        let status = self.child.wait().await;
        let cause = self.tail.await.unwrap_or_default().cause();
        let program = self.program.display();
        match status {
            Err(error) => Err(format!("{program}: {}", words(error))),
            Ok(status) if !status.success() => Err(format!("{program}: {}: {cause}", name(status))),
            Ok(_) if !wrote => Err(format!(
                "{program} exited with no error and wrote no bytes: {cause}"
            )),
            Ok(_) => Ok(()),
        }
    }
}

fn name(status: ExitStatus) -> String {
    match status.code() {
        Some(code) => format!("exit status {code}"),
        None => status.to_string(),
    }
}

/// Copies each line of ffmpeg into the log, and keeps the end.
async fn read_errors(mut errors: impl AsyncRead + Unpin) -> Tail {
    let mut tail = Tail::default();
    let mut bytes = vec![0; 4 << 10];
    while let Ok(count @ 1..) = errors.read(&mut bytes).await {
        tail.add(&bytes[..count]);
        for line in String::from_utf8_lossy(&bytes[..count]).lines() {
            if !line.trim().is_empty() {
                log::line(&format!("ffmpeg: {line}"));
            }
        }
    }
    tail
}
