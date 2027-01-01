//! The socket on which `follow-clock` says what the clock should do and hears
//! what it does.

use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::Shutdown;
use std::os::unix::fs::PermissionsExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use std::{fs, thread};

use serde::Serialize;

use crate::conductor::board::Board;
use crate::conductor::contract::{Command, Refusal};
use crate::conductor::inbox::Inbox;
use crate::http::Readers;
use crate::session::Invalid;

/// The longest line that a client can send.
const MOST_LINE_BYTES: u64 = 4096;

/// How long a client can take nothing before its connection ends.
const PATIENCE: Duration = Duration::from_secs(10);

/// How often the last state is sent again. The server notices a client that
/// left only when it writes.
const REPEAT: Duration = Duration::from_secs(10);

#[derive(Clone)]
pub struct Server {
    pub board: Board,
    pub commands: Inbox,
    /// Counts the connections.
    pub(crate) readers: Readers,
}

/// Creates the socket. Its directory belongs to the pod, and the container
/// beside this one can run as another user.
pub fn listen(path: &Path) -> io::Result<UnixListener> {
    // A container that restarts finds the socket of the one before it.
    match fs::remove_file(path) {
        Err(error) if error.kind() != io::ErrorKind::NotFound => return Err(error),
        _ => {}
    }
    let listener = UnixListener::bind(path)?;
    fs::set_permissions(path, fs::Permissions::from_mode(0o666))?;
    Ok(listener)
}

/// The end of a connection that writes. Both of its threads do.
type Out = Arc<Mutex<UnixStream>>;

impl Server {
    /// Serves until the process ends, with two threads for each connection.
    pub fn serve(&self, listener: &UnixListener) {
        for stream in listener.incoming() {
            let connection = stream.and_then(|stream| self.join(stream));
            if let Err(error) = connection {
                eprintln!("conductor: a connection to the socket failed: {error}");
            }
        }
    }

    fn join(&self, stream: UnixStream) -> io::Result<()> {
        let Some(reader) = self.readers.enter() else {
            return Err(io::Error::other("too many clients are connected already"));
        };
        stream.set_write_timeout(Some(PATIENCE))?;
        let out = Arc::new(Mutex::new(stream.try_clone()?));
        thread::spawn({
            let (board, out) = (self.board.clone(), Arc::clone(&out));
            move || {
                let _reader = reader;
                tell(&board, &out);
                let out = out.lock().unwrap_or_else(PoisonError::into_inner);
                let _ = out.shutdown(Shutdown::Both);
            }
        });
        let server = self.clone();
        thread::spawn(move || {
            server.hear(&stream, &out);
            // The thread that writes notices it at the next line.
            let _ = stream.shutdown(Shutdown::Both);
        });
        Ok(())
    }

    /// Passes on what a client says, until it leaves. That changes nothing about
    /// the clock.
    fn hear(&self, stream: &UnixStream, out: &Out) {
        let mut lines = BufReader::new(stream);
        // The desk can still have this one before it.
        let mut started = None;
        loop {
            let mut line = Vec::new();
            let read = (&mut lines)
                .take(MOST_LINE_BYTES)
                .read_until(b'\n', &mut line);
            if !matches!(read, Ok(1..)) || line.last() != Some(&b'\n') {
                return;
            }
            let command = Command::parse(&line).and_then(|command| match &command {
                Command::Enter { run, .. } if started.as_ref() != Some(run) => {
                    self.check_run(run).map(|()| command)
                }
                _ => Ok(command),
            });
            match command {
                Ok(command) => {
                    if let Command::Start { run, .. } = &command {
                        started = Some(run.clone());
                    }
                    eprintln!(
                        "conductor: got {}",
                        String::from_utf8_lossy(&line).trim_end()
                    );
                    self.commands.send(command);
                }
                Err(error) => {
                    eprintln!("conductor: refused a line: {error}");
                    if send(out, &Refusal::new(&line, &error)).is_err() {
                        return;
                    }
                }
            }
        }
    }

    fn check_run(&self, run: &str) -> Result<(), Invalid> {
        let (_, state) = self.board.newest();
        match state.run.as_deref() {
            Some(last) if last == run => Ok(()),
            Some(last) => Err(Invalid::new(format!("run: got {run:?}, want {last:?}"))),
            None => Err(Invalid::new(format!(
                "run: got {run:?}, and the clock has had no start yet"
            ))),
        }
    }
}

/// Sends the state now, after each change, and every 10 seconds.
fn tell(board: &Board, out: &Out) {
    let (mut seen, mut state) = board.newest();
    while send(out, &*state).is_ok() {
        match board.next(seen, REPEAT) {
            Some(next) => (seen, state) = next,
            None => return,
        }
    }
}

fn send(out: &Out, line: &impl Serialize) -> io::Result<()> {
    let mut json = serde_json::to_vec(line)?;
    json.push(b'\n');
    let mut out = out.lock().unwrap_or_else(PoisonError::into_inner);
    out.write_all(&json)
}

#[cfg(test)]
mod tests;
