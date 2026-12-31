//! What the splitter says about its delay: a client of `GET /state` of `splitter/`.
//!
//! The reader of the chords says where the splitter is, because this program has no way to the
//! API server and the address is another one for each pod.

use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{IpAddr, Shutdown, SocketAddr, TcpStream};
use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::time::{Duration, Instant};

use serde::Deserialize;

/// How long the splitter can take to answer, and to send the next line. It repeats its last line
/// each second when nothing changes.
const SILENCE: Duration = Duration::from_secs(3);

/// How long to wait before the first new connection, and at most.
const FIRST_WAIT: Duration = Duration::from_millis(250);
const LAST_WAIT: Duration = Duration::from_secs(2);

const LONGEST_LINE: u64 = 64 * 1024;

/// The port of the splitter's pod.
const PORT: u16 = 8080;

#[derive(Clone, Copy, Debug, Default, Deserialize, Eq, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum Stage {
    Loading,
    Starting,
    Failed,
    /// It rests, because people hear the phone itself.
    Direct,
    #[default]
    #[serde(other)]
    Plays,
}

impl Stage {
    /// Whether the splitter has its model and can split a song.
    pub fn works(self) -> bool {
        !matches!(self, Self::Loading | Self::Failed)
    }
}

/// The part of a line that the chord finder needs. `splitter/README.md` documents all of it.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct SplitterState {
    pub state: Stage,
    /// How many seconds after the phone the song is heard.
    pub delay: Option<f64>,
}

/// Reads the address of the splitter. Only the address of a pod with the port of the splitter
/// counts, so that no reader can send the finder anywhere else.
pub fn address(text: &str) -> Result<SocketAddr, String> {
    let is_of_a_pod = |address: &SocketAddr| {
        // An IPv6 address can have one of IPv4 in it.
        let is_global = match address.ip().to_canonical() {
            IpAddr::V4(ip) => {
                !(ip.is_unspecified()
                    || ip.is_broadcast()
                    || ip.is_loopback()
                    || ip.is_multicast()
                    || ip.is_link_local())
            }
            IpAddr::V6(ip) => {
                !(ip.is_unspecified()
                    || ip.is_loopback()
                    || ip.is_multicast()
                    || ip.is_unicast_link_local())
            }
        };
        address.port() == PORT && is_global
    };
    let address = text.parse().ok().filter(is_of_a_pod);
    address.ok_or_else(|| {
        format!("the splitter is {text:?}, want the IP address of its pod with the port {PORT}")
    })
}

/// Ends a connection from another thread.
#[derive(Clone, Default)]
pub struct Stop(Arc<(Mutex<Connection>, Condvar)>);

#[derive(Default)]
struct Connection {
    stopped: bool,
    stream: Option<TcpStream>,
}

impl Stop {
    pub fn stop(&self) {
        let mut connection = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        connection.stopped = true;
        if let Some(stream) = connection.stream.take() {
            let _ = stream.shutdown(Shutdown::Both);
        }
        self.0.1.notify_all();
    }

    pub fn is_stopped(&self) -> bool {
        let connection = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        connection.stopped
    }

    /// Keeps a connection, so that `stop` can end it.
    fn keep(&self, stream: &TcpStream) -> io::Result<()> {
        let mut connection = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        if connection.stopped {
            return Err(io::ErrorKind::ConnectionAborted.into());
        }
        connection.stream = Some(stream.try_clone()?);
        Ok(())
    }

    fn wait(&self, limit: Duration) {
        let connection = self.0.0.lock().unwrap_or_else(PoisonError::into_inner);
        let _ = self
            .0
            .1
            .wait_timeout_while(connection, limit, |connection| !connection.stopped);
    }
}

/// What a follower tells.
pub enum News<'a> {
    Said(SplitterState),
    /// A connection ended, and why.
    Ended(&'a io::Error),
}

/// Follows the splitter until `stop`, and connects again whenever a stream ends.
pub fn follow(address: SocketAddr, stop: &Stop, mut tell: impl FnMut(News)) {
    let mut wait = FIRST_WAIT;
    while !stop.is_stopped() {
        let ended = read(address, stop, |state| {
            wait = FIRST_WAIT;
            tell(News::Said(state));
        });
        if stop.is_stopped() {
            return;
        }
        if let Err(error) = &ended {
            tell(News::Ended(error));
        }
        stop.wait(wait);
        wait = (2 * wait).min(LAST_WAIT);
    }
}

/// Reads the lines of one connection until it ends, which is always an error.
fn read(
    address: SocketAddr,
    stop: &Stop,
    mut receive: impl FnMut(SplitterState),
) -> io::Result<()> {
    let stream = TcpStream::connect_timeout(&address, SILENCE)?;
    stop.keep(&stream)?;
    stream.set_write_timeout(Some(SILENCE))?;
    write!(
        &stream,
        "GET /state HTTP/1.1\r\nHost: {address}\r\nConnection: close\r\n\r\n"
    )?;
    let mut reader = BufReader::new(Patient {
        stream: &stream,
        until: Instant::now() + SILENCE,
    });
    let is_chunked = read_head(&mut reader)?;
    let mut body = BufReader::new(Body {
        reader,
        chunk: is_chunked.then_some(0),
    });
    let mut line = Vec::new();
    loop {
        line.clear();
        if (&mut body)
            .take(LONGEST_LINE)
            .read_until(b'\n', &mut line)?
            == 0
        {
            return Err(io::Error::other("the splitter ended the stream"));
        }
        let state = serde_json::from_slice(&line).map_err(|error| {
            io::Error::other(format!("decoding a line of the splitter's /state: {error}"))
        })?;
        receive(state);
        body.get_mut().reader.get_mut().until = Instant::now() + SILENCE;
    }
}

/// Reads the head of the answer. Returns whether the body comes in chunks.
fn read_head(reader: &mut impl BufRead) -> io::Result<bool> {
    let mut head = reader.take(LONGEST_LINE);
    let mut line = String::new();
    head.read_line(&mut line)?;
    let status = line.trim_end().split_once(' ').map_or("", |parts| parts.1);
    if !status.starts_with("200") {
        return Err(io::Error::other(format!(
            "the splitter answered GET /state with {status:?}"
        )));
    }
    let mut is_chunked = false;
    loop {
        line.clear();
        if head.read_line(&mut line)? == 0 {
            return Err(io::ErrorKind::UnexpectedEof.into());
        }
        let field = line.trim_end().to_ascii_lowercase();
        if field.is_empty() {
            return Ok(is_chunked);
        }
        is_chunked |= field.starts_with("transfer-encoding:") && field.ends_with("chunked");
    }
}

/// A stream on which the next line must come by a moment.
struct Patient<'a> {
    stream: &'a TcpStream,
    until: Instant,
}

impl Read for Patient<'_> {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        let silent = || io::Error::other(format!("the splitter sent nothing for {SILENCE:?}"));
        let left = self.until.saturating_duration_since(Instant::now());
        if left.is_zero() {
            return Err(silent());
        }
        self.stream.set_read_timeout(Some(left))?;
        self.stream
            .read(buffer)
            .map_err(|error| match error.kind() {
                io::ErrorKind::WouldBlock | io::ErrorKind::TimedOut => silent(),
                _ => error,
            })
    }
}

/// The body of an answer.
struct Body<R> {
    reader: R,
    /// What is left of the present chunk. `None` for a body without chunks.
    chunk: Option<u64>,
}

impl<R: BufRead> Read for Body<R> {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        let Some(left) = &mut self.chunk else {
            return self.reader.read(buffer);
        };
        if *left == 0 {
            let mut line = String::new();
            // Each chunk but the first one comes after the end of a line.
            while line.trim_end().is_empty() {
                line.clear();
                if (&mut self.reader).take(100).read_line(&mut line)? == 0 {
                    return Err(io::Error::other("the connection was cut"));
                }
            }
            let size = line.trim_end().split(';').next().unwrap_or_default();
            *left = u64::from_str_radix(size, 16)
                .map_err(|_| io::Error::other(format!("a chunk has the size {size:?}")))?;
            if *left == 0 {
                self.chunk = Some(0);
                return Ok(0);
            }
        }
        let count = (&mut self.reader).take(*left).read(buffer)?;
        if count == 0 && !buffer.is_empty() {
            return Err(io::Error::other("the connection was cut"));
        }
        *left -= count as u64;
        Ok(count)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::net::TcpListener;
    use std::thread;

    /// Reads one answer of a splitter, and returns the lines and why they ended.
    fn answered(answer: &'static str) -> (Vec<SplitterState>, String) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = listener.local_addr().unwrap();
        let server = thread::spawn(move || {
            let (mut client, _) = listener.accept().unwrap();
            let mut request = BufReader::new(client.try_clone().unwrap()).lines();
            assert_eq!(request.next().unwrap().unwrap(), "GET /state HTTP/1.1");
            while !request.next().unwrap().unwrap().is_empty() {}
            client.write_all(answer.as_bytes()).unwrap();
        });
        let mut said = Vec::new();
        let ended = read(address, &Stop::default(), |state| said.push(state));
        server.join().unwrap();
        (said, ended.unwrap_err().to_string())
    }

    #[test]
    fn the_lines_of_the_splitter() {
        let (said, ended) = answered(concat!(
            "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n",
            "11\r\n{\"state\":\"late\"}\n\r\n",
            "24\r\n{\"state\":\"starting\",\"delay\":6.5}\n{\"s\r\n",
            "1c;a=b\r\ntate\":\"direct\",\"message\":2}\n\r\n0\r\n\r\n"
        ));
        let state = |state, delay| SplitterState { state, delay };
        assert_eq!(
            said,
            [
                state(Stage::Plays, None),
                state(Stage::Starting, Some(6.5)),
                state(Stage::Direct, None)
            ]
        );
        assert_eq!(ended, "the splitter ended the stream");
    }

    #[test]
    fn an_answer_that_is_none() {
        for (answer, count, want) in [
            (
                "HTTP/1.1 503 Busy\r\n\r\n",
                0,
                "answered GET /state with \"503 Busy\"",
            ),
            ("HTTP/1.1 200 OK\r\n", 0, "unexpected end of file"),
            ("HTTP/1.1 200 OK\r\n\r\nhello\n", 0, "decoding a line"),
            ("HTTP/1.1 200 OK\r\n\r\n{}\n", 1, "ended the stream"),
            (
                "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nx\r\n",
                0,
                "the size \"x\"",
            ),
            (
                "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\n{}\n\r\n9\r\n{",
                1,
                "cut",
            ),
        ] {
            let (said, ended) = answered(answer);
            assert_eq!(said.len(), count, "{answer:?}");
            assert!(ended.contains(want), "{answer:?} ends with {ended:?}");
        }
    }

    #[test]
    fn a_reader_cant_send_the_finder_anywhere() {
        for bad in [
            "splitter.music.svc:8080",
            "192.0.2.10",
            "192.0.2.10:443",
            "127.0.0.1:8080",
            "169.254.169.254:8080",
            "0.0.0.0:8080",
            "192.0.2.10:8080/other",
            "x@192.0.2.10:8080",
            "[::1]:8080",
            "[fe80::1]:8080",
            "[::ffff:127.0.0.1]:8080",
            "[::ffff:169.254.169.254]:8080",
        ] {
            assert!(address(bad).unwrap_err().contains(bad), "{bad}");
        }
        for good in ["192.0.2.10:8080", "[2001:db8::7]:8080"] {
            assert_eq!(address(good).unwrap().to_string(), good);
        }
    }

    #[test]
    fn a_follower_ends_while_it_waits_for_a_line() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = listener.local_addr().unwrap();
        let stop = Stop::default();
        let follower = thread::spawn({
            let stop = stop.clone();
            move || follow(address, &stop, |_| panic!("the splitter said nothing"))
        });
        let (_client, _) = listener.accept().unwrap();
        stop.stop();
        follower.join().unwrap();
    }
}
