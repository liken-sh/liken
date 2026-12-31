//! The mutes of inputs, as commands to `studio-operator` in `status.commands.mute` of a Mixer.
//! The screen shows what the mixer says about its mutes. What is here is only what became of a
//! key.
//!
//! No log line says which input it was, because somebody can type a password on this keyboard,
//! and the digits mute inputs.

#[cfg(test)]
mod tests;

use std::collections::{BTreeMap, BTreeSet};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use recording::{Mixer, MixerCommands, MixerStatus, MuteCommand};
use serde_json::json;
use tokio::sync::Notify;
use tokio::time::{Instant, sleep_until};

use super::mixers::AUX_INPUT;
use crate::cluster::Cluster;
use crate::feeds::{Log, Tell};
use crate::now::Clock;
use crate::requests::{KEYS, NO_ANSWER, Underway, complain};
use crate::time::Time;

/// How long a mute can take from the key to its result. `studio-operator` waits less than that
/// for the mixer.
const LIMIT: Duration = Duration::from_secs(3);

const NOT_SURE: &str = "Not sure that worked. Check the mixer";

/// A key press that muted nothing, or not for sure.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Fault {
    pub mixer: String,
    pub inputs: Vec<String>,
    /// A sentence for the screen.
    pub message: String,
}

/// One key press until it has a result. A row can have several inputs, such as the microphones
/// of a drum kit.
struct Press {
    mixer: String,
    muted: bool,
    at: Time,
    /// When the press is over without a result.
    until: Instant,
    /// The id of the command of each input that has no result yet.
    commands: BTreeMap<String, String>,
    is_sent: bool,
    /// The API server has the commands for sure. Without an answer, it can have them too.
    is_answered: bool,
    /// The inputs whose command the watch has shown.
    arrived: BTreeSet<String>,
}

/// What became of one command.
enum Outcome {
    Waits,
    /// The mixer did what it says, or somebody else gave a newer one.
    Done,
    Failed {
        message: String,
        /// Is for the log.
        cause: String,
    },
}

#[derive(Default)]
struct State {
    presses: Vec<Press>,
    faults: Vec<Fault>,
}

/// Sends the commands and waits for their results. Clones are the same.
#[derive(Clone)]
pub struct Mutes(Arc<Shared>);

struct Shared {
    cluster: Cluster,
    clock: Clock,
    changed: Tell,
    log: Log,
    asked: Notify,
    state: Mutex<State>,
}

/// The answer of the API server to the commands.
struct Sent {
    /// What the screen says when the Mixer has them for sure not.
    refused: Option<String>,
    is_answered: bool,
}

impl Mutes {
    /// Starts the task that sends the commands. It ends with `control`.
    pub fn start(
        cluster: Cluster,
        clock: Clock,
        underway: &Arc<Underway>,
        changed: Tell,
        log: Log,
    ) -> Self {
        let shared = Arc::new(Shared {
            cluster,
            clock,
            changed,
            log,
            asked: Notify::new(),
            state: Mutex::default(),
        });
        let (sender, ending) = (Arc::clone(&shared), Arc::clone(underway));
        underway.spawn(async move {
            tokio::select! {
                biased;
                () = ending.ended() => {}
                () = sender.send_all() => {}
            }
        });
        Self(shared)
    }

    /// Mutes inputs of a Mixer, or ends their mute. An input is a key of
    /// `status.commands.mute`. It returns at once.
    pub fn press(&self, mixer: &str, inputs: &[String], muted: bool) {
        let until = Instant::now() + LIMIT;
        let mut state = self.0.state();
        for earlier in state.presses.iter_mut().filter(|each| each.mixer == mixer) {
            earlier.commands.retain(|input, _| !inputs.contains(input));
        }
        state.presses.push(Press {
            mixer: mixer.to_owned(),
            muted,
            at: self.0.clock.now(),
            until,
            commands: inputs
                .iter()
                .map(|input| (input.clone(), new_id()))
                .collect(),
            is_sent: false,
            is_answered: false,
            arrived: BTreeSet::new(),
        });
        state.forget_settled();
        drop(state);
        let changed = Arc::clone(&self.0.changed);
        tokio::spawn(async move {
            sleep_until(until).await;
            changed();
        });
        self.0.asked.notify_one();
    }

    /// Returns what the last press wants of an input, and nothing when no press waits for its
    /// result. The next press on it is then the opposite of this, and not of what the mixer
    /// says.
    pub fn wanted(&self, mixer: &str, input: &str) -> Option<bool> {
        let state = self.0.state();
        let mut presses = state.presses.iter();
        presses
            .find(|each| each.mixer == mixer && each.commands.contains_key(input))
            .map(|each| each.muted)
    }

    /// Returns the faults since the last call.
    pub fn take(&self) -> Vec<Fault> {
        std::mem::take(&mut self.0.state().faults)
    }

    /// Finds the results in what the watch shows.
    pub fn look<'a>(&self, mixers: impl IntoIterator<Item = &'a Mixer>) {
        let known: BTreeMap<_, _> = mixers
            .into_iter()
            .map(|mixer| (&*mixer.metadata.name, &mixer.status))
            .collect();
        let none = MixerStatus::default();
        let mut state = self.0.state();
        let State { presses, faults } = &mut *state;
        for press in presses {
            let status = known.get(&*press.mixer).copied().unwrap_or(&none);
            let mut failed: BTreeMap<String, Vec<String>> = BTreeMap::new();
            let mut causes = BTreeSet::new();
            for (input, id) in std::mem::take(&mut press.commands) {
                match press.outcome(status, &input, &id) {
                    Outcome::Waits => {
                        press.commands.insert(input, id);
                    }
                    Outcome::Done => {}
                    Outcome::Failed { message, cause } => {
                        failed.entry(message).or_default().push(input);
                        causes.insert(cause);
                    }
                }
            }
            // The screen has only what to do. The log has the cause, and never the input,
            // because that would say which key somebody pressed.
            for cause in causes {
                self.0.note(&press.mixer, &cause);
            }
            faults.extend(failed.into_iter().map(|(message, inputs)| Fault {
                mixer: press.mixer.clone(),
                inputs,
                message,
            }));
        }
        state.forget_settled();
    }
}

impl State {
    fn forget_settled(&mut self) {
        self.presses.retain(|press| !press.commands.is_empty());
    }

    /// Notes the answer of the API server for the presses that were sent.
    fn settle(&mut self, mixer: &str, commands: &MixerCommands, sent: &Sent) {
        let is_sent =
            |input: &String, id: &String| commands.mute.get(input).is_some_and(|c| c.id == *id);
        for press in &mut self.presses {
            if press.mixer != mixer || !press.commands.iter().any(|(k, id)| is_sent(k, id)) {
                continue;
            }
            press.is_answered = sent.is_answered;
            let Some(message) = &sent.refused else {
                continue;
            };
            let mut inputs = Vec::new();
            press.commands.retain(|input, id| {
                let refused = is_sent(input, id);
                if refused {
                    inputs.push(input.clone());
                }
                !refused
            });
            self.faults.push(Fault {
                mixer: mixer.to_owned(),
                inputs,
                message: message.clone(),
            });
        }
        self.forget_settled();
    }
}

impl Press {
    /// Returns what became of one command.
    fn outcome(&mut self, status: &MixerStatus, input: &str, id: &str) -> Outcome {
        if let Some(commands) = &status.commands {
            if commands.mute.get(input).is_some_and(|held| held.id == id) {
                self.arrived.insert(input.to_owned());
            } else if self.arrived.contains(input) {
                return Outcome::Done;
            }
        }
        let results = status.results.as_ref();
        let result = results.and_then(|results| results.mute.get(input));
        if let Some(result) = result.filter(|result| result.id == id) {
            if result.result == "Confirmed" {
                return Outcome::Done;
            }
            return Outcome::Failed {
                message: message_of(&result.reason),
                cause: format!("studio-operator says {:?}", result.reason),
            };
        }
        let has_arrived = self.arrived.contains(input);
        let failed = |message: &str, cause: &str| Outcome::Failed {
            message: message.to_owned(),
            cause: cause.to_owned(),
        };
        if Instant::now() < self.until {
            Outcome::Waits
        } else if has_arrived && is_muted(status, input) == self.muted {
            // The result got lost, and the mute didn't.
            Outcome::Done
        } else if !self.is_answered && !has_arrived {
            failed(NO_ANSWER, "the API server didn't answer")
        } else {
            failed(NOT_SURE, "studio-operator didn't answer")
        }
    }
}

/// Returns what the screen says about a reason of `studio-operator`.
fn message_of(reason: &str) -> String {
    match reason {
        "Unreachable" => "The mixer isn't responding".to_owned(),
        "NotConfirmed" => NOT_SURE.to_owned(),
        "UnknownInput" => "The mixer doesn't have that input".to_owned(),
        "Expired" => NO_ANSWER.to_owned(),
        _ => format!("That didn't work: studio-operator says {reason:?}"),
    }
}

/// Whether the mixer says that an input is muted.
fn is_muted(status: &MixerStatus, input: &str) -> bool {
    let muted = if input == AUX_INPUT {
        let aux = status.behringer.as_ref().and_then(|held| held.aux.as_ref());
        aux.and_then(|aux| aux.muted)
    } else {
        let mut inputs = status.inputs.iter();
        let found = inputs.find(|held| held.number.to_string() == input);
        found.and_then(|held| held.muted)
    };
    muted == Some(true)
}

/// Returns a value that no other command has, as 26 letters and digits.
fn new_id() -> String {
    const LETTERS: &[u8; 32] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
    let mut random = [0_u8; 26];
    // It fills up to 256 bytes at once, and fails only on a kernel without the call.
    let filled = rustix::rand::getrandom(&mut random, rustix::rand::GetRandomFlags::empty());
    assert_eq!(filled, Ok(random.len()), "the kernel has no random numbers");
    random
        .iter()
        .map(|byte| char::from(LETTERS[usize::from(byte % 32)]))
        .collect()
}

impl Shared {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn note(&self, mixer: &str, what: &str) {
        (self.log)(format!("muting at the Mixer {mixer}: {what}"));
    }

    async fn send_all(&self) {
        loop {
            self.asked.notified().await;
            while let Some((mixer, commands, until)) = self.next() {
                let sent = self.send(&mixer, &commands, until).await;
                self.state().settle(&mixer, &commands, &sent);
                (self.changed)();
            }
        }
    }

    /// Returns every press on one Mixer that waits, and when their request has to be over. A
    /// press that is too old is never sent.
    fn next(&self) -> Option<(String, MixerCommands, Instant)> {
        let now = Instant::now();
        let mut state = self.state();
        let waits = |press: &&mut Press| !press.is_sent && now < press.until;
        let mut waiting = state.presses.iter_mut().filter(waits).peekable();
        let mixer = waiting.peek()?.mixer.clone();
        let (mut commands, mut until) = (MixerCommands::default(), now);
        for press in waiting.filter(|press| press.mixer == mixer) {
            (press.is_sent, until) = (true, press.until);
            for (input, id) in &press.commands {
                let command = MuteCommand {
                    id: id.clone(),
                    at: press.at.into(),
                    muted: press.muted,
                    ..MuteCommand::default()
                };
                commands.mute.insert(input.clone(), command);
            }
        }
        Some((mixer, commands, until))
    }

    async fn send(&self, mixer: &str, commands: &MixerCommands, until: Instant) -> Sent {
        let patch = json!({"status": {"commands": commands}});
        let cluster = self.cluster.until(until);
        let answer = cluster.patch_status::<Mixer>("", mixer, &patch, KEYS).await;
        let refused = |message: String| Sent {
            refused: Some(message),
            is_answered: true,
        };
        match answer {
            Ok(written) if written.status.commands.is_none() => {
                // The API server drops a field that the CRD doesn't have.
                self.note(
                    mixer,
                    "its CRD has no status.commands. Apply the manifests of studio-operator again",
                );
                refused("Update studio-operator to mute from here".to_owned())
            }
            Ok(_) => Sent {
                refused: None,
                is_answered: true,
            },
            Err(failure) if failure.not_found() => {
                self.note(mixer, "the cluster has no such Mixer");
                refused(format!("There's no Mixer named {mixer}"))
            }
            Err(failure) => {
                // The API server's message can have the input in it.
                let status = failure.status();
                let is_refused = failure.refused();
                self.note(
                    mixer,
                    &match status {
                        0 => failure.to_string(),
                        _ if is_refused => format!("the API server refused it with {status}"),
                        _ => format!("the API server answered with {status}"),
                    },
                );
                Sent {
                    refused: is_refused.then(|| complain(&failure)),
                    is_answered: is_refused,
                }
            }
        }
    }
}
