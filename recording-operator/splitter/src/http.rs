//! What the program serves: `GET /state`, a stream of JSON lines,
//! `PUT /without`, which says which parts are out, and `PUT /direct`, which
//! says whether people hear the phone itself.

use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream, ToSocketAddrs};
use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use serde::Serialize;

use crate::desk::Desk;
use crate::feed::Without;
use crate::state::Board;

/// The clients at one time. `control` is one, and a person with curl is
/// another.
const MOST_CLIENTS: usize = 16;

/// How long a client may take to send its whole request, or to accept a
/// whole line. A client that sends one byte at a time would otherwise keep
/// its connection, and a few of them would keep the others out.
const PATIENCE: Duration = Duration::from_secs(10);

/// The longest request that the server reads, with its body.
const MOST_REQUEST_BYTES: u64 = 16 * 1024;

/// Listens on every address of the pod, IPv4 and IPv6, or on every IPv4
/// address when the machine has no IPv6.
pub fn listen(port: u16) -> io::Result<TcpListener> {
    let bind = |address: (&str, u16)| -> io::Result<TcpListener> {
        TcpListener::bind(&address.to_socket_addrs()?.collect::<Vec<_>>()[..])
    };
    bind(("::", port)).or_else(|_| bind(("0.0.0.0", port)))
}

#[derive(Clone)]
pub struct Server {
    board: Board,
    /// `None` when `model.json` can't be read, so that no part has a name.
    without: Option<Without>,
    /// `None` when `model.json` can't be read, so that no song ever plays.
    desk: Option<Desk>,
    clients: Clients,
}

/// How many connections there are now.
#[derive(Clone, Default)]
struct Clients(Arc<(Mutex<usize>, Condvar)>);

/// One connection, counted until it ends.
struct Client(Clients);

impl Clients {
    /// Returns `None` when there are too many.
    fn enter(&self) -> Option<Client> {
        let mut count = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        if *count >= MOST_CLIENTS {
            return None;
        }
        *count += 1;
        Some(Client(self.clone()))
    }
}

impl Drop for Client {
    fn drop(&mut self) {
        let (count, changed) = &*self.0.0;
        *count.lock().unwrap_or_else(PoisonError::into_inner) -= 1;
        changed.notify_all();
    }
}

impl Server {
    pub fn new(board: Board, without: Option<Without>, desk: Option<Desk>) -> Self {
        Self {
            board,
            without,
            desk,
            clients: Clients::default(),
        }
    }

    /// Serves until the process ends, with a thread for each connection.
    pub fn serve(&self, listener: &TcpListener) {
        for connection in listener.incoming() {
            // An error here is about one connection that ended early, or
            // about too many open files. Another one can still succeed.
            let Ok(mut connection) = connection else {
                continue;
            };
            let Some(client) = self.clients.enter() else {
                let _ = answer(&mut connection, "503 Service Unavailable", "");
                continue;
            };
            let server = self.clone();
            thread::spawn(move || {
                let _client = client;
                // An error is a client that went away.
                let _ = server.respond(&connection);
            });
        }
    }

    /// Waits until every client has the end of its stream, for at most
    /// `limit`. The process would otherwise end before that.
    pub fn wait(&self, limit: Duration) {
        let (count, changed) = &*self.clients.0;
        let count = count.lock().unwrap_or_else(PoisonError::into_inner);
        let _ = changed.wait_timeout_while(count, limit, |count| *count > 0);
    }

    fn respond(&self, connection: &TcpStream) -> io::Result<()> {
        // Each line is one write, and goes out at once.
        connection.set_nodelay(true)?;
        let mut timed = Timed::new(connection);
        let request = read_request(&mut timed)?;
        match (request.method.as_str(), request.path.as_str()) {
            ("GET", "/state") => stream_state(|| Timed::new(connection), &self.board),
            (_, "/state") => answer(&mut timed, "405 Method Not Allowed\r\nAllow: GET", ""),
            ("PUT", "/without") => {
                let (status, message) = self.put_without(&request.body);
                answer(&mut timed, status, &message)
            }
            (_, "/without") => answer(&mut timed, "405 Method Not Allowed\r\nAllow: PUT", ""),
            ("PUT", "/direct") => {
                let (status, message) = self.put_direct(&request.body);
                answer(&mut timed, status, &message)
            }
            (_, "/direct") => answer(&mut timed, "405 Method Not Allowed\r\nAllow: PUT", ""),
            _ => answer(&mut timed, "404 Not Found", ""),
        }
    }

    fn put_direct(&self, body: &[u8]) -> (&'static str, String) {
        match serde_json::from_slice(body) {
            Ok(direct) => {
                if let Some(desk) = &self.desk {
                    desk.set_direct(direct);
                }
                ("204 No Content", String::new())
            }
            Err(error) => {
                let message = format!("reading true or false as JSON: {error}");
                ("400 Bad Request", message)
            }
        }
    }

    fn put_without(&self, body: &[u8]) -> (&'static str, String) {
        let Some(without) = &self.without else {
            let message = "the model has no parts yet, and GET /state says why";
            return ("503 Service Unavailable", message.into());
        };
        let names: Vec<String> = match serde_json::from_slice(body) {
            Ok(names) => names,
            Err(error) => {
                let message = format!("reading the names of the parts as a JSON array: {error}");
                return ("400 Bad Request", message);
            }
        };
        match without.set(&names) {
            Ok(()) => ("204 No Content", String::new()),
            Err(message) => ("400 Bad Request", message),
        }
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

#[derive(Debug, PartialEq)]
struct Request {
    method: String,
    path: String,
    body: Vec<u8>,
}

/// Reads a whole request, so that closing the connection doesn't reset it.
fn read_request(connection: impl Read) -> io::Result<Request> {
    let mut reader = BufReader::new(connection.take(MOST_REQUEST_BYTES));
    let mut first = String::new();
    reader.read_line(&mut first)?;
    let mut length = 0u64;
    let mut line = String::new();
    while reader.read_line(&mut line)? > 0 && !line.trim_end().is_empty() {
        if let Some((name, value)) = line.split_once(':')
            && name.eq_ignore_ascii_case("content-length")
        {
            length = value.trim().parse().unwrap_or(0);
        }
        line.clear();
    }
    let mut body = Vec::new();
    reader.take(length).read_to_end(&mut body)?;
    let mut words = first.split_whitespace();
    let mut word = || words.next().unwrap_or_default();
    let (method, target) = (word(), word());
    Ok(Request {
        method: method.to_owned(),
        path: target.split('?').next().unwrap_or_default().to_owned(),
        body,
    })
}

/// Answers with a line of text, or with none.
fn answer(connection: &mut impl Write, status: &str, message: &str) -> io::Result<()> {
    let mut head = format!("HTTP/1.1 {status}\r\nConnection: close\r\n");
    // This status has no body, and says so by itself.
    if !status.starts_with("204") {
        let length = if message.is_empty() {
            0
        } else {
            message.len() + 1
        };
        head.push_str(&format!(
            "Content-Type: text/plain; charset=utf-8\r\nContent-Length: {length}\r\n"
        ));
    }
    head.push_str("\r\n");
    if !message.is_empty() {
        head.push_str(message);
        head.push('\n');
    }
    connection.write_all(head.as_bytes())
}

/// Sends one line in a chunk of its own.
fn send_line(connection: &mut impl Write, line: &impl Serialize) -> io::Result<()> {
    let mut line = serde_json::to_vec(line)?;
    line.push(b'\n');
    // One write for each line, so a line isn't split into packets.
    let mut chunk = format!("{:x}\r\n", line.len()).into_bytes();
    chunk.extend_from_slice(&line);
    chunk.extend_from_slice(b"\r\n");
    connection.write_all(&chunk)
}

/// Sends each state until the splitter ends. `connection` gives a writer for
/// each line.
fn stream_state<W: Write>(connection: impl Fn() -> W, board: &Board) -> io::Result<()> {
    connection().write_all(
        b"HTTP/1.1 200 OK\r\nContent-Type: application/x-ndjson\r\nCache-Control: no-store\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n",
    )?;
    let mut seen = 0;
    while let Some(line) = board.next(&mut seen, PATIENCE) {
        send_line(&mut connection(), &line)?;
    }
    // A stream that ends without this last, empty chunk was cut off, so the
    // client can tell a splitter that died from one that was stopped.
    connection().write_all(b"0\r\n\r\n")
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::model;
    use crate::state::{Condition, tests::line};

    /// A server on a port of this machine.
    fn serve(without: Option<Without>) -> (std::net::SocketAddr, Board) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = listener.local_addr().unwrap();
        let board = Board::default();
        let server = Server::new(board.clone(), without, None);
        thread::spawn(move || server.serve(&listener));
        (address, board)
    }

    fn example() -> Option<Without> {
        Some(Without::new(&model::tests::example()))
    }

    fn ask(address: std::net::SocketAddr, request: &str, body: &str) -> String {
        let mut connection = TcpStream::connect(address).unwrap();
        write!(
            connection,
            "{request} HTTP/1.1\r\nHost: splitter\r\ncontent-length: {}\r\n\r\n{body}",
            body.len()
        )
        .unwrap();
        let mut answer = String::new();
        connection.read_to_string(&mut answer).unwrap();
        answer
    }

    #[test]
    fn a_put_takes_the_parts_out_and_a_wrong_one_says_why() {
        let (address, _) = serve(example());
        for (body, status, message) in [
            (
                include_str!("../testdata/without.json"),
                "204 No Content",
                "",
            ),
            ("[]", "204 No Content", ""),
            (
                "[\"Vocals\"]",
                "400 Bad Request",
                "got part \"Vocals\", want some of drums",
            ),
            ("\"vocals\"", "400 Bad Request", "as a JSON array"),
            ("", "400 Bad Request", "as a JSON array"),
        ] {
            let answer = ask(address, "PUT /without", body);
            assert!(
                answer.starts_with(&format!("HTTP/1.1 {status}\r\n")),
                "{answer}"
            );
            assert!(answer.contains(message), "{answer}");
        }
    }

    #[test]
    fn a_put_changes_the_mode_and_a_wrong_one_does_not() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = listener.local_addr().unwrap();
        let desk = Desk::new(1_000, 7.8, 2, 1e-3);
        let server = Server::new(Board::default(), example(), Some(desk.clone()));
        thread::spawn(move || server.serve(&listener));
        for (body, status, direct) in [
            ("true", "204 No Content", true),
            ("\"false\"", "400 Bad Request", true),
            ("", "400 Bad Request", true),
            ("false\n", "204 No Content", false),
            ("1", "400 Bad Request", false),
            ("[true]", "400 Bad Request", false),
        ] {
            let answer = ask(address, "PUT /direct", body);
            assert!(
                answer.starts_with(&format!("HTTP/1.1 {status}\r\n")),
                "{answer}"
            );
            assert_eq!(answer.contains("true or false"), status.starts_with("400"));
            assert_eq!(desk.look().direct, direct, "after {body:?}");
        }
    }

    #[test]
    fn without_a_model_no_part_can_be_out() {
        let (address, _) = serve(None);
        let answer = ask(address, "PUT /without", "[]");
        assert!(answer.starts_with("HTTP/1.1 503 "), "{answer}");
        // The mode needs no parts.
        let answer = ask(address, "PUT /direct", "true");
        assert!(answer.starts_with("HTTP/1.1 204 "), "{answer}");
    }

    #[test]
    fn another_path_or_method_is_refused() {
        let (address, _) = serve(example());
        for (request, status) in [
            ("GET /", "404 Not Found"),
            ("PUT /state", "405 Method Not Allowed\r\nAllow: GET"),
            ("GET /without", "405 Method Not Allowed\r\nAllow: PUT"),
            ("POST /direct", "405 Method Not Allowed\r\nAllow: PUT"),
        ] {
            let answer = ask(address, request, "");
            assert!(
                answer.starts_with(&format!("HTTP/1.1 {status}")),
                "{answer}"
            );
        }
    }

    #[test]
    fn the_state_is_a_stream_of_lines_that_ends_when_the_splitter_does() {
        let (address, board) = serve(example());
        board.publish(line(Condition::Playing, Some(-3.0)));
        let connection = TcpStream::connect(address).unwrap();
        write!(&connection, "GET /state?x HTTP/1.1\r\n\r\n").unwrap();
        let mut reader = BufReader::new(connection);
        let mut read_until = |text: &str| {
            let mut line = String::new();
            while !line.contains(text) {
                line.clear();
                assert!(reader.read_line(&mut line).unwrap() > 0, "no {text:?}");
            }
        };
        read_until("application/x-ndjson");
        read_until("\"state\":\"playing\"");
        board.publish(line(Condition::Silent, None));
        read_until("\"state\":\"silent\"");
        board.close();
        read_until("0\r\n");
    }

    #[test]
    fn too_many_clients_are_refused_until_one_leaves() {
        let (address, board) = serve(example());
        board.publish(line(Condition::Playing, None));
        let clients: Vec<TcpStream> = (0..MOST_CLIENTS)
            .map(|_| {
                let connection = TcpStream::connect(address).unwrap();
                write!(&connection, "GET /state HTTP/1.1\r\n\r\n").unwrap();
                let mut first = [0; 8];
                (&connection).read_exact(&mut first).unwrap();
                connection
            })
            .collect();
        let mut answer = String::new();
        // The server doesn't read the request of a client that it refuses,
        // so the connection can end with a reset.
        let _ = TcpStream::connect(address)
            .unwrap()
            .read_to_string(&mut answer);
        assert!(answer.starts_with("HTTP/1.1 503 "), "{answer}");
        drop(clients);
    }
}
