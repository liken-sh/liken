//! One request and the lines that answer it, over as many connections as it
//! takes.

use std::io::{self, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use serde::Deserialize;

use crate::edits::Row;
use crate::error::Cause;
use crate::stop::Until;

// The pauses before the first and the later tries to connect again.
const FIRST_PAUSE: Duration = Duration::from_millis(50);
const LAST_PAUSE: Duration = Duration::from_secs(1);

const READ: usize = 16 << 10;

/// Any line of the agent. Which fields are there says which line it is.
#[derive(Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub(super) struct Line {
    pub changed: Option<i64>,
    pub site: String,
    pub durable: Option<i64>,
    pub overwritten: Option<Vec<Row>>,
    pub unnamed: u64,
    pub replaced: bool,
    pub caught_up: bool,
    error: Option<Refusal>,
}

#[derive(Debug, Deserialize)]
struct Refusal {
    reason: String,
    message: String,
}

/// The request has each connection for itself, so it needs no id, and every
/// answer and every error on the connection belongs to it. Only the end of the
/// connection takes a request back.
#[derive(Debug)]
pub(super) struct Conversation {
    socket: PathBuf,
    request: Option<Vec<u8>>,
    connection: Option<Connection>,
    pause: Duration,
}

#[derive(Debug)]
struct Connection {
    stream: UnixStream,
    began: Instant,
    unread: Vec<u8>,
}

// How a connection ends: for good, or so that another one can help.
enum End {
    Cause(Cause),
    Away(String),
}

impl Conversation {
    pub(super) fn new(socket: &Path, request: Option<Vec<u8>>) -> Self {
        Self {
            socket: socket.to_owned(),
            request: request.map(|mut line| {
                line.push(b'\n');
                line
            }),
            connection: None,
            pause: FIRST_PAUSE,
        }
    }

    /// Whether a whole line is here, so that `next` does not wait.
    pub(super) fn holds_line(&mut self) -> bool {
        let Some(connection) = &mut self.connection else {
            return false;
        };
        connection.take_in().is_ok() && connection.unread.contains(&b'\n')
    }

    /// The next line. When the connection ends, it makes another one and sends
    /// the request again.
    pub(super) fn next(&mut self, until: &Until) -> Result<Line, Cause> {
        let mut away = None;
        loop {
            if let Some(ended) = until.ended() {
                return Err(Cause::Ended(ended, away));
            }
            match self.line(until) {
                Ok(line) => return Ok(line),
                Err(End::Cause(cause)) => return Err(cause),
                Err(End::Away(why)) => away = Some(why),
            }
            if let Some(connection) = self.connection.take()
                && connection.began.elapsed() > LAST_PAUSE
            {
                self.pause = FIRST_PAUSE;
            }
            // Nothing says when the agent accepts connections again. inotify
            // reports the new socket before the agent listens on it. So this
            // tries again after a pause, and only while the agent is away.
            until.within(self.pause).sleep();
            self.pause = (2 * self.pause).min(LAST_PAUSE);
        }
    }

    fn line(&mut self, until: &Until) -> Result<Line, End> {
        let connection = match &mut self.connection {
            Some(connection) => connection,
            None => self
                .connection
                .insert(connect(&self.socket, self.request.as_deref())?),
        };
        let line = connection.line(until)?;
        let problem = |error| {
            let line = String::from_utf8_lossy(&line[..line.len().min(200)]);
            End::Cause(Cause::Line(format!(
                "reading the line {line:?} of the agent: {error}"
            )))
        };
        let line: Line = serde_json::from_slice(&line).map_err(problem)?;
        match line.error {
            Some(Refusal { reason, message }) => {
                Err(End::Cause(Cause::Refused { reason, message }))
            }
            None => Ok(line),
        }
    }
}

fn connect(socket: &Path, request: Option<&[u8]>) -> Result<Connection, End> {
    let refused = |error: io::Error| match error.kind() {
        // The path is too long for a socket, and no later try changes that.
        io::ErrorKind::InvalidInput => End::Cause(Cause::Io(error)),
        _ => End::Away(error.to_string()),
    };
    let mut stream = UnixStream::connect(socket).map_err(refused)?;
    // A request is far smaller than the buffer of a new socket, so this does
    // not wait. The agent can refuse the connection without reading anything.
    // The write then fails, and the reads get the refusal.
    let _ = stream.write_all(request.unwrap_or_default());
    stream.set_nonblocking(true).map_err(refused)?;
    Ok(Connection {
        stream,
        began: Instant::now(),
        unread: Vec::new(),
    })
}

impl Connection {
    fn line(&mut self, until: &Until) -> Result<Vec<u8>, End> {
        loop {
            if let Some(end) = self.unread.iter().position(|byte| *byte == b'\n') {
                return Ok(self.unread.drain(..=end).collect());
            }
            until
                .readable(self.stream.as_fd())
                .map_err(|ended| End::Cause(Cause::Ended(ended, None)))?;
            self.take_in()
                .map_err(|error| End::Away(error.to_string()))?;
        }
    }

    // Takes everything that has come in, and never waits. The end of the
    // connection is an error only when nothing came before it.
    fn take_in(&mut self) -> io::Result<()> {
        let mut block = [0; READ];
        let held = self.unread.len();
        loop {
            match self.stream.read(&mut block) {
                Ok(0) if self.unread.len() > held => return Ok(()),
                Ok(0) => return Err(io::Error::other("the agent closed the connection")),
                Ok(read) => self.unread.extend_from_slice(&block[..read]),
                Err(error) if error.kind() == io::ErrorKind::WouldBlock => return Ok(()),
                Err(error) if error.kind() == io::ErrorKind::Interrupted => {}
                Err(_) if self.unread.len() > held => return Ok(()),
                Err(error) => return Err(error),
            }
        }
    }
}
