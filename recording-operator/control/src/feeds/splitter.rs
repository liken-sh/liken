//! The connections to the splitter: the state that the screen shows, and what the splitter
//! plays. `splitter/README.md` documents both, and `splitter/testdata/state.jsonl` has
//! examples of the lines.

use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use bytes::Bytes;
use hyper::Method;
use serde::Deserialize;
use tokio::sync::Notify;
use tokio::time::sleep;

use super::http::{Client, Failure, Task, status_words, within};
use super::lines::{Following, Hears, LineStream};
use super::{Log, Tell, lock, read};
use crate::room::loudness::{Loudness, SILENCE as SILENCE_LEVEL};

/// How long the splitter can say nothing. It sends a line at least each second.
const SILENCE: Duration = Duration::from_secs(3);

/// The limit of one PUT, and the wait after one that failed. Nothing tells a client when it
/// works again.
const PUT_PATIENCE: Duration = Duration::from_secs(5);
const RETRY: Duration = Duration::from_secs(1);

const DIRECT: &str = "/direct";
const WITHOUT: &str = "/without";

/// One line of the stream.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct State {
    pub state: String,
    pub message: String,
    /// How many seconds after the backing track the song is heard.
    pub delay: Option<f64>,
    pub model: String,
    /// The parts of the model in its order. There are none when the splitter can't read
    /// the model.
    pub parts: Vec<Part>,
    /// The whole song, at the time when the sound goes out. While the splitter rests, it is
    /// what arrives from the phone now, and nobody hears it from the splitter.
    #[serde(rename = "song")]
    pub backing: Sides,
    /// What is left of the song, at the same time.
    pub heard: Sides,
}

/// A part of the model.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Part {
    pub name: String,
    /// The letter of its key, or nothing.
    pub key: String,
    /// Nobody hears it, which is true some time after the Recorder says so.
    pub out: bool,
}

/// The peaks of a stereo sound in dBFS, and `None` for silence.
#[derive(Clone, Copy, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Sides {
    pub left: Option<f64>,
    pub right: Option<f64>,
}

impl Sides {
    /// Returns both sides with a number for silence.
    fn loudness(self) -> Loudness {
        let levels = [self.left, self.right].map(|side| side.unwrap_or(SILENCE_LEVEL));
        Loudness::measured(&levels, &[])
    }
}

/// Reads a line. A key that isn't a letter is none.
pub fn read_state(line: &[u8]) -> Result<State, String> {
    let mut state: State = read(line)?;
    for part in &mut state.parts {
        if !matches!(part.key.as_bytes(), [b'a'..=b'z']) {
            part.key.clear();
        }
    }
    Ok(state)
}

/// What the splitter said, for the screen.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Taken {
    /// `None` while the splitter doesn't answer.
    pub state: Option<Arc<State>>,
    /// The peaks of both sides, and nothing without any.
    pub heard: Vec<f64>,
    pub backing: Vec<f64>,
}

#[derive(Default)]
struct Shared {
    state: Option<Arc<State>>,
    heard: Loudness,
    backing: Loudness,
    /// What the mixer says, and what the Recorder says. Each is `None` before anybody said
    /// it.
    direct: Option<bool>,
    without: Option<Vec<String>>,
    /// The last body that the splitter accepted at each path. A new connection begins without
    /// any, because a splitter that restarted plays nothing until somebody tells it the
    /// parts, and doesn't know that it has to rest.
    sent: HashMap<&'static str, Bytes>,
    /// Counts the connections that ended.
    connection: u64,
}

/// One PUT, and the connection that it is for.
struct Change {
    path: &'static str,
    body: Bytes,
    connection: u64,
}

impl Shared {
    /// Returns what to send next, or `None` when the splitter has everything. The parts come
    /// second, because a splitter that has them plays the song. It refuses a name that its
    /// model doesn't have, so those stay out.
    fn unsent(&self) -> Option<Change> {
        let (state, without) = (self.state.as_ref()?, self.without.as_ref()?);
        let change = |path, body: String| {
            let body = Bytes::from(body);
            (self.sent.get(path) != Some(&body)).then_some(Change {
                path,
                body,
                connection: self.connection,
            })
        };
        if let Some(direct) = self.direct
            && let Some(next) = change(DIRECT, direct.to_string())
        {
            return Some(next);
        }
        if state.parts.is_empty() {
            return None;
        }
        let names: Vec<_> = state
            .parts
            .iter()
            .map(|part| &part.name)
            .filter(|name| without.contains(name))
            .collect();
        change(WITHOUT, serde_json::json!(names).to_string())
    }

    /// Keeps what the splitter has, unless there is a new connection, which can be to a
    /// splitter that restarted.
    fn accepted(&mut self, change: Change) {
        if self.connection == change.connection {
            self.sent.insert(change.path, change.body);
        }
    }
}

/// Follows one splitter.
pub struct SplitterFeed {
    pub address: String,
    shared: Arc<Mutex<Shared>>,
    asked: Arc<Notify>,
    _state: Following,
    _sending: Task,
}

struct Lines {
    shared: Arc<Mutex<Shared>>,
    asked: Arc<Notify>,
    tell: Tell,
}

impl Hears for Lines {
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let state = read_state(line)?;
        {
            let mut shared = lock(&self.shared);
            shared.heard.add(&state.heard.loudness());
            shared.backing.add(&state.backing.loudness());
            shared.state = Some(Arc::new(state));
        }
        self.asked.notify_one();
        (self.tell)();
        Ok(())
    }

    fn ended(&mut self) {
        {
            let mut shared = lock(&self.shared);
            shared.state = None;
            shared.sent.clear();
            (shared.heard, shared.backing) = Default::default();
            shared.connection += 1;
        }
        (self.tell)();
    }
}

impl SplitterFeed {
    #[must_use]
    pub fn start(client: Client, address: String, tell: Tell, log: Log) -> Self {
        let shared = Arc::new(Mutex::new(Shared::default()));
        let asked = Arc::new(Notify::new());
        let stream = LineStream {
            program: "splitter",
            client: client.clone(),
            address: address.clone(),
            path: "/state".to_owned(),
            silence: SILENCE,
            paced: false,
        };
        let state = stream.follow(Lines {
            shared: shared.clone(),
            asked: asked.clone(),
            tell,
        });
        let sending = send(client, address.clone(), shared.clone(), asked.clone(), log);
        Self {
            address,
            shared,
            asked,
            _state: state,
            _sending: Task(tokio::spawn(sending)),
        }
    }

    /// Returns what the splitter said last, and the peaks since the last line of the screen.
    pub fn take(&self) -> Taken {
        let shared = lock(&self.shared);
        Taken {
            state: shared.state.clone(),
            heard: shared.heard.peaks().to_vec(),
            backing: shared.backing.peaks().to_vec(),
        }
    }

    /// Starts the peaks of the next line of the screen.
    pub fn shown(&self) {
        let mut shared = lock(&self.shared);
        (shared.heard.shown, shared.backing.shown) = (true, true);
    }

    /// Says whether the splitter rests, because people hear the phone itself, and which parts
    /// nobody hears otherwise. Without a `direct`, the splitter keeps the mode that it has. A
    /// control that restarts would otherwise play the split song over an open phone, until
    /// the mixer says something.
    pub fn tell(&self, direct: Option<bool>, without: Vec<String>) {
        {
            let mut shared = lock(&self.shared);
            (shared.direct, shared.without) = (direct, Some(without));
        }
        self.asked.notify_one();
    }
}

/// Sends everything once for each connection, and whenever it changes.
async fn send(
    client: Client,
    address: String,
    shared: Arc<Mutex<Shared>>,
    asked: Arc<Notify>,
    log: Log,
) {
    let mut logged = String::new();
    loop {
        let next = lock(&shared).unsent();
        let Some(change) = next else {
            asked.notified().await;
            continue;
        };
        let answered = within(PUT_PATIENCE, put(&client, &address, &change)).await;
        match answered.map_err(|failure| failure.to_string()) {
            Ok(()) => {
                lock(&shared).accepted(change);
                logged.clear();
                continue;
            }
            Err(why) if why != logged => {
                log(format!("telling the splitter what to play: {why}"));
                logged = why;
            }
            Err(_) => {}
        }
        sleep(RETRY).await;
    }
}

async fn put(client: &Client, address: &str, change: &Change) -> Result<(), Failure> {
    let mut answer = client
        .ask(address, Method::PUT, change.path, Some(change.body.clone()))
        .await?;
    if answer.status.is_success() {
        return Ok(());
    }
    let said = answer.said().await;
    Err(Failure::Other(format!(
        "the splitter answered PUT {} with {}: {}",
        change.path,
        status_words(answer.status),
        String::from_utf8_lossy(said.trim_ascii())
    )))
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The examples are the contract with the splitter (splitter/README.md).
    #[test]
    fn control_reads_the_examples_of_the_splitter() {
        let examples = include_str!("../../../splitter/testdata/state.jsonl");
        let lines: Vec<_> = examples
            .lines()
            .map(|line| read_state(line.as_bytes()).unwrap())
            .collect();
        assert!(lines.iter().all(|line| !line.state.is_empty()));
        assert!(lines.iter().any(|line| line.delay.is_some()));
        assert!(lines.iter().any(|line| line.heard.left.is_some()));
        let parts: Vec<_> = lines.iter().flat_map(|line| &line.parts).collect();
        assert!(parts.iter().all(|part| !part.key.is_empty()));
        assert!(parts.iter().any(|part| part.out));
    }
}
