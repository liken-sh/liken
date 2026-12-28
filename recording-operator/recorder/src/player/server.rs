//! What `recorder play` serves: `GET /state` and `GET /waves`, as streams of
//! JSON lines, `GET /sounds`, `PUT /load`, `DELETE /load`, `PUT /mix`, and
//! `PUT /play`.

use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::{Arc, Mutex, PoisonError};
use std::thread;
use std::time::Duration;

use crate::http::{
    BUSY, JSON_LINES, PATIENCE, Reader, Readers, Timed, send_end, send_head, send_line,
};
use crate::player::board::{Board, Next};
use crate::player::contract::{Command, Load, Mix};
use crate::player::deck::{Deck, Refused};
use crate::player::shelf::{Shelf, yield_the_cpu, yield_the_disk};
use crate::player::sounds;
use crate::player::waves;
use crate::session::Invalid;
use crate::time::monotonic;

/// The longest request: a song with some tens of thousands of pieces.
const MOST_REQUEST_BYTES: u64 = 8 * 1024 * 1024;

/// The sessions that `GET /sounds` reads at one time.
const MOST_SEARCHES: usize = 2;

#[derive(Clone)]
pub struct Server {
    board: Board,
    shelf: Shelf,
    deck: Arc<Mutex<Deck>>,
    /// The clients that haven't sent their whole request yet, and the ones of
    /// each stream.
    arriving: Readers,
    states: Readers,
    waves: Readers,
    sounds: Readers,
}

/// A status, and a line of text for whoever sent the request.
type Answer = (&'static str, String);

const DONE: &str = "204 No Content";
const WRONG: &str = "400 Bad Request";
const NO_METHOD: &str = "405 Method Not Allowed";

impl Server {
    pub fn new(board: Board, shelf: Shelf, deck: Arc<Mutex<Deck>>) -> Self {
        Self {
            board,
            shelf,
            deck,
            arriving: Readers::default(),
            states: Readers::default(),
            waves: Readers::default(),
            sounds: Readers::default(),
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
                let _ = answer(&mut connection, (BUSY, String::new()));
                continue;
            };
            let server = self.clone();
            thread::spawn(move || {
                // An error is a client that went away.
                let _ = server.respond(&connection, arriving);
            });
        }
    }

    /// Waits until the readers of the state have the end of the stream, for at
    /// most `limit`.
    pub fn wait(&self, limit: Duration) {
        self.states.wait(limit);
    }

    fn respond(&self, connection: &TcpStream, arriving: Reader) -> io::Result<()> {
        let mut timed = Timed::new(connection);
        let request = read_request(&mut timed)?;
        drop(arriving);
        let (path, query) = request
            .target
            .split_once('?')
            .unwrap_or((&request.target, ""));
        match (request.method.as_str(), path) {
            ("GET", "/state") => self.stream_state(connection),
            ("GET", "/waves") => self.stream_waves(connection, query),
            ("GET", "/sounds") => self.send_sounds(connection, query),
            ("DELETE", "/load") => {
                let mut deck = self.deck.lock().unwrap_or_else(PoisonError::into_inner);
                deck.unload(monotonic());
                drop(deck);
                answer(&mut Timed::new(connection), (DONE, String::new()))
            }
            ("PUT", "/load" | "/mix" | "/play") => {
                let done = self.put(path, &request.body);
                answer(&mut Timed::new(connection), done)
            }
            (_, "/state" | "/waves" | "/sounds") => {
                answer(&mut timed, (NO_METHOD, "want GET".into()))
            }
            (_, "/load") => answer(&mut timed, (NO_METHOD, "want PUT, DELETE".into())),
            (_, "/mix" | "/play") => answer(&mut timed, (NO_METHOD, "want PUT".into())),
            _ => answer(&mut timed, ("404 Not Found", String::new())),
        }
    }

    fn put(&self, path: &str, body: &[u8]) -> Answer {
        let wrong = |error: Invalid| (WRONG, error.to_string());
        let done = (DONE, String::new());
        let deck = || self.deck.lock().unwrap_or_else(PoisonError::into_inner);
        match path {
            "/load" => match Load::parse(body) {
                Ok(load) => {
                    deck().load(&load, monotonic());
                    done
                }
                Err(error) => wrong(error),
            },
            "/mix" => match Mix::parse(body) {
                Ok(mix) => {
                    deck().mix(mix, monotonic());
                    done
                }
                Err(error) => wrong(error),
            },
            _ => match Command::parse(body).map(|command| deck().play(command, monotonic())) {
                Ok(Ok(())) => done,
                Ok(Err(Refused::NotNow(why))) => ("409 Conflict", why.into()),
                Ok(Err(Refused::NoSink(why))) => (BUSY, why),
                Err(error) => wrong(error),
            },
        }
    }

    fn stream_state(&self, connection: &TcpStream) -> io::Result<()> {
        let connect = || Timed::new(connection);
        let Some(_reader) = self.states.enter() else {
            return answer(&mut connect(), (BUSY, "16 clients read already".into()));
        };
        send_head(&mut connect(), JSON_LINES)?;
        let mut seen = 0;
        loop {
            match self.board.next(seen, PATIENCE) {
                Next::State(number, state) => {
                    seen = number;
                    send_line(&mut connect(), &state)?;
                }
                Next::Nothing => {}
                Next::Over => return send_end(&mut connect()),
            }
        }
    }

    fn send_sounds(&self, connection: &TcpStream, query: &str) -> io::Result<()> {
        let connect = || Timed::new(connection);
        let request = match sounds::Request::parse(query) {
            Ok(request) => request,
            Err(why) => return answer(&mut connect(), (WRONG, why)),
        };
        let Some(_reader) = self
            .sounds
            .enter()
            .filter(|_| self.sounds.count() <= MOST_SEARCHES)
        else {
            return answer(
                &mut connect(),
                (BUSY, "Two sessions are read already".into()),
            );
        };
        yield_the_disk();
        yield_the_cpu();
        let Some(found) = sounds::find(self.shelf.files(), &request) else {
            let why = "The session is neither in the outbox nor in the archive".into();
            return answer(&mut connect(), ("404 Not Found", why));
        };
        let mut connection = connect();
        send_head(&mut connection, "application/json")?;
        send_line(&mut connection, &found)?;
        send_end(&mut connection)
    }

    fn stream_waves(&self, connection: &TcpStream, query: &str) -> io::Result<()> {
        let connect = || Timed::new(connection);
        let request = match waves::Request::parse(query) {
            Ok(request) => request,
            Err(why) => return answer(&mut connect(), (WRONG, why)),
        };
        let Some(strip) = self.shelf.strip(&request.layer) else {
            let why = format!("No layer {:?} is loaded", request.layer);
            return answer(&mut connect(), ("404 Not Found", why));
        };
        let Some(_reader) = self.waves.enter() else {
            return answer(&mut connect(), (BUSY, "16 clients read already".into()));
        };
        yield_the_disk();
        yield_the_cpu();
        send_head(&mut connect(), JSON_LINES)?;
        waves::stream(&self.shelf, &strip, &request, |line| {
            send_line(&mut connect(), line)
        })?;
        send_end(&mut connect())
    }
}

struct Request {
    method: String,
    target: String,
    body: Vec<u8>,
}

/// Reads a whole request, so that closing the connection doesn't reset it.
fn read_request(connection: impl Read) -> io::Result<Request> {
    let mut reader = BufReader::new(connection.take(MOST_REQUEST_BYTES));
    let mut first = String::new();
    reader.read_line(&mut first)?;
    let mut length = 0;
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
    let mut word = || words.next().unwrap_or_default().to_owned();
    Ok(Request {
        method: word(),
        target: word(),
        body,
    })
}

/// Answers with a line of text, or with none.
fn answer(connection: &mut impl Write, (status, message): Answer) -> io::Result<()> {
    let mut whole = format!("HTTP/1.1 {status}\r\nConnection: close\r\n");
    if status == NO_METHOD {
        whole += &format!("Allow: {}\r\n", message.trim_start_matches("want "));
    }
    // This status has no body, and says so by itself.
    if status == DONE {
        whole += "\r\n";
    } else {
        let end = if message.is_empty() { "" } else { "\n" };
        whole += &format!(
            "Content-Type: text/plain; charset=utf-8\r\nContent-Length: {}\r\n\r\n{message}{end}",
            message.len() + end.len()
        );
    }
    connection.write_all(whole.as_bytes())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::player::deck::Ear;
    use crate::player::files::Store;
    use crate::player::files::tests::{Disk, disk};
    use crate::player::tape::{Bell, tape};
    use playback::client::Trouble;
    use std::net::SocketAddr;

    const LOAD: &str = include_str!("../../testdata/play-load.json");

    struct Rig {
        address: SocketAddr,
        server: Server,
        trouble: Trouble,
        disk: Disk,
    }

    fn rig() -> Rig {
        let disk = disk();
        let bell = Bell::new().unwrap();
        let shelf = Shelf::new(disk.files.clone(), bell.clone());
        let (tape, _reel) = tape(0, 1, bell);
        let board = Board::default();
        let trouble = Trouble::new("player", "The player is connected");
        let deck = Deck::new(
            tape,
            shelf.clone(),
            board.clone(),
            trouble.clone(),
            Ear::default(),
            Box::new(|_| {}),
        );
        let server = Server::new(board, shelf, Arc::new(Mutex::new(deck)));
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = listener.local_addr().unwrap();
        let serving = server.clone();
        thread::spawn(move || serving.serve(&listener));
        Rig {
            address,
            server,
            trouble,
            disk,
        }
    }

    impl Rig {
        fn ask(&self, request: &str, body: &str) -> String {
            let mut connection = TcpStream::connect(self.address).unwrap();
            let length = body.len();
            write!(
                connection,
                "{request} HTTP/1.1\r\nHost: player\r\ncontent-length: {length}\r\n\r\n{body}"
            )
            .unwrap();
            let mut answer = String::new();
            connection.read_to_string(&mut answer).unwrap();
            answer
        }

        fn check(&self, request: &str, body: &str, status: &str, text: &str) {
            let answer = self.ask(request, body);
            assert!(
                answer.starts_with(&format!("HTTP/1.1 {status}\r\n")),
                "{answer}"
            );
            assert!(answer.contains(text), "{answer}");
        }
    }

    #[test]
    fn a_song_a_mix_and_a_command_go_to_the_deck() {
        let rig = rig();
        let listen = r#"{"do":"listen","run":"r1","from":0,"beatOne":0}"#;
        rig.check("PUT /play", listen, "409 Conflict", "No song is loaded");
        rig.check("PUT /mix", r#"{"layers":{"l1":1}}"#, DONE, "");
        rig.check("PUT /load", LOAD, DONE, "");
        rig.check("PUT /play", listen, DONE, "");
        rig.trouble.set(Some("PipeWire isn't available".into()));
        let another = listen.replace("r1", "r2");
        rig.check("PUT /play", &another, BUSY, "PipeWire isn't available\n");
        let state = rig.server.board.next(0, Duration::ZERO);
        assert!(matches!(state, Next::State(_, state) if state.generation == Some(9)));
    }

    #[test]
    fn a_wrong_request_is_refused_and_says_why() {
        let rig = rig();
        for (request, body, status, text) in [
            ("PUT /load", "{}", WRONG, "missing field"),
            (
                "PUT /mix",
                r#"{"layers":{"l1":2}}"#,
                WRONG,
                "isn't from 0 to 1",
            ),
            ("PUT /play", r#"{"do":"dance"}"#, WRONG, "dance"),
            ("GET /load", "", NO_METHOD, "Allow: PUT, DELETE"),
            ("PUT /state", "", NO_METHOD, "Allow: GET"),
            ("GET /", "", "404 Not Found", ""),
            ("GET /waves?layer=l1", "", WRONG, "from is missing"),
            ("GET /sounds?recording=..", "", WRONG, "isn't a uid"),
            ("GET /sounds?recording=a", "", "404 Not Found", "neither"),
            (
                "GET /waves?layer=l1&from=0&step=480&count=1",
                "",
                "404 Not Found",
                "No layer",
            ),
        ] {
            rig.check(request, body, status, text);
        }
    }

    #[test]
    fn the_state_is_a_stream_that_ends_with_the_player() {
        let rig = rig();
        rig.server.deck.lock().unwrap().turn(monotonic());
        let ending = rig.server.clone();
        thread::scope(|scope| {
            let reading = scope.spawn(|| rig.ask("GET /state", ""));
            // The first answer is there before the stream can end.
            while ending.states.count() == 0 {
                thread::yield_now();
            }
            ending.board.close();
            let answer = reading.join().unwrap();
            assert!(answer.contains(r#""state":"idle""#), "{answer}");
            assert!(answer.ends_with("0\r\n\r\n"), "{answer}");
        });
        ending.wait(Duration::from_secs(10));
    }

    #[test]
    fn the_wave_of_a_layer_is_a_stream_that_ends() {
        let rig = rig();
        rig.check("PUT /load", LOAD, DONE, "");
        let request = "GET /waves?layer=l1&from=-9600&step=4800&count=2";
        rig.check(request, "", "200 OK", r#""peaks":[null,null]"#);
    }

    #[test]
    fn a_song_can_be_unloaded_and_an_old_session_searched() {
        let rig = rig();
        rig.check("PUT /load", LOAD, DONE, "");
        rig.check("DELETE /load", "", DONE, "");
        rig.check("DELETE /load", "", DONE, "");
        let state = rig.server.board.next(0, Duration::ZERO);
        assert!(matches!(state, Next::State(_, state) if state.song.is_none()));
        let samples = [0.5; 100];
        rig.disk
            .track(Store::Outbox, "session", "guitar", 48_000, &samples);
        let request = "GET /sounds?recording=session";
        let want = r#"{"sampleRate":48000,"frames":100,"sounds":{"guitar":{"from":0,"to":100}}}"#;
        rig.check(request, "", "200 OK", want);
        let _held = [rig.server.sounds.enter(), rig.server.sounds.enter()];
        rig.check(request, "", BUSY, "Two sessions");
    }

    #[test]
    fn too_many_readers_are_refused() {
        let rig = rig();
        rig.check("PUT /load", LOAD, DONE, "");
        let _held: Vec<Reader> = std::iter::from_fn(|| rig.server.waves.enter()).collect();
        let request = "GET /waves?layer=l1&from=0&step=4800&count=2";
        rig.check(request, "", BUSY, "16 clients");
        let _held: Vec<Reader> = std::iter::from_fn(|| rig.server.states.enter()).collect();
        rig.check("GET /state", "", BUSY, "16 clients");
    }
}
