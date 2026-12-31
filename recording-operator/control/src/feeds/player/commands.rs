//! The commands for the player. One is never sent twice, except for a stop that overtook its
//! own run.

use std::sync::Arc;
use std::time::Duration;

use bytes::Bytes;
use hyper::{Method, StatusCode};
use tokio::sync::watch;
use tokio::time::{Instant, sleep_until};

use super::super::{http::Failure, lock};
use super::{Outcome, PlayerFeed, Shared, State, during};
use crate::encoding;
use crate::player::{Command, Do};

/// How long a command can take from the key to its answer. A take that starts later would
/// surprise people.
const LIMIT: Duration = Duration::from_secs(3);

const PATH: &str = "/play";

/// A listen, a jump, or a take that hasn't gone out.
pub(super) struct Waiting {
    command: Command,
    connection: u64,
    until: Instant,
    /// The numbers of the song and the mix that it needs.
    song: u64,
    mix: u64,
}

/// What hinders a command.
enum Hindrance {
    /// It can go out later.
    Waits,
    /// It never can.
    Never(Outcome, String),
}

/// A command that can go out.
struct Ready {
    waited: Waiting,
    address: String,
    connection: watch::Receiver<u64>,
}

impl State {
    fn hindrance(&self, next: &Waiting) -> Option<Hindrance> {
        let never = |outcome| Some(Hindrance::Never(outcome, String::new()));
        if next.connection != *self.connection.borrow() {
            return never(Outcome::Gone);
        }
        if Instant::now() >= next.until {
            return never(Outcome::Slow);
        }
        if self.stops > 0 {
            // A listen that arrives before the stop of a take is refused.
            return Some(Hindrance::Waits);
        }
        for (wish, needs) in [(&self.song, next.song), (&self.mix, next.mix)] {
            if wish.answered < needs {
                return Some(Hindrance::Waits);
            }
            if needs > 0 && !wish.problem.is_empty() {
                // The player would play the song that it had before.
                return Some(Hindrance::Never(Outcome::Refused, wish.problem.clone()));
            }
        }
        None
    }

    /// Says whether a run goes on. Then only the answer to its command got lost.
    fn plays(&self, run: &str) -> bool {
        use crate::player::Doing::{Failed, Stopped};
        self.said
            .as_ref()
            .is_some_and(|said| said.run == run && !matches!(said.state, Stopped | Failed))
    }
}

impl PlayerFeed {
    /// Sends a command. It returns at once, and `take` has the answer later.
    pub fn play(&self, command: Command) {
        let mut state = lock(&self.shared.state);
        if command.r#do == Do::Stop {
            self.stop(&mut state, command);
            return;
        }
        if !state.connected {
            self.shared
                .answer(&mut state, command, Outcome::Gone, String::new());
            return;
        }
        let jumps = command.r#do == Do::Jump;
        let next = Waiting {
            connection: *state.connection.borrow(),
            until: Instant::now() + LIMIT,
            song: if jumps { 0 } else { state.song.number },
            mix: if jumps { 0 } else { state.mix.number },
            command,
        };
        if jumps
            && let Some(last) = state.waiting.last_mut()
            && last.command.r#do == Do::Jump
            && last.command.run == next.command.run
        {
            // Only the newest place matters while somebody holds an arrow key.
            *last = next;
            return;
        }
        state.waiting.push(next);
        self.shared.moved.notify_one();
    }

    /// Sends a stop beside everything else.
    fn stop(&self, state: &mut State, command: Command) {
        let ends = |held: &mut Waiting| held.command.run == command.run;
        let mut withdrawn = false;
        for held in state.waiting.extract_if(.., ends).collect::<Vec<_>>() {
            withdrawn |= held.command.r#do != Do::Jump;
            self.shared
                .answer(state, held.command, Outcome::Withdrawn, String::new());
        }
        if withdrawn {
            // The player never heard of this run.
            self.shared
                .answer(state, command, Outcome::Accepted, String::new());
            return;
        }
        if state
            .sending
            .as_ref()
            .is_some_and(|sending| sending.run == command.run)
        {
            state.stop_again = Some(command.clone());
        }
        state.stops += 1;
        let (shared, address) = (self.shared.clone(), state.address.clone());
        let mut stops = lock(&self.stops);
        while stops.try_join_next().is_some() {}
        stops.spawn(async move {
            let (outcome, message) = shared.send(None, &address, &command, LIMIT).await;
            let mut state = lock(&shared.state);
            state.stops -= 1;
            shared.answer(&mut state, command, outcome, message);
            shared.moved.notify_one();
        });
    }
}

impl Shared {
    /// Sends a command once, for as long as a connection lasts when there is one.
    async fn send(
        &self,
        connection: Option<watch::Receiver<u64>>,
        address: &str,
        command: &Command,
        limit: Duration,
    ) -> (Outcome, String) {
        if address.is_empty() {
            return (Outcome::Gone, String::new());
        }
        // A command has only texts and numbers, which always have a JSON.
        let body = Bytes::from(encoding::to_vec(command).unwrap_or_default());
        let asking = self.ask(address, Method::PUT, PATH, Some(body), limit);
        let answered: Result<_, Failure> = match connection {
            Some(connection) => during(connection, asking).await,
            None => asking.await,
        };
        self.note(PATH, &answered);
        match answered {
            Err(_) => (Outcome::Gone, String::new()),
            Ok((status, _)) if status.is_success() => (Outcome::Accepted, String::new()),
            Ok((StatusCode::CONFLICT, said)) => (Outcome::NotNow, said),
            Ok((StatusCode::SERVICE_UNAVAILABLE, said)) => (Outcome::NoSink, said),
            Ok((_, said)) => (Outcome::Refused, said),
        }
    }

    /// Sends the commands that start something, one after the other.
    pub(super) async fn send_commands(self: Arc<Self>) {
        loop {
            let Ready {
                waited,
                address,
                connection,
            } = self.next_command().await;
            let left = waited.until.saturating_duration_since(Instant::now());
            let command = waited.command;
            let (mut outcome, message) =
                self.send(Some(connection), &address, &command, left).await;
            let again = {
                let mut state = lock(&self.state);
                if outcome == Outcome::Gone && state.plays(&command.run) {
                    outcome = Outcome::Accepted;
                }
                self.answer(&mut state, command, outcome, message);
                state.sending = None;
                state.stop_again.take()
            };
            if let Some(stop) = again {
                // The stop can have arrived before the command that it was for.
                self.send(None, &address, &stop, LIMIT).await;
            }
        }
    }

    /// Waits for a command that can go out, and answers the ones that never can.
    async fn next_command(&self) -> Ready {
        loop {
            let late = match self.look_at_the_first() {
                Ok(ready) => return ready,
                Err(late) => late,
            };
            tokio::select! {
                () = self.moved.notified() => {}
                () = sleep_until(late.unwrap_or_else(Instant::now)), if late.is_some() => {}
            }
        }
    }

    /// Returns the first command when it can go out, and otherwise when it is too late for
    /// it.
    fn look_at_the_first(&self) -> Result<Ready, Option<Instant>> {
        let mut state = lock(&self.state);
        loop {
            let Some(next) = state.waiting.first() else {
                return Err(None);
            };
            let hindrance = state.hindrance(next);
            if matches!(hindrance, Some(Hindrance::Waits)) {
                return Err(Some(next.until));
            }
            let next = state.waiting.remove(0);
            if let Some(Hindrance::Never(outcome, message)) = hindrance {
                self.answer(&mut state, next.command, outcome, message);
                continue;
            }
            state.sending = Some(next.command.clone());
            return Ok(Ready {
                address: state.address.clone(),
                connection: state.connection.subscribe(),
                waited: next,
            });
        }
    }
}
