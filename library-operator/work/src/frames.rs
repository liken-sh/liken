//! The raw frames that an ffmpeg writes.

use std::io::{self, BufRead, BufReader};
use std::process::{ChildStdout, Command, Stdio};
use std::thread;

use crate::command::Killed;
use crate::limit::Limit;

/// An ffmpeg that writes the frames of a video on its stdout, one after the other. It doesn't
/// outlive the value.
pub struct Frames {
    child: Killed,
    stdout: ChildStdout,
    stderr: Option<thread::JoinHandle<()>>,
    limit: Limit,
}

impl Frames {
    /// Starts ffmpeg. `line` takes each line that it writes on stderr, on a thread of its own.
    pub fn open(
        command: &mut Command,
        limit: &Limit,
        mut line: impl FnMut(&str) + Send + 'static,
    ) -> io::Result<Self> {
        let mut child = Killed(
            command
                .stdin(Stdio::null())
                .stdout(Stdio::piped())
                .stderr(Stdio::piped())
                .spawn()?,
        );
        let missing = || io::Error::other("the command has no pipe");
        let stdout = child.0.stdout.take().ok_or_else(missing)?;
        let stderr = child.0.stderr.take().ok_or_else(missing)?;
        let stderr = thread::spawn(move || {
            let mut stderr = BufReader::new(stderr);
            let mut bytes = Vec::new();
            while stderr
                .read_until(b'\n', &mut bytes)
                .is_ok_and(|read| read > 0)
            {
                line(String::from_utf8_lossy(&bytes).trim_end());
                bytes.clear();
            }
        });
        Ok(Frames {
            child,
            stdout,
            stderr: Some(stderr),
            limit: limit.clone(),
        })
    }

    /// Reads one frame of this many bytes, and returns none after the last whole one.
    pub fn read(&mut self, bytes: usize) -> io::Result<Option<Vec<u8>>> {
        let mut frame = vec![0; bytes];
        let whole = self.limit.fill(&mut self.stdout, &mut frame)?;
        Ok(whole.then_some(frame))
    }

    /// Waits for the end of an ffmpeg that has written its last frame, and for its last line. The
    /// limit ends one that goes on.
    pub fn finish(mut self) -> Result<(), String> {
        let ended = self.child.wait(&self.limit);
        let status = ended.map_err(|failed| failed.to_string())?;
        if let Some(stderr) = self.stderr.take() {
            let _ = stderr.join();
        }
        if status.success() {
            return Ok(());
        }
        Err(format!("ffmpeg exited with {status}"))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use container::ending::Ending;
    use std::sync::mpsc::channel;
    use std::time::Duration;

    fn open(script: &str, limit: &Limit) -> (Frames, std::sync::mpsc::Receiver<String>) {
        let (send, lines) = channel();
        let mut command = Command::new("sh");
        command.args(["-c", script]);
        let frames = Frames::open(&mut command, limit, move |line| {
            let _ = send.send(line.to_string());
        });
        (frames.unwrap(), lines)
    }

    #[test]
    fn frames_come_one_by_one_and_a_part_of_one_is_none() {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let limit = Limit::until_the_end(&ending);
        let (mut frames, lines) = open("echo one >&2; printf aabbc; printf two >&2", &limit);

        assert_eq!(frames.read(2).unwrap(), Some(b"aa".to_vec()));
        assert_eq!(frames.read(2).unwrap(), Some(b"bb".to_vec()));
        assert_eq!(frames.read(2).unwrap(), None);
        frames.finish().unwrap();
        assert_eq!(lines.iter().collect::<Vec<_>>(), ["one", "two"]);
    }

    #[test]
    fn a_failure_says_how_ffmpeg_ended() {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let (mut frames, _lines) = open("exit 1", &Limit::until_the_end(&ending));

        assert_eq!(frames.read(2).unwrap(), None);
        assert_eq!(
            frames.finish().unwrap_err(),
            "ffmpeg exited with exit status: 1"
        );
    }

    #[test]
    fn the_end_cuts_a_read_short_and_ends_ffmpeg() {
        let (ending, end_now) = Ending::by_hand().unwrap();
        let (mut frames, lines) = open("exec sleep 600", &Limit::until_the_end(&ending));
        drop(end_now);

        assert!(frames.read(2).is_err());
        drop(frames);
        // The thread that reads stderr ends with the process, and its sender goes with it.
        assert!(lines.recv().is_err());
    }

    #[test]
    fn the_limit_ends_an_ffmpeg_that_goes_on_after_its_last_frame() {
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let limit = Limit::of(&ending, Duration::from_millis(200));
        let (mut frames, lines) = open("exec >&-; exec sleep 5", &limit);

        assert_eq!(frames.read(2).unwrap(), None);
        assert_eq!(frames.finish().unwrap_err(), "it took longer than 0s");
        assert!(lines.recv().is_err());
    }

    #[test]
    fn the_end_of_the_container_ends_an_ffmpeg_that_goes_on_after_its_last_frame() {
        let (ending, end_now) = Ending::by_hand().unwrap();
        let (mut frames, _lines) = open("exec >&-; exec sleep 5", &Limit::until_the_end(&ending));

        assert_eq!(frames.read(2).unwrap(), None);
        drop(end_now);
        let stopped = frames.finish().unwrap_err();
        assert_eq!(stopped, "the container was told to stop");
    }
}
