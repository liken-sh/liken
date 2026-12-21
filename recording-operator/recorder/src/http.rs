//! `GET /state`: the state of the session as a stream of JSON lines.

use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream, ToSocketAddrs};
use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use crate::state::{Board, Reason, Seen};

/// The readers that the server has at one time. The operator is one, and
/// a person with curl is another.
const MOST_READERS: usize = 16;

/// How long a client may take to send its whole request, or to accept a
/// whole line. A client that sends one byte at a time would otherwise keep
/// its connection, and a few of them would keep every other reader out.
const PATIENCE: Duration = Duration::from_secs(10);

/// The longest request that the server reads.
const MOST_REQUEST_BYTES: u64 = 16 * 1024;

/// Listens on every address of the pod, IPv4 and IPv6, or on every IPv4
/// address when the machine has no IPv6.
pub fn listen(port: u16) -> io::Result<TcpListener> {
    let bind = |address: (&str, u16)| -> io::Result<TcpListener> {
        TcpListener::bind(&address.to_socket_addrs()?.collect::<Vec<_>>()[..])
    };
    bind(("::", port)).or_else(|_| bind(("0.0.0.0", port)))
}

/// Counts the connections that are open.
#[derive(Clone, Default)]
pub struct Readers(Arc<(Mutex<usize>, Condvar)>);

impl Readers {
    /// Counts one more, or returns `None` when there are too many.
    fn enter(&self) -> Option<Reader> {
        let mut count = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        if *count >= MOST_READERS {
            return None;
        }
        *count += 1;
        Some(Reader(self.clone()))
    }

    /// Waits until every connection has ended, for at most `limit`. The
    /// process would otherwise end before a reader has the last state.
    pub fn wait(&self, limit: Duration) {
        let count = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        let _ = self
            .0
            .1
            .wait_timeout_while(count, limit, |count| *count > 0);
    }
}

struct Reader(Readers);

impl Drop for Reader {
    fn drop(&mut self) {
        let (count, changed) = &*self.0.0;
        *count.lock().unwrap_or_else(PoisonError::into_inner) -= 1;
        changed.notify_all();
    }
}

/// Serves until the process ends, with a thread for each connection.
pub fn serve(listener: &TcpListener, board: &Board, readers: &Readers) {
    for connection in listener.incoming() {
        // An error here is about one connection that ended early, or
        // about too many open files. Another one can still succeed.
        let Ok(mut connection) = connection else {
            continue;
        };
        let Some(reader) = readers.enter() else {
            let _ = refuse(&mut connection, "503 Service Unavailable");
            continue;
        };
        let board = board.clone();
        thread::spawn(move || {
            // An error is a client that went away.
            let _ = respond(&connection, &board);
            drop(reader);
        });
    }
}

/// A connection on which everything must be done by a moment.
struct Timed<'a> {
    connection: &'a TcpStream,
    until: Instant,
}

impl<'a> Timed<'a> {
    fn new(connection: &'a TcpStream) -> Self {
        Self {
            connection,
            until: Instant::now() + PATIENCE,
        }
    }

    /// The time that is left. It's never zero, which would mean no limit to
    /// the socket.
    fn left(&self) -> io::Result<Option<Duration>> {
        match self.until.checked_duration_since(Instant::now()) {
            Some(left) if !left.is_zero() => Ok(Some(left)),
            _ => Err(io::ErrorKind::TimedOut.into()),
        }
    }
}

impl Read for Timed<'_> {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        self.connection.set_read_timeout(self.left()?)?;
        self.connection.read(buffer)
    }
}

impl Write for Timed<'_> {
    fn write(&mut self, buffer: &[u8]) -> io::Result<usize> {
        self.connection.set_write_timeout(self.left()?)?;
        self.connection.write(buffer)
    }

    fn flush(&mut self) -> io::Result<()> {
        self.connection.flush()
    }
}

fn respond(connection: &TcpStream, board: &Board) -> io::Result<()> {
    let mut timed = Timed::new(connection);
    let request = read_request(&mut timed)?;
    let mut words = request.split(' ');
    let (method, target) = (words.next(), words.next().unwrap_or_default());
    if target.split('?').next() != Some("/state") {
        return refuse(&mut timed, "404 Not Found");
    }
    if method != Some("GET") {
        return refuse(&mut timed, "405 Method Not Allowed\r\nAllow: GET");
    }
    stream(|| Timed::new(connection), board)
}

/// Returns the first line of a request, and reads the rest of its head,
/// so that closing the connection doesn't reset it.
fn read_request(connection: impl Read) -> io::Result<String> {
    let mut reader = BufReader::new(connection.take(MOST_REQUEST_BYTES));
    let mut first = String::new();
    reader.read_line(&mut first)?;
    let mut line = String::new();
    while reader.read_line(&mut line)? > 0 && !line.trim_end().is_empty() {
        line.clear();
    }
    Ok(first.trim_end().to_owned())
}

fn refuse(connection: &mut impl Write, status: &str) -> io::Result<()> {
    write!(
        connection,
        "HTTP/1.1 {status}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
    )
}

/// Sends each state in a chunk of its own. A stream that ends without
/// the last, empty chunk was cut off, so the client can tell a recorder
/// that died from one that finished. `connection` gives a writer for each
/// line.
fn stream<W: Write>(connection: impl Fn() -> W, board: &Board) -> io::Result<()> {
    connection().write_all(
        b"HTTP/1.1 200 OK\r\nContent-Type: application/x-ndjson\r\nCache-Control: no-store\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n",
    )?;
    let mut seen = Seen::default();
    loop {
        let Some((number, state)) = board.next(seen, PATIENCE) else {
            // While nothing changes, the last state again finds out
            // whether the client is still there.
            seen = Seen::default();
            continue;
        };
        seen = number;
        let mut line = serde_json::to_vec(&state)?;
        line.push(b'\n');
        // One write for each line, so a line isn't split into packets.
        let mut chunk = format!("{:x}\r\n", line.len()).into_bytes();
        chunk.extend_from_slice(&line);
        chunk.extend_from_slice(b"\r\n");
        connection().write_all(&chunk)?;
        if state.reason == Some(Reason::Stopped) {
            return connection().write_all(b"0\r\n\r\n");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::state::State;
    use std::os::unix::net::UnixStream;

    fn stopped() -> State {
        State::not_capturing(Reason::Stopped, "Done")
    }

    /// A server on the loopback interface, and one request to it.
    fn request(text: &str, board: &Board) -> TcpStream {
        let listener = listen(0).unwrap();
        let port = listener.local_addr().unwrap().port();
        let board = board.clone();
        thread::spawn(move || serve(&listener, &board, &Readers::default()));
        let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
        client.set_read_timeout(Some(PATIENCE)).unwrap();
        client.write_all(text.as_bytes()).unwrap();
        client
    }

    #[test]
    fn a_reader_gets_the_full_state_first_and_then_each_change_until_the_end() {
        let first = State::not_capturing(Reason::Connecting, "Waiting");
        let board = Board::new(first.clone());
        let client = request("GET /state HTTP/1.1\r\nHost: recorder\r\n\r\n", &board);
        let mut lines = BufReader::new(client).lines().map(Result::unwrap);

        let head: Vec<String> = lines.by_ref().take_while(|line| !line.is_empty()).collect();
        assert_eq!(head[0], "HTTP/1.1 200 OK");
        assert!(
            head.contains(&"Content-Type: application/x-ndjson".into()),
            "{head:?}"
        );

        let mut next = || {
            let bytes = usize::from_str_radix(&lines.next().unwrap(), 16).unwrap();
            if bytes == 0 {
                return None;
            }
            let line = lines.next().unwrap();
            assert_eq!(line.len() + 1, bytes);
            assert_eq!(lines.next().unwrap(), "");
            Some(serde_json::from_str::<State>(&line).unwrap())
        };
        assert_eq!(next(), Some(first));
        board.publish(stopped());
        assert_eq!(next(), Some(stopped()));
        assert_eq!(next(), None);
    }

    #[test]
    fn another_path_or_method_is_refused() {
        let board = Board::new(stopped());
        for (text, status) in [
            ("GET /status HTTP/1.1\r\n\r\n", "HTTP/1.1 404 Not Found"),
            (
                "POST /state HTTP/1.1\r\n\r\n",
                "HTTP/1.1 405 Method Not Allowed",
            ),
            ("\r\n\r\n", "HTTP/1.1 404 Not Found"),
        ] {
            let mut response = String::new();
            request(text, &board).read_to_string(&mut response).unwrap();
            assert_eq!(response.lines().next(), Some(status), "for {text:?}");
        }
    }

    #[test]
    fn connections_have_a_limit_and_the_end_waits_for_them() {
        let readers = Readers::default();
        let mut open: Vec<_> = (0..MOST_READERS)
            .map(|_| readers.enter().unwrap())
            .collect();
        assert!(readers.enter().is_none());
        open.pop();
        assert!(readers.enter().is_some());
        let ending = thread::spawn(move || drop(open));
        readers.wait(PATIENCE);
        assert_eq!(*readers.0.0.lock().unwrap(), 0);
        ending.join().unwrap();
    }

    #[test]
    fn a_client_that_keeps_sending_does_not_get_more_time() {
        let listener = listen(0).unwrap();
        let port = listener.local_addr().unwrap().port();
        let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
        let (server, _) = listener.accept().unwrap();
        client.write_all(b"GET /state").unwrap();
        let mut timed = Timed::new(&server);
        assert_eq!(timed.read(&mut [0; 3]).unwrap(), 3);
        // More bytes are there, and the time is over.
        timed.until = Instant::now();
        let error = timed.read(&mut [0; 3]).unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::TimedOut);
        let error = timed.write(b"line").unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::TimedOut);
    }

    #[test]
    fn a_stream_to_a_client_that_left_ends() {
        let board = Board::new(State::not_capturing(Reason::Connecting, "Waiting"));
        let (client, server) = UnixStream::pair().unwrap();
        drop(client);
        assert!(stream(|| &server, &board).is_err());
    }
}
