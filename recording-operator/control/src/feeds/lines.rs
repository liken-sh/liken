//! A stream of JSON lines: one connection after the other, for as long as somebody
//! wants to hear a program.
//!
//! Every program sends its last line again when nothing changes. So a connection that
//! is silent for longer is one whose other end is gone.

use std::time::Duration;

use bytes::{Buf, BytesMut};
use tokio::time::{Instant, sleep, sleep_until, timeout_at};

use super::http::{Answer, Client, Failure, Task, status_words};

/// The longest line, with its end.
const MOST_IN_A_LINE: usize = 64 * 1024;

/// The wait before the next connection. It begins at the first and doubles up to the
/// second. Nothing tells a client when a server listens again, and a person is
/// watching.
const FIRST_WAIT: Duration = Duration::from_millis(250);
const LONGEST_WAIT: Duration = Duration::from_secs(2);

/// What somebody does with the lines of a program. Each call has to return at once.
pub trait Hears: Send {
    /// Runs before each request.
    fn asks(&mut self) {}

    /// Takes a line. An error ends the connection.
    fn hear(&mut self, line: &[u8]) -> Result<(), String>;

    /// Runs whenever a connection ended, and when none began.
    fn ended(&mut self) {}
}

/// Where a stream is.
#[derive(Clone)]
pub struct LineStream {
    /// What an error calls the other end.
    pub program: &'static str,
    pub client: Client,
    pub address: String,
    pub path: String,
    /// How long the stream can go without a line.
    pub silence: Duration,
    /// Is set for a program that could send more lines than it should.
    pub paced: bool,
}

/// A stream that somebody follows. It ends when this is dropped.
pub struct Following {
    _task: Task,
}

impl LineStream {
    /// Follows the stream, and connects again whenever it ends.
    #[must_use]
    pub fn follow(self, mut hears: impl Hears + 'static) -> Following {
        let task = async move {
            let mut pace = self.paced.then(Pace::new);
            let mut wait = FIRST_WAIT;
            loop {
                self.listen(&mut hears, &mut pace, &mut wait).await;
                hears.ended();
                sleep(wait).await;
                wait = LONGEST_WAIT.min(2 * wait);
            }
        };
        Following {
            _task: Task(tokio::spawn(task)),
        }
    }

    /// Reads one connection's lines until it ends, and returns why it ended.
    async fn listen(
        &self,
        hears: &mut impl Hears,
        pace: &mut Option<Pace>,
        wait: &mut Duration,
    ) -> String {
        let program = self.program;
        let silent = || format!("the {program} sent nothing for {:?}", self.silence);
        let mut until = Instant::now() + self.silence;
        hears.asks();
        let mut answer = match timeout_at(until, self.client.get(&self.address, &self.path)).await {
            Err(_) => return silent(),
            Ok(Err(failure)) => return failure.to_string(),
            Ok(Ok(answer)) => answer,
        };
        if answer.status != 200 {
            let status = status_words(answer.status);
            return format!("the {program} answered GET {} with {status}", self.path);
        }
        let mut lines = Lines::new(MOST_IN_A_LINE);
        loop {
            // The end of a stream can be in the middle of a line, which then is the last
            // one.
            let (ended, why) = match timeout_at(until, lines.read(&mut answer)).await {
                Err(_) => (true, silent()),
                Ok(Err(failure)) => (true, failure.to_string()),
                Ok(Ok(false)) => (true, format!("the {program} ended the stream")),
                Ok(Ok(true)) => (false, String::new()),
            };
            loop {
                let line = match lines.take_line() {
                    Ok(Some(line)) => line,
                    Ok(None) if ended => match lines.rest() {
                        Some(line) => line,
                        None => return why,
                    },
                    Ok(None) => break,
                    Err(TooLong) => return format!("the {program} sent a line that is too long"),
                };
                if let Some(pace) = pace
                    && timeout_at(until, pace.wait()).await.is_err()
                {
                    return silent();
                }
                *wait = FIRST_WAIT;
                if let Err(why) = hears.hear(&line) {
                    return format!("decoding a line of the {program}'s {}: {why}", self.path);
                }
                until = Instant::now() + self.silence;
            }
        }
    }
}

/// A line has no end within the limit.
#[derive(Debug, PartialEq, Eq)]
pub struct TooLong;

/// Divides the parts of an answer into lines.
pub struct Lines {
    held: BytesMut,
    /// How much of `held` has no end of a line.
    looked: usize,
    most: usize,
}

impl Lines {
    /// `most` is the longest line, with its end.
    #[must_use]
    pub fn new(most: usize) -> Self {
        Self {
            held: BytesMut::new(),
            looked: 0,
            most,
        }
    }

    /// Reads the next part, and returns false at the end of the answer.
    pub async fn read(&mut self, answer: &mut Answer) -> Result<bool, Failure> {
        let Some(part) = answer.part().await? else {
            return Ok(false);
        };
        self.add(&part);
        Ok(true)
    }

    fn add(&mut self, part: &[u8]) {
        self.held.extend_from_slice(part);
    }

    /// Returns the next whole line without its end.
    pub fn take_line(&mut self) -> Result<Option<BytesMut>, TooLong> {
        let end = self.held[self.looked..]
            .iter()
            .position(|byte| *byte == b'\n')
            .map(|at| self.looked + at);
        match end {
            Some(end) if end < self.most => {
                let mut line = self.held.split_to(end);
                self.held.advance(1);
                self.looked = 0;
                without_return(&mut line);
                Ok(Some(line))
            }
            None if self.held.len() < self.most => {
                self.looked = self.held.len();
                Ok(None)
            }
            _ => Err(TooLong),
        }
    }

    /// Returns what has no end of a line, for the end of the answer.
    pub fn rest(&mut self) -> Option<BytesMut> {
        self.looked = 0;
        let mut line = self.held.split();
        if line.is_empty() {
            return None;
        }
        without_return(&mut line);
        Some(line)
    }
}

fn without_return(line: &mut BytesMut) {
    if line.last() == Some(&b'\r') {
        line.truncate(line.len() - 1);
    }
}

/// How long `MOST_AT_ONCE` lines take at least. The tuner sends one in that time, so
/// this is enough to catch up. A program that sends more has to wait, and can't take the
/// processor from the keys.
const PACE: Duration = Duration::from_millis(50);
const MOST_AT_ONCE: usize = 4;

/// Slows a program down that sends more lines than it should.
struct Pace {
    began: Instant,
    lines: usize,
}

impl Pace {
    fn new() -> Self {
        Self {
            began: Instant::now(),
            lines: 0,
        }
    }

    /// Returns when the next line can be read.
    async fn wait(&mut self) {
        if self.began.elapsed() >= PACE {
            (self.began, self.lines) = (Instant::now(), 0);
        }
        self.lines += 1;
        if self.lines > MOST_AT_ONCE {
            sleep_until(self.began + PACE).await;
            (self.began, self.lines) = (Instant::now(), 1);
        }
    }
}
