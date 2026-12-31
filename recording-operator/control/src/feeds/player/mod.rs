//! The connections to the player of a song's layers (`recorder/PLAYER.md`): its state, the
//! song and the mix that it has, and the commands. The loop of control only says what it
//! wants, and never waits.
//!
//! The song, the mix, and the commands go out beside one another, so a song that the player
//! takes slowly holds back no mute and no stop. A command that starts something waits for the
//! song and the mix that were there when somebody pressed the key. A stop waits for nothing.

mod commands;
mod wishes;

use std::collections::HashMap;
use std::pin::pin;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use bytes::Bytes;
use hyper::{Method, StatusCode};
use serde::Serialize;
use tokio::sync::{Notify, watch};
use tokio::task::JoinSet;

use self::commands::Waiting;
use self::wishes::{Kind, Wish};
use super::http::{Client, Failure, Task, within};
use super::lines::{Following, Hears, LineStream};
use super::{Log, Tell, lock, read};
use crate::encoding;
use crate::now::Clock;
use crate::player::{Command, Load, Mix, Said};
use crate::time::Time;

/// How long the player can say nothing. It sends a line at least each second.
const SILENCE: Duration = Duration::from_secs(3);

/// What became of a command.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Outcome {
    Accepted,
    /// The command, or the song or the mix that it needs, is wrong.
    Refused,
    NotNow,
    NoSink,
    /// The player didn't answer.
    Gone,
    /// The player hadn't taken the song in time, so the command never went out.
    Slow,
    /// A stop came before the command went out.
    Withdrawn,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Answer {
    pub command: Command,
    pub outcome: Outcome,
    /// What the player said about a refusal.
    pub message: String,
}

/// What control knows about the player.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Heard {
    /// The last line, also of a connection that ended, and when it came.
    pub state: Option<Arc<Said>>,
    pub heard_at: Time,
    pub connected: bool,
    /// Why the player refused the song or the mix that it was sent last.
    pub problem: String,
    /// The commands that got an answer since the last call of `take`, in the order of the
    /// answers.
    pub answers: Vec<Answer>,
}

struct State {
    address: String,
    /// Counts the addresses, so the last lines of the stream before this one don't count.
    place: u64,
    state: Option<Following>,
    /// Counts the connections that ended. With a connection, everything ends that was sent to
    /// its player.
    connection: watch::Sender<u64>,
    connected: bool,

    said: Option<Arc<Said>>,
    heard_at: Time,
    answers: Vec<Answer>,

    song: Wish,
    mix: Wish,

    /// The commands that start something, and have to wait.
    waiting: Vec<Waiting>,
    /// The one of them that is under way.
    sending: Option<Command>,
    /// How many stops are under way.
    stops: usize,
    /// The stop that came while its own run was being sent.
    stop_again: Option<Command>,

    /// The last failure at each path.
    logged: HashMap<&'static str, String>,
}

struct Shared {
    client: Client,
    clock: Clock,
    tell: Tell,
    log: Log,
    state: Mutex<State>,
    /// Wakes the commands when something changes that one of them waits for.
    moved: Notify,
    song_asked: Notify,
    mix_asked: Notify,
}

/// Follows the player of one Recorder, also when it moves to another address.
pub struct PlayerFeed {
    shared: Arc<Shared>,
    /// The stops that are under way.
    stops: Mutex<JoinSet<()>>,
    _tasks: [Task; 3],
}

struct Lines {
    shared: Arc<Shared>,
    place: u64,
}

impl Hears for Lines {
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let said: Said = read(line)?;
        {
            let mut state = lock(&self.shared.state);
            if state.place == self.place {
                self.shared.hear(&mut state, said);
            }
        }
        (self.shared.tell)();
        Ok(())
    }

    fn ended(&mut self) {
        {
            let mut state = lock(&self.shared.state);
            if state.place == self.place {
                self.shared.disconnect(&mut state);
            }
        }
        (self.shared.tell)();
    }
}

impl Shared {
    fn hear(&self, state: &mut State, said: Said) {
        if !state.connected {
            state.connected = true;
            if state.song.body.is_none() && !said.song.is_empty() {
                // The song is from the control before this one.
                state.song.number += 1;
            }
            self.song_asked.notify_one();
            self.mix_asked.notify_one();
        }
        state.said = Some(Arc::new(said));
        state.heard_at = self.clock.now();
    }

    /// Forgets what the player had. The last line stays, because the place of a take comes
    /// from it.
    fn disconnect(&self, state: &mut State) {
        state.connected = false;
        state.connection.send_modify(|connection| *connection += 1);
        (state.song.answered, state.mix.answered) = (0, 0);
        self.moved.notify_one();
    }

    /// Keeps the answer of a command for `take`.
    fn answer(&self, state: &mut State, command: Command, outcome: Outcome, message: String) {
        state.answers.push(Answer {
            command,
            outcome,
            message,
        });
        (self.tell)();
    }

    /// Sends a request, and returns the status and, for a refusal, what the player said.
    async fn ask(
        &self,
        address: &str,
        method: Method,
        path: &'static str,
        body: Option<Bytes>,
        limit: Duration,
    ) -> Result<(StatusCode, String), Failure> {
        let asking = async {
            // The body of a DELETE is empty, and has its type all the same.
            let body = body.unwrap_or_default();
            let mut answer = self.client.ask(address, method, path, Some(body)).await?;
            if answer.status.is_success() {
                return Ok((answer.status, String::new()));
            }
            let said = answer.said().await;
            let mut text = String::from_utf8_lossy(said.trim_ascii()).into_owned();
            if text.is_empty() {
                text = answer.status.canonical_reason().unwrap_or_default().into();
            }
            Ok((answer.status, text))
        };
        within(limit, asking).await
    }

    /// Logs a failure once, until the same path works again or fails in another way.
    fn note(&self, path: &'static str, answered: &Result<(StatusCode, String), Failure>) {
        let text = match answered {
            Err(why) => format!("sending {path} to the player: {why}"),
            Ok((status, _)) if status.is_success() => String::new(),
            Ok((status, said)) => {
                format!(
                    "the player answered {path} with {}: {said}",
                    status.as_u16()
                )
            }
        };
        let last = lock(&self.state).logged.insert(path, text.clone());
        if !text.is_empty() && last.as_ref() != Some(&text) {
            (self.log)(text);
        }
    }
}

/// Runs something for as long as a connection lasts.
async fn during<T>(
    connection: watch::Receiver<u64>,
    act: impl Future<Output = Result<T, Failure>>,
) -> Result<T, Failure> {
    let mut connection = connection;
    let mut act = pin!(act);
    tokio::select! {
        biased;
        _ = connection.changed() => Err(Failure::Other("context canceled".to_owned())),
        result = &mut act => result,
    }
}

impl PlayerFeed {
    /// Starts without an address.
    #[must_use]
    pub fn start(client: Client, clock: Clock, tell: Tell, log: Log) -> Self {
        let shared = Arc::new(Shared {
            client,
            clock,
            tell,
            log,
            state: Mutex::new(State {
                address: String::new(),
                place: 0,
                state: None,
                connection: watch::Sender::new(0),
                connected: false,
                said: None,
                heard_at: Time::NEVER,
                answers: vec![],
                song: Wish::default(),
                mix: Wish::default(),
                waiting: vec![],
                sending: None,
                stops: 0,
                stop_again: None,
                logged: HashMap::new(),
            }),
            moved: Notify::new(),
            song_asked: Notify::new(),
            mix_asked: Notify::new(),
        });
        let tasks = [
            Task(tokio::spawn(shared.clone().keep_sending(Kind::Song))),
            Task(tokio::spawn(shared.clone().keep_sending(Kind::Mix))),
            Task(tokio::spawn(shared.clone().send_commands())),
        ];
        Self {
            shared,
            stops: Mutex::new(JoinSet::new()),
            _tasks: tasks,
        }
    }

    /// Follows the player at an address, and none when it is empty.
    pub fn connect(&self, address: &str) {
        let mut state = lock(&self.shared.state);
        if address == state.address {
            return;
        }
        state.state = None;
        if state.connected {
            // The loop asks for another address after it took what the feed knows.
            (self.shared.tell)();
        }
        state.place += 1;
        address.clone_into(&mut state.address);
        self.shared.disconnect(&mut state);
        if address.is_empty() {
            return;
        }
        let stream = LineStream {
            program: "player",
            client: self.shared.client.clone(),
            address: address.to_owned(),
            path: "/state".to_owned(),
            silence: SILENCE,
            paced: false,
        };
        state.state = Some(stream.follow(Lines {
            shared: self.shared.clone(),
            place: state.place,
        }));
    }

    /// Returns what the player said last, and the answers since the last call.
    #[must_use]
    pub fn take(&self) -> Heard {
        let mut state = lock(&self.shared.state);
        let problem = if state.song.problem.is_empty() {
            &state.mix.problem
        } else {
            &state.song.problem
        };
        Heard {
            state: state.said.clone(),
            heard_at: state.heard_at,
            connected: state.connected,
            problem: problem.clone(),
            answers: std::mem::take(&mut state.answers),
        }
    }

    /// Says which song the player has to have.
    pub fn load(&self, song: &Load) {
        self.want(Kind::Song, song);
    }

    /// Mixes what people hear.
    pub fn mix(&self, mix: &Mix) {
        self.want(Kind::Mix, mix);
    }

    /// Says that the player has to have no song.
    pub fn unload(&self) {
        let mut state = lock(&self.shared.state);
        (state.song.body, state.mix.body) = (None, None);
        state.song.number += 1;
        self.shared.song_asked.notify_one();
    }

    fn want(&self, kind: Kind, value: &impl Serialize) {
        // A song and a mix have only texts and numbers, which always have a JSON.
        let body = Bytes::from(encoding::to_vec(value).unwrap_or_default());
        let mut state = lock(&self.shared.state);
        let wish = state.wish(kind);
        if wish.body.as_ref() != Some(&body) {
            wish.body = Some(body);
            wish.number += 1;
            self.shared.asked(kind).notify_one();
        }
    }
}
