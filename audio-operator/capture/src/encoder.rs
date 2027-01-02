//! One run of flac or opusenc.
//!
//! Both write their output through stdio, which fills a block before it writes to a pipe, so a tap
//! of a silent Sink would deliver nothing until its end. coreutils has a library that turns this
//! off, and its `stdbuf` loads it in the same way.

use crate::graph::Found;
use crate::request::{Format, Request};
use crate::settings::Settings;
use std::process::Stdio;
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncReadExt};
use tokio::process::{Child, ChildStdin, ChildStdout, Command};
use tokio::task::JoinHandle;
use tokio::time::timeout;

/// How long an encoder can take after its output ended. It has nothing left to do then.
const ENDS_WITHIN: Duration = Duration::from_secs(1);

/// How much of a line the log can have. A program can write a line of any length.
const LINE: usize = 200;

/// The command of a format, or nothing for WAV.
pub fn command(request: &Request, found: &Found) -> Option<Vec<String>> {
    let (rate, channels) = (found.rate, found.channels);
    let words = match request.format {
        Format::Wav => return None,
        // flac can't go back in a pipe, so the file has no number of samples and no checksum.
        // RFC 9639 allows both.
        Format::Flac => format!(
            "flac --force-raw-format --endian=little --sign=signed --bps=16 \
             --channels={channels} --sample-rate={rate} --stdout -"
        ),
        Format::Opus => {
            let bitrate = request.bitrate.map(|rate| format!("--bitrate {rate} "));
            let bitrate = bitrate.unwrap_or_default();
            format!(
                "opusenc --raw --raw-bits 16 --raw-rate {rate} --raw-chan {channels} {bitrate}- -"
            )
        }
    };
    Some(words.split_whitespace().map(str::to_string).collect())
}

/// An encoder, which ends at the latest when this goes away.
pub struct Encoder {
    child: Child,
    /// The last line of its stderr.
    says: JoinHandle<String>,
}

/// How an encoder ended.
#[derive(Debug, PartialEq, Eq)]
pub struct Ended {
    /// Its exit status, or nothing when a signal ended it.
    pub status: Option<i32>,
    /// The last line that it wrote to its stderr. flac and opusenc write there when all is well
    /// too.
    pub line: String,
}

impl Encoder {
    /// Starts a command, and returns its two pipes.
    pub fn start(
        command: &[String],
        settings: &Settings,
    ) -> Result<(Self, ChildStdin, ChildStdout), String> {
        let (program, arguments) = command.split_first().ok_or("the command is empty")?;
        let mut child = Command::new(program)
            .args(arguments)
            .env("PATH", &settings.path)
            .env("LD_PRELOAD", &settings.stdbuf)
            .env("_STDBUF_O", "0")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .kill_on_drop(true)
            .spawn()
            .map_err(|error| match error.kind() {
                std::io::ErrorKind::NotFound => format!(
                    "running {program}: exec: \"{program}\": executable file not found in $PATH:"
                ),
                _ => format!("running {program}: {error}"),
            })?;
        let (Some(input), Some(output), Some(errors)) =
            (child.stdin.take(), child.stdout.take(), child.stderr.take())
        else {
            return Err(format!("{program} has no pipes"));
        };
        let encoder = Encoder {
            child,
            says: tokio::spawn(last_line(errors)),
        };
        Ok((encoder, input, output))
    }

    /// Kills it, for a client that left.
    pub fn kill(&mut self) {
        let _ = self.child.start_kill();
    }

    /// Waits for its end, and kills it when that takes too long.
    pub async fn end(mut self) -> Ended {
        let mut status = timeout(ENDS_WITHIN, self.child.wait()).await;
        if status.is_err() {
            self.kill();
            status = Ok(self.child.wait().await);
        }
        let status = status.ok().and_then(Result::ok);
        // A child of the encoder can hold the pipe open.
        let line = timeout(ENDS_WITHIN, self.says).await;
        Ended {
            status: status.and_then(|status| status.code()),
            line: line.ok().and_then(Result::ok).unwrap_or_default(),
        }
    }
}

/// Reads a stderr to its end, and keeps its last line that isn't blank. opusenc writes its
/// progress over one line again and again, with a carriage return.
async fn last_line(mut errors: impl AsyncRead + Unpin) -> String {
    let mut last = Vec::new();
    let mut line = Vec::new();
    let mut bytes = vec![0; 4 << 10];
    while let Ok(count @ 1..) = errors.read(&mut bytes).await {
        for byte in &bytes[..count] {
            if matches!(byte, b'\n' | b'\r') {
                keep(&mut last, &mut line);
            } else if line.len() < LINE {
                line.push(*byte);
            }
        }
    }
    keep(&mut last, &mut line);
    String::from_utf8_lossy(&last).trim().to_string()
}

fn keep(last: &mut Vec<u8>, line: &mut Vec<u8>) {
    if !line.trim_ascii().is_empty() {
        last.clone_from(line);
    }
    line.clear();
}

#[cfg(test)]
mod tests {
    use super::*;

    async fn line(written: &str) -> String {
        last_line(written.as_bytes()).await
    }

    #[tokio::test]
    async fn the_log_has_the_last_line_that_is_not_blank() {
        for (written, want) in [
            (
                "flac 1.5.0\n\nERROR: no such rate\n  \n",
                "ERROR: no such rate",
            ),
            ("Encoding\r 10%\r 20%\r", "20%"),
            ("without an end", "without an end"),
            ("", ""),
        ] {
            assert_eq!(line(written).await, want);
        }
        assert_eq!(line(&"x".repeat(5000)).await.len(), LINE);
    }

    fn run(script: &str) -> (Encoder, ChildStdin, ChildStdout) {
        let command = ["sh", "-c", script].map(str::to_string);
        let mut settings = Settings::read(|name| std::env::var(name).ok());
        settings.stdbuf = "".into();
        Encoder::start(&command, &settings).expect("an encoder")
    }

    #[tokio::test]
    async fn the_end_has_the_status_and_the_last_line() {
        let (encoder, input, _output) = run("cat; echo why >&2; exit 3");
        drop(input);
        let want = Ended {
            status: Some(3),
            line: "why".to_string(),
        };
        assert_eq!(encoder.end().await, want);
    }

    #[tokio::test]
    async fn an_encoder_that_does_not_end_is_killed() {
        let (encoder, _input, _output) = run("exec sleep 1000");
        assert_eq!(encoder.end().await.status, None);
    }

    #[tokio::test]
    async fn an_encoder_writes_each_byte_at_once() {
        let (encoder, input, mut output) =
            run("printf '%s %s' \"${LD_PRELOAD-none}\" \"$_STDBUF_O\"");
        let mut read = String::new();
        output.read_to_string(&mut read).await.expect("reading");
        assert_eq!(read, " 0");
        drop(input);
        encoder.end().await;
    }
}
