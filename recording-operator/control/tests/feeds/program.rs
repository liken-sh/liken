//! A program that control connects to, in memory. It does what a script says.

use std::collections::HashMap;
use std::io;
use std::sync::{Arc, Mutex, MutexGuard};

use hyper::StatusCode;
use studio_control::feeds::http::{Client, Dialing, Stream};
use tokio::io::{AsyncReadExt, AsyncWriteExt, DuplexStream, duplex, split};
use tokio::sync::mpsc::{UnboundedSender, unbounded_channel};
use tokio::time::{Duration, Instant, sleep};

use super::script::{Do, Step};

/// What happens to a stream that is open.
enum Next {
    Sends(String),
    /// The program ends the answer, as a server that stops does.
    Ends,
    /// The connection breaks.
    Breaks,
}

#[derive(Default)]
struct State {
    mode: Do,
    status: HashMap<String, u16>,
    /// What each stream begins with.
    says: HashMap<String, String>,
    answers: HashMap<String, Step>,
    streams: Vec<(String, UnboundedSender<Next>)>,
    requests: Vec<String>,
}

#[derive(Clone)]
pub struct Program {
    began: Instant,
    state: Arc<Mutex<State>>,
}

impl Program {
    pub fn new(up: bool, says: HashMap<String, String>) -> Self {
        let state = State {
            mode: if up { Do::Up } else { Do::Down },
            says,
            ..State::default()
        };
        Self {
            began: Instant::now(),
            state: Arc::new(Mutex::new(state)),
        }
    }

    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap()
    }

    pub fn client(&self) -> Client {
        let program = self.clone();
        Client::new(Arc::new(move |address| {
            Box::pin(program.clone().connect(address)) as Dialing
        }))
    }

    /// Returns what arrived since the last call.
    pub fn requests(&self) -> Vec<String> {
        let mut requests = std::mem::take(&mut self.state().requests);
        requests.sort();
        requests
    }

    /// Does what a step says about the program.
    pub fn act(&self, step: &Step) {
        let mut state = self.state();
        let (path, text) = (step.path.clone(), step.text.clone());
        match step.r#do {
            Do::Up | Do::Down | Do::Lost | Do::Mute => state.mode = step.r#do,
            Do::Status => _ = state.status.insert(path, step.status),
            Do::Says => _ = state.says.insert(path, text),
            Do::Answer | Do::Hang | Do::Break => _ = state.answers.insert(path, step.clone()),
            Do::Send => state.send(&path, || Next::Sends(text.clone())),
            Do::End => state.send(&path, || Next::Ends),
            Do::Cut => state.send(&path, || Next::Breaks),
            _ => {}
        }
    }

    async fn connect(self, address: String) -> io::Result<Box<dyn Stream>> {
        let mode = self.state().mode;
        match mode {
            Do::Down => return Err(io::ErrorKind::ConnectionRefused.into()),
            Do::Lost => std::future::pending().await,
            _ => {}
        }
        let (client, server) = duplex(1 << 20);
        tokio::spawn(self.serve(server, address, mode == Do::Mute));
        Ok(Box::new(client))
    }

    async fn serve(self, server: DuplexStream, address: String, mute: bool) {
        let (mut reader, mut writer) = split(server);
        let Some((method, target, body)) = request(&mut reader).await else {
            return;
        };
        let path = target.split('?').next().unwrap_or_default().to_owned();
        let (answer, status, says) = {
            let mut state = self.state();
            let at = self.began.elapsed().as_millis();
            let asked = format!("{at} {method} {address}{target} {body}");
            state.requests.push(asked.trim_end().to_owned());
            let status = state.status.get(&path).copied().unwrap_or(200);
            let says = state.says.get(&path).cloned().unwrap_or_default();
            (state.answers.get(&path).cloned(), status, says)
        };
        // The client sends nothing more, so the next byte is the end of its connection.
        let gone = async { while reader.read_u8().await.is_ok() {} };
        let hangs = answer.as_ref().is_some_and(|step| step.r#do == Do::Hang);
        let answers = async {
            if mute || hangs {
                std::future::pending().await
            } else if method != "GET" || path == "/sounds" {
                let answer = answer.unwrap_or(Step {
                    status: 204,
                    ..Step::default()
                });
                sleep(Duration::from_millis(answer.after)).await;
                if answer.r#do != Do::Break {
                    say(&mut writer, &whole(answer.status, &answer.text)).await;
                }
            } else if status != 200 {
                say(&mut writer, &whole(status, "")).await;
            } else {
                self.stream(&mut writer, path, says).await;
            }
        };
        tokio::select! {
            () = gone => {}
            () = answers => {}
        }
    }

    async fn stream(&self, writer: &mut (impl AsyncWriteExt + Unpin), path: String, says: String) {
        let (sender, mut queue) = unbounded_channel();
        self.state().streams.push((path, sender));
        let head = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n";
        say(writer, head).await;
        if !says.is_empty() {
            say(writer, &part(&says)).await;
        }
        while let Some(next) = queue.recv().await {
            match next {
                Next::Sends(text) => say(writer, &part(&text)).await,
                Next::Ends => return say(writer, "0\r\n\r\n").await,
                Next::Breaks => return,
            }
        }
    }
}

impl State {
    fn send(&mut self, path: &str, next: impl Fn() -> Next) {
        self.streams.retain(|(of, stream)| {
            let is_meant = path.is_empty() || of == path;
            !is_meant || stream.send(next()).is_ok()
        });
    }
}

async fn say(writer: &mut (impl AsyncWriteExt + Unpin), text: &str) {
    // The client can be gone, which is up to it.
    let _ = writer.write_all(text.as_bytes()).await;
}

fn part(text: &str) -> String {
    format!("{:x}\r\n{text}\r\n", text.len())
}

fn whole(status: u16, text: &str) -> String {
    let status = StatusCode::from_u16(status).unwrap();
    let length = match status {
        StatusCode::NO_CONTENT => String::new(),
        _ => format!("Content-Length: {}\r\n", text.len()),
    };
    format!("HTTP/1.1 {status}\r\nConnection: close\r\n{length}\r\n{text}")
}

/// Reads a request: its method, its target, and its body.
async fn request(reader: &mut (impl AsyncReadExt + Unpin)) -> Option<(String, String, String)> {
    let mut head = Vec::new();
    while !head.ends_with(b"\r\n\r\n") {
        head.push(reader.read_u8().await.ok()?);
    }
    let head = String::from_utf8(head).ok()?;
    let mut words = head.split(' ');
    let (method, target) = (words.next()?.to_owned(), words.next()?.to_owned());
    let mut headers = head.lines().filter_map(|line| line.split_once(": "));
    let length = headers.find(|(name, _)| name.eq_ignore_ascii_case("content-length"));
    let mut body = vec![0; length.map_or(0, |(_, length)| length.parse().unwrap())];
    reader.read_exact(&mut body).await.ok()?;
    Some((method, target, String::from_utf8(body).ok()?))
}
