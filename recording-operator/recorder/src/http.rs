//! What the program serves. `record` has `GET /state` and `GET /levels`, as
//! streams of JSON lines, and `GET /overview` and `GET /clocks`, each as one document.
//! `listen` has `GET /notes`, and `tuner` has a `GET /state` of its own. Both are streams too.
//! `chords` has `GET /state` and `GET /model` as streams, `GET /chords` as one document, and
//! `GET /healthz` for the kubelet.

use std::io::{self, BufRead, BufReader, BufWriter, Read, Write};
use std::net::{TcpListener, TcpStream, ToSocketAddrs};
use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use rustix::net::sockopt::set_socket_send_buffer_size;
use serde::Serialize;

use crate::beside::Beside;
use crate::chords::program::Chords;
use crate::chords::server as chords;
use crate::clocks::Clocks;
use crate::levels::Levels;
use crate::listen::Listener;
use crate::notes::keeper;
use crate::overview;
use crate::state::{Board, Reason, Seen};
use crate::tuner::program::Tuner;

/// The readers that each stream has at one time. The operator is one, and
/// a person with curl is another.
const MOST_READERS: usize = 16;

/// How long a client may take to send its whole request, or to accept a
/// whole line. A client that sends one byte at a time would otherwise keep
/// its connection, and a few of them would keep every other reader out.
pub(crate) const PATIENCE: Duration = Duration::from_secs(10);

/// How many bytes of levels the kernel may keep for a reader that is too
/// slow. By default it keeps up to 4 MiB for each connection. Those count
/// toward the memory limit of the pod, so a few stuck readers could end the
/// recording. The lines are also old by the time that such a reader gets
/// them.
const LEVELS_BUFFER_BYTES: usize = 16 * 1024;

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

/// Counts the connections that do one thing.
#[derive(Clone, Default)]
pub(crate) struct Readers(Arc<(Mutex<usize>, Condvar)>);

impl Readers {
    /// Counts one more, or returns `None` when there are too many.
    pub(crate) fn enter(&self) -> Option<Reader> {
        let mut count = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        if *count >= MOST_READERS {
            return None;
        }
        *count += 1;
        Some(Reader(self.clone()))
    }

    pub(crate) fn count(&self) -> usize {
        *self.0.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Waits until every connection has ended, for at most `limit`.
    pub(crate) fn wait(&self, limit: Duration) {
        let count = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        let _ = self
            .0
            .1
            .wait_timeout_while(count, limit, |count| *count > 0);
    }
}

pub(crate) struct Reader(Readers);

impl Drop for Reader {
    fn drop(&mut self) {
        let (count, changed) = &*self.0.0;
        *count.lock().unwrap_or_else(PoisonError::into_inner) -= 1;
        changed.notify_all();
    }
}

/// The parts of the overview.
#[derive(Clone)]
pub struct Overview {
    /// The names of the tracks.
    pub names: Arc<[String]>,
    pub beside: Beside,
    pub notes: keeper::Overview,
}

/// What a path serves.
#[derive(Clone)]
enum Content {
    State(Board),
    Levels(Levels),
    Overview(Overview),
    Clocks(Clocks),
    Notes(Listener),
    Tuner(Tuner),
    Chords(Chords, chords::Path),
}

/// Each path has its own limit. The operator depends on the state, so
/// readers of the levels can't take a connection away from it.
#[derive(Clone)]
struct Route {
    path: &'static str,
    content: Content,
    readers: Readers,
}

/// What the server needs for every connection.
#[derive(Clone)]
pub struct Server {
    routes: Vec<Route>,
    /// The clients that haven't sent their whole request yet.
    arriving: Readers,
}

impl Server {
    /// The server of `record`.
    pub fn of_session(board: Board, levels: Levels, overview: Overview, clocks: Clocks) -> Self {
        Self::new(vec![
            ("/state", Content::State(board)),
            ("/levels", Content::Levels(levels)),
            ("/overview", Content::Overview(overview)),
            ("/clocks", Content::Clocks(clocks)),
        ])
    }

    /// The server of `listen`.
    pub fn of_notes(listener: Listener) -> Self {
        Self::new(vec![("/notes", Content::Notes(listener))])
    }

    /// The server of `tuner`.
    pub fn of_tuner(tuner: Tuner) -> Self {
        Self::new(vec![("/state", Content::Tuner(tuner))])
    }

    /// The server of `chords`.
    pub fn of_chords(finder: &Chords) -> Self {
        let content = |(path, each)| (path, Content::Chords(finder.clone(), each));
        Self::new(chords::PATHS.map(content).into())
    }

    fn new(contents: Vec<(&'static str, Content)>) -> Self {
        let route = |(path, content)| Route {
            path,
            content,
            readers: Readers::default(),
        };
        Self {
            routes: contents.into_iter().map(route).collect(),
            arriving: Readers::default(),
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
            let Some(arriving) = self.arriving.enter() else {
                let _ = refuse(&mut connection, BUSY);
                continue;
            };
            let server = self.clone();
            thread::spawn(move || {
                // An error is a client that went away.
                let _ = server.respond(&connection, arriving);
            });
        }
    }

    /// Waits until the readers of the first path, which is the state or the
    /// notes, have the end of the stream, for at most `limit`. The process
    /// would otherwise end before that.
    pub fn wait(&self, limit: Duration) {
        if let Some(route) = self.routes.first() {
            route.readers.wait(limit);
        }
    }

    fn respond(&self, connection: &TcpStream, arriving: Reader) -> io::Result<()> {
        // Otherwise the kernel can keep a line for 40 ms, until the reader has acknowledged
        // the one before.
        connection.set_nodelay(true)?;
        let mut timed = Timed::new(connection);
        let request = read_request(&mut timed)?;
        let mut words = request.split(' ');
        let (method, target) = (words.next(), words.next().unwrap_or_default());
        let (path, query) = target.split_once('?').unwrap_or((target, ""));
        let Some(route) = self.routes.iter().find(|route| route.path == path) else {
            return refuse(&mut timed, "404 Not Found");
        };
        if method != Some("GET") {
            return refuse(&mut timed, "405 Method Not Allowed\r\nAllow: GET");
        }
        let Some(_reader) = route.readers.enter() else {
            return refuse(&mut timed, BUSY);
        };
        drop(arriving);
        let connect = || Timed::new(connection);
        match &route.content {
            Content::State(board) => stream_state(connect, board),
            Content::Levels(levels) => {
                set_socket_send_buffer_size(connection, LEVELS_BUFFER_BYTES)?;
                stream_levels(connect, levels)
            }
            Content::Overview(overview) => send_document(connect, |out| {
                overview::write(
                    out,
                    &overview.names,
                    overview.beside.tracks(),
                    &overview.notes,
                )
            }),
            Content::Clocks(clocks) => send_document(connect, |out| clocks.write(out)),
            Content::Notes(listener) => {
                set_socket_send_buffer_size(connection, LEVELS_BUFFER_BYTES)?;
                stream_lines(connect, listener.join())
            }
            Content::Tuner(tuner) => {
                set_socket_send_buffer_size(connection, LEVELS_BUFFER_BYTES)?;
                stream_lines(connect, tuner.join())
            }
            Content::Chords(finder, path) => {
                set_socket_send_buffer_size(connection, LEVELS_BUFFER_BYTES)?;
                chords::respond(connection, finder, *path, query)
            }
        }
    }
}

/// A connection on which everything must be done by a moment.
pub(crate) struct Timed<'a> {
    connection: &'a TcpStream,
    until: Instant,
}

impl<'a> Timed<'a> {
    pub(crate) fn new(connection: &'a TcpStream) -> Self {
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

pub(crate) const BUSY: &str = "503 Service Unavailable";

fn refuse(connection: &mut impl Write, status: &str) -> io::Result<()> {
    write!(
        connection,
        "HTTP/1.1 {status}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
    )
}

pub(crate) const JSON_LINES: &str = "application/x-ndjson";

pub(crate) fn send_head(connection: &mut impl Write, content_type: &str) -> io::Result<()> {
    // One write, so the head isn't split into packets.
    let head = format!(
        "HTTP/1.1 200 OK\r\nContent-Type: {content_type}\r\nCache-Control: no-store\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n"
    );
    connection.write_all(head.as_bytes())
}

/// Sends one line in a chunk of its own.
pub(crate) fn send_line(connection: &mut impl Write, line: &impl Serialize) -> io::Result<()> {
    let mut line = serde_json::to_vec(line)?;
    line.push(b'\n');
    send_chunk(connection, &line)
}

fn send_chunk(connection: &mut impl Write, bytes: &[u8]) -> io::Result<()> {
    // One write for each line, so a line isn't split into packets.
    let mut chunk = format!("{:x}\r\n", bytes.len()).into_bytes();
    chunk.extend_from_slice(bytes);
    chunk.extend_from_slice(b"\r\n");
    connection.write_all(&chunk)
}

/// Ends a stream. One that ends without this last, empty chunk was cut
/// off, so the client can tell a recorder that died from one that
/// finished.
pub(crate) fn send_end(connection: &mut impl Write) -> io::Result<()> {
    connection.write_all(b"0\r\n\r\n")
}

/// Sends each state. `connection` gives a writer for each line.
fn stream_state<W: Write>(connection: impl Fn() -> W, board: &Board) -> io::Result<()> {
    send_head(&mut connection(), JSON_LINES)?;
    let mut seen = Seen::default();
    loop {
        let Some((number, state)) = board.next(seen, PATIENCE) else {
            // While nothing changes, the last state again finds out
            // whether the client is still there.
            seen = Seen::default();
            continue;
        };
        seen = number;
        send_line(&mut connection(), &state)?;
        if state.reason == Some(Reason::Stopped) {
            return send_end(&mut connection());
        }
    }
}

/// Sends the levels until the recorder stops capturing.
fn stream_levels<W: Write>(connection: impl Fn() -> W, levels: &Levels) -> io::Result<()> {
    let reader = levels.join();
    send_head(&mut connection(), JSON_LINES)?;
    while let Some(line) = reader.next() {
        send_line(&mut connection(), &line)?;
    }
    send_end(&mut connection())
}

/// Sends the lines of a reader until they end.
pub(crate) fn stream_lines<W: Write>(
    connection: impl Fn() -> W,
    reader: impl Iterator<Item = impl Serialize>,
) -> io::Result<()> {
    send_head(&mut connection(), JSON_LINES)?;
    for line in reader {
        send_line(&mut connection(), &line)?;
    }
    send_end(&mut connection())
}

/// Makes a chunk of every write, and gives each one its own time.
struct Chunks<C>(C);

impl<W: Write, C: Fn() -> W> Write for Chunks<C> {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        // An empty chunk would end the document.
        if !bytes.is_empty() {
            send_chunk(&mut (self.0)(), bytes)?;
        }
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

/// How much of a document goes into one chunk.
const DOCUMENT_CHUNK_BYTES: usize = 16 * 1024;

type Document<'a, C> = BufWriter<Chunks<&'a C>>;

fn send_document<W: Write, C: Fn() -> W>(
    connection: C,
    write: impl FnOnce(&mut Document<C>) -> io::Result<()>,
) -> io::Result<()> {
    send_head(&mut connection(), "application/json")?;
    let mut document = BufWriter::with_capacity(DOCUMENT_CHUNK_BYTES, Chunks(&connection));
    write(&mut document)?;
    document.flush()?;
    drop(document);
    send_end(&mut connection())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::beside::{Anchor, Saved};
    use crate::midi::ports::Wake;
    use crate::state::State;
    use std::os::unix::net::UnixStream;

    fn stopped() -> State {
        State::not_capturing(Reason::Stopped, "Done")
    }

    /// A server of a session, and what a test changes behind it.
    struct Rig {
        server: Server,
        board: Board,
        levels: Levels,
        beside: Beside,
    }

    fn rig(state: State) -> Rig {
        let (board, levels) = (Board::new(state), Levels::new(1));
        let beside = Beside::new(1, levels.clone(), Wake::new().unwrap());
        let overview = Overview {
            names: ["kick".to_owned()].into(),
            beside: beside.clone(),
            notes: Arc::new(Mutex::new(overview::Notes::new(Vec::new()))),
        };
        Rig {
            server: Server::of_session(board.clone(), levels.clone(), overview, Clocks::default()),
            board,
            levels,
            beside,
        }
    }

    /// Serves on the loopback interface, and sends one request.
    fn request(text: &str, server: &Server) -> TcpStream {
        let listener = listen(0).unwrap();
        let port = listener.local_addr().unwrap().port();
        let server = server.clone();
        thread::spawn(move || server.serve(&listener));
        let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
        client.set_read_timeout(Some(PATIENCE)).unwrap();
        client.write_all(text.as_bytes()).unwrap();
        client
    }

    #[test]
    fn a_reader_gets_the_full_state_first_and_then_each_change_until_the_end() {
        let first = State::not_capturing(Reason::Connecting, "Waiting");
        let Rig { server, board, .. } = rig(first.clone());
        let client = request("GET /state HTTP/1.1\r\nHost: recorder\r\n\r\n", &server);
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
        let server = rig(stopped()).server;
        for (text, status) in [
            ("GET /status HTTP/1.1\r\n\r\n", "HTTP/1.1 404 Not Found"),
            (
                "POST /state HTTP/1.1\r\n\r\n",
                "HTTP/1.1 405 Method Not Allowed",
            ),
            (
                "POST /levels HTTP/1.1\r\n\r\n",
                "HTTP/1.1 405 Method Not Allowed",
            ),
            ("GET /notes HTTP/1.1\r\n\r\n", "HTTP/1.1 404 Not Found"),
            ("\r\n\r\n", "HTTP/1.1 404 Not Found"),
        ] {
            let mut response = String::new();
            request(text, &server)
                .read_to_string(&mut response)
                .unwrap();
            assert_eq!(response.lines().next(), Some(status), "for {text:?}");
        }
    }

    /// The status of the answer, and its body with the chunks' lengths.
    fn answer(text: &str, server: &Server) -> (String, String) {
        let mut response = String::new();
        request(text, server).read_to_string(&mut response).unwrap();
        let (head, body) = response.split_once("\r\n\r\n").unwrap();
        (head.lines().next().unwrap().to_owned(), body.to_owned())
    }

    #[test]
    fn the_levels_are_a_stream_that_ends_with_the_capture() {
        let Rig { server, levels, .. } = rig(stopped());
        thread::spawn({
            let levels = levels.clone();
            move || levels.run()
        });
        let client = request("GET /levels HTTP/1.1\r\n\r\n", &server);
        let mut lines = BufReader::new(client).lines().map(Result::unwrap);
        let head: Vec<String> = lines.by_ref().take_while(|line| !line.is_empty()).collect();
        assert_eq!(head[0], "HTTP/1.1 200 OK");
        // The reader joined before it sent the head.
        levels.meter().measure(|_| &[0.5]);
        let line = lines.by_ref().nth(1).unwrap();
        assert!(
            line.ends_with(",\"peaks\":[-6.0],\"rms\":[]}"),
            "got {line}"
        );
        levels.close();
        assert_eq!(lines.last().unwrap(), "");
    }

    #[test]
    fn readers_of_the_levels_do_not_take_connections_from_the_state() {
        let Rig { server, levels, .. } = rig(stopped());
        levels.close();
        let open: Vec<_> = (0..MOST_READERS)
            .map(|_| server.routes[1].readers.enter().unwrap())
            .collect();
        let (levels, state) = (
            "GET /levels HTTP/1.1\r\n\r\n",
            "GET /state HTTP/1.1\r\n\r\n",
        );
        assert_eq!(
            answer(levels, &server).0,
            "HTTP/1.1 503 Service Unavailable"
        );
        assert_eq!(answer(state, &server).0, "HTTP/1.1 200 OK");
        drop(open);
        let ended = ("HTTP/1.1 200 OK".to_owned(), "0\r\n\r\n".to_owned());
        assert_eq!(answer(levels, &server), ended);
    }

    /// Puts the chunks of a body together.
    fn joined(mut body: &str) -> String {
        let mut whole = String::new();
        while let Some((length, rest)) = body.split_once("\r\n") {
            let length = usize::from_str_radix(length, 16).unwrap();
            whole.push_str(&rest[..length]);
            body = &rest[length + 2..];
        }
        whole
    }

    #[test]
    fn the_clocks_are_a_document_too() {
        let (status, body) = answer("GET /clocks HTTP/1.1\r\n\r\n", &rig(stopped()).server);
        assert_eq!(status, "HTTP/1.1 200 OK");
        assert_eq!(joined(&body), "{\"clocks\":[]}\n");
    }

    #[test]
    fn the_overview_is_one_document_in_chunks() {
        let Rig { server, beside, .. } = rig(stopped());
        // More than one chunk has space for.
        for second in 1..=2000 {
            beside.saved(Saved {
                anchor: Anchor {
                    at: 1,
                    frame: second * 10,
                    sample_rate: 10,
                },
                frames: 10,
                samples: &[0.5; 10],
            });
        }
        let (status, body) = answer("GET /overview HTTP/1.1\r\n\r\n", &server);
        assert_eq!(status, "HTTP/1.1 200 OK");
        assert!(body.ends_with("\r\n0\r\n\r\n"));
        let document: serde_json::Value = serde_json::from_str(&joined(&body)).unwrap();
        let track = &document["tracks"][0];
        assert_eq!(
            (&track["name"], &track["means"][1999]),
            (&"kick".into(), &(-6.0).into())
        );
        assert_eq!(track["peaks"].as_array().unwrap().len(), 2000);
    }

    #[test]
    fn a_listener_serves_only_notes_until_it_ends() {
        let listener = Listener::new(vec!["keys".into()], Wake::new().unwrap());
        let server = Server::of_notes(listener.clone());
        let state = "GET /state HTTP/1.1\r\n\r\n";
        assert_eq!(answer(state, &server).0, "HTTP/1.1 404 Not Found");
        let client = request("GET /notes HTTP/1.1\r\n\r\n", &server);
        let mut lines = BufReader::new(client).lines().map(Result::unwrap);
        let line = lines.find(|line| line.starts_with("{\"now\":")).unwrap();
        let ports = ",\"ports\":[{\"name\":\"keys\",\"connected\":false,\"channels\":[]}]}";
        assert!(line.ends_with(ports), "got {line}");
        listener.close();
        assert_eq!(lines.last().unwrap(), "");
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
    fn a_line_does_not_wait_for_the_acknowledgment_of_the_one_before() {
        let server = rig(stopped()).server;
        let listener = listen(0).unwrap();
        let port = listener.local_addr().unwrap().port();
        let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
        client.write_all(b"GET /other HTTP/1.1\r\n\r\n").unwrap();
        let (connection, _) = listener.accept().unwrap();
        let arriving = server.arriving.enter().unwrap();
        server.respond(&connection, arriving).unwrap();
        assert!(connection.nodelay().unwrap());
    }

    #[test]
    fn a_stream_to_a_client_that_left_ends() {
        let board = Board::new(State::not_capturing(Reason::Connecting, "Waiting"));
        let (client, server) = UnixStream::pair().unwrap();
        drop(client);
        assert!(stream_state(|| &server, &board).is_err());
    }

    /// What the server of a tuner that hears nothing answers.
    fn ask_tuner(request: &str) -> String {
        let nothing = || Err(io::Error::other("no PipeWire"));
        let input = crate::tuner::state::Input {
            number: 4,
            name: "trumpet".into(),
        };
        let tuner = Tuner::new("mixer".into(), vec![input], Arc::new(nothing));
        let server = Server::of_tuner(tuner.clone());
        let socket = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = socket.local_addr().unwrap();
        thread::spawn(move || server.serve(&socket));
        let mut client = TcpStream::connect(address).unwrap();
        write!(client, "{request} HTTP/1.1\r\n\r\n").unwrap();
        let mut reader = BufReader::new(client);
        let mut answer = String::new();
        // The head, and the first line of the body with its length.
        while reader.read_line(&mut answer).unwrap() > 0 && !answer.ends_with("}\n") {}
        tuner.close();
        reader.read_to_string(&mut answer).unwrap();
        answer
    }

    #[test]
    fn a_tuner_serves_its_state_until_it_ends() {
        let answer = ask_tuner("GET /state");
        assert!(answer.contains("Content-Type: application/x-ndjson"));
        // The client can't start, so this is the first state or the second.
        assert!(
            answer.contains(r#"{"source":"mixer","state":""#),
            "{answer}"
        );
        assert!(
            answer.contains(r#""channels":[{"number":4,"name":"trumpet"}]}"#),
            "{answer}"
        );
        assert!(answer.ends_with("\r\n0\r\n\r\n"), "{answer}");
    }

    #[test]
    fn a_tuner_serves_nothing_else() {
        for (request, want) in [
            ("GET /", "HTTP/1.1 404 "),
            ("GET /audio.wav", "HTTP/1.1 404 "),
            (
                "POST /state",
                "HTTP/1.1 405 Method Not Allowed\r\nAllow: GET\r\n",
            ),
        ] {
            let answer = ask_tuner(request);
            assert!(answer.starts_with(want), "{request} answers {answer}");
        }
    }
}
