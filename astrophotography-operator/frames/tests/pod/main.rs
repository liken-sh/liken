//! A pod of the operator in the test's process: the program on a port of its
//! own, and a plate-solver that gives one fixed response.

mod answers;
mod deletes;
mod waits;

use std::collections::BTreeMap;
use std::future::pending;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};

use frames::outbox::Outbox;
use frames::server::{self, Program};
use frames::solver::Solver;
use plate_solver_questions::client::Client;
use serde_json::Value;
use tempfile::TempDir;
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream, UnixListener};
use tokio::sync::mpsc;
use tokio::time::{Duration, timeout};

/// A request or a response.
#[derive(Debug)]
struct Message {
    /// Such as `POST /solve HTTP/1.1`, or `HTTP/1.1 200 OK`.
    first: String,
    /// By the lowercase name.
    headers: BTreeMap<String, String>,
    body: String,
}

impl Message {
    /// Reads one message, whose headers give the length of its body.
    async fn read(stream: &mut (impl AsyncRead + Unpin)) -> Self {
        let mut bytes = Vec::new();
        let end = loop {
            if let Some(end) = bytes.windows(4).position(|four| four == b"\r\n\r\n") {
                break end;
            }
            let read = stream.read_buf(&mut bytes).await.unwrap();
            assert_ne!(read, 0, "the message ends in its headers: {bytes:?}");
        };
        let head = String::from_utf8(bytes[..end].to_vec()).unwrap();
        let mut lines = head.split("\r\n").map(str::to_string);
        let first = lines.next().unwrap();
        let headers: BTreeMap<_, _> = lines
            .map(|line| {
                let (name, value) = line.split_once(": ").unwrap();
                (name.to_lowercase(), value.to_string())
            })
            .collect();
        let length = headers.get("content-length").map_or("0", String::as_str);
        let mut body = bytes.split_off(end + 4);
        while body.len() < length.parse().unwrap() {
            let read = stream.read_buf(&mut body).await.unwrap();
            assert_ne!(read, 0, "the message ends in its body");
        }
        let body = String::from_utf8(body).unwrap();
        Self {
            first,
            headers,
            body,
        }
    }

    fn json(&self) -> Value {
        serde_json::from_str(&self.body).unwrap_or(Value::Null)
    }
}

fn message(first: &str, body: &str) -> String {
    let length = body.len();
    format!("{first}\r\nHost: pod\r\nContent-Length: {length}\r\n\r\n{body}")
}

/// What the pod's plate-solver does with a question.
enum PlateSolver {
    /// Nothing listens on the socket.
    Away,
    /// It reads the question, and never answers it.
    Busy,
    Responds(String),
}

struct Pod {
    directory: TempDir,
    connection: TcpStream,
    log: Arc<Mutex<Vec<String>>>,
    questions: mpsc::UnboundedReceiver<Message>,
    /// Gets a message when the program closes the connection of a question
    /// that has no answer.
    given_up: mpsc::UnboundedReceiver<()>,
}

impl Pod {
    async fn outbox(plate_solver: PlateSolver) -> Self {
        Self::start(plate_solver, |directory, client, log| {
            Program::Outbox(Outbox::new(directory, client, log))
        })
        .await
    }

    async fn solver(plate_solver: PlateSolver) -> Self {
        Self::start(plate_solver, |_, client, log| {
            Program::Solver(Solver::new(client, log))
        })
        .await
    }

    async fn start(
        plate_solver: PlateSolver,
        program: impl FnOnce(PathBuf, Client, frames::log::Log) -> Program,
    ) -> Self {
        let directory = TempDir::new().unwrap();
        let outbox = directory.path().join("outbox");
        std::fs::create_dir(&outbox).unwrap();
        let socket = directory.path().join("plate-solver.sock");
        let (asked, questions) = mpsc::unbounded_channel();
        let (gave_up, given_up) = mpsc::unbounded_channel();
        if !matches!(plate_solver, PlateSolver::Away) {
            let listener = UnixListener::bind(&socket).unwrap();
            tokio::spawn(async move {
                let (mut stream, _) = listener.accept().await.unwrap();
                asked.send(Message::read(&mut stream).await).unwrap();
                if let PlateSolver::Responds(response) = plate_solver {
                    stream.write_all(response.as_bytes()).await.unwrap();
                    return pending().await;
                }
                assert_eq!(stream.read(&mut [0]).await.unwrap(), 0);
                let _ = gave_up.send(());
            });
        }
        let log = Arc::new(Mutex::new(Vec::new()));
        let lines = Arc::clone(&log);
        let log_line = Box::new(move |line: &str| lines.lock().unwrap().push(line.to_string()));
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let address = listener.local_addr().unwrap();
        let program = program(outbox, Client::new(socket), log_line);
        tokio::spawn(server::serve(listener, program));
        Self {
            directory,
            connection: TcpStream::connect(address).await.unwrap(),
            log,
            questions,
            given_up,
        }
    }

    fn directory(&self) -> &Path {
        self.directory.path()
    }

    /// The path of a file in the outbox.
    fn file(&self, path: &str) -> PathBuf {
        self.directory().join("outbox").join(path)
    }

    /// Writes an empty file in the outbox.
    fn write(&self, path: &str) {
        let file = self.file(path);
        std::fs::create_dir_all(file.parent().unwrap()).unwrap();
        std::fs::write(file, "").unwrap();
    }

    async fn send(&mut self, request: &str) {
        self.connection.write_all(request.as_bytes()).await.unwrap();
    }

    async fn ask(&mut self, request: &str) -> Message {
        self.send(request).await;
        Message::read(&mut self.connection).await
    }

    /// The question that plate-solver got, if there was one.
    fn question(&mut self) -> Option<Message> {
        self.questions.try_recv().ok()
    }

    /// Waits for a question, closes the connection of the request, and waits
    /// for the end of the question. Returns the log.
    async fn close_while_busy(mut self) -> Vec<String> {
        self.questions.recv().await.unwrap();
        drop(self.connection);
        let given_up = timeout(Duration::from_secs(30), self.given_up.recv());
        given_up.await.unwrap().unwrap();
        self.log.lock().unwrap().clone()
    }

    fn log(&self) -> Vec<String> {
        self.log.lock().unwrap().clone()
    }
}

/// Whether a line of the log is the expected one, with the time that the work
/// took in place of `TIME`.
fn matches(line: &str, want: &str, whole: bool) -> bool {
    let (before, after) = want.split_once("TIME").unwrap();
    let Some(rest) = line.strip_prefix(before) else {
        return false;
    };
    let number = rest.trim_start_matches(|c: char| c.is_ascii_digit() || c == '.');
    let unit = number.strip_prefix("ms").or(number.strip_prefix('s'));
    unit.is_some_and(|rest| {
        if whole {
            rest == after
        } else {
            rest.starts_with(after)
        }
    })
}
