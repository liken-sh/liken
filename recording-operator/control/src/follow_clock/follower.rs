//! What `follow-clock` knows, and what it does with it.
//!
//! A `startAt` starts the clock once: when it is new and close to the present. The time says
//! whether it is new to a pod that has just started, so a clock never starts because a
//! machine did. What the conductor says about its last start counts too, because it goes on
//! when this container starts again. After both are gone, `status.lastStart` has the start
//! that the pod before this one took.

use super::command::{Command, NO_LOOP, loop_command};
use super::line_of;
use super::start::{Refusal, judge, quoted};
use super::state::{CONNECTING, ConductorState, MOST_CHANGES_TOLD, STARTING, STOPPED, STOPPING};
use crate::decoding;
use recording::{Clock, LastStart, Listen, Recorder, Tempo, USUAL_TEMPO};
use serde::Deserialize;

const CONDUCTOR_RESTARTED: &str = "The conductor started again while the clock ran, and the clock doesn't go on by itself. Start it again with a new startAt";

/// The state of `follow-clock`, without any connection. Each method gets what somebody
/// said, and [`Follower::commands`] has the lines for the conductor then.
#[derive(Default)]
pub struct Follower {
    /// The API server answered. `wanted` is empty when the Recorder or its `spec.clock`
    /// doesn't exist.
    is_read: bool,
    wanted: Option<Clock>,
    /// What the operator wrote about the last start, also of an earlier pod. An older
    /// operator writes none.
    last_start: LastStart,

    /// The newest line of this connection, and of all connections.
    said: Option<ConductorState>,
    last: ConductorState,

    /// The last `startAt` that this program acted on or refused, and the tempo that it sent
    /// last.
    taken: String,
    asked: Tempo,
    /// The loop command that this connection had last. It is empty while nobody knows which
    /// loop the conductor has. `unreadable` is why the last one had no chords.
    loop_line: String,
    unreadable: String,
    /// The `enter` that this connection had last, or nothing.
    entered: Option<Command>,
    /// The start of `taken` waits for the end of the bar in which the clock stops.
    is_waiting: bool,
    /// The conductor named `taken`.
    is_heard: bool,
    /// Why the clock doesn't run with `taken`. The conductor doesn't know that.
    refusal: Option<Refusal>,

    commands: Vec<String>,
    log: Vec<String>,
}

impl Follower {
    /// Takes a version of the Recorder, or nothing when there is none.
    pub fn hear_recorder(&mut self, recorder: Option<&Recorder>, now: jiff::Timestamp) {
        self.is_read = true;
        self.wanted = recorder.and_then(|recorder| recorder.spec.sends_clock().cloned());
        self.last_start = recorder
            .and_then(|recorder| recorder.status.last_start.clone())
            .unwrap_or_default();
        self.step(now);
    }

    /// Takes a line of the conductor. After an error, the connection has to end.
    pub fn hear_conductor(&mut self, line: &[u8], now: jiff::Timestamp) -> Result<(), String> {
        #[derive(Deserialize, Default)]
        #[serde(default)]
        struct Answer {
            refused: String,
            #[serde(rename = "do")]
            act: String,
        }
        let because = |error| format!("decoding a line of the conductor: {error}");
        let answer: Answer = decoding::from_slice(line).map_err(because)?;
        if !answer.refused.is_empty() {
            let why = answer.refused;
            self.say(format!("The conductor refused a command: {why}"));
            // The clock runs without a refused loop. An older conductor doesn't say what it
            // refused.
            if !self.is_heard && ["start", ""].contains(&answer.act.as_str()) {
                let message = format!("The conductor refused the start: {why}");
                self.refuse(Refusal::new("StartRefused", message));
            }
            return Ok(());
        }
        let said: ConductorState = decoding::from_slice(line).map_err(because)?;
        if said.state.is_empty() {
            let line = quoted(&String::from_utf8_lossy(line));
            return Err(format!("the line {line} has no state"));
        }
        if self.said.is_none() {
            self.greet(&said);
        }
        self.is_heard |= !said.run.is_empty() && said.run == self.taken;
        self.last = said.clone();
        self.said = Some(said);
        self.step(now);
        Ok(())
    }

    /// The connection to the conductor ended.
    pub fn lose_conductor(&mut self) {
        self.said = None;
    }

    /// Returns the lines for the conductor since the last call.
    pub fn commands(&mut self) -> Vec<String> {
        std::mem::take(&mut self.commands)
    }

    /// Returns the lines for the log since the last call.
    pub fn log(&mut self) -> Vec<String> {
        std::mem::take(&mut self.log)
    }

    /// Compares the first line of a connection with what this program knows. A conductor that
    /// started again has forgotten the last start, and names none.
    fn greet(&mut self, said: &ConductorState) {
        self.asked = said.tempo;
        self.loop_line = if said.has_loop {
            // The conductor compares the next one with its own.
            String::new()
        } else {
            NO_LOOP.to_string()
        };
        self.entered = None;
        let is_unnamed = said.run.is_empty();
        if self.is_waiting && is_unnamed {
            // The clock that it waited for is gone, and nobody knows for how long. The next
            // step looks at the time once more.
            self.taken.clear();
            self.is_waiting = false;
        } else if self.taken.is_empty() || self.refusal.is_some() || self.is_waiting {
        } else if !self.is_heard && said.run != self.taken {
            // It never got the start. The next step looks at the time once more.
            self.taken.clear();
        } else if !is_unnamed {
        } else if self.last.is_busy() {
            self.refuse(Refusal::new("ConductorRestarted", CONDUCTOR_RESTARTED));
        } else if !self.last.reason.is_empty() {
            let last = &self.last;
            self.refusal = Some(Refusal::new(&last.reason, last.message.as_str()));
        }
    }

    /// Compares what the Recorder says with what the conductor does, and sends what is
    /// missing.
    fn step(&mut self, now: jiff::Timestamp) {
        let Some(said) = self.said.clone().filter(|_| self.is_read) else {
            return;
        };
        // It comes before a start, so the first bar has its chords.
        self.pass_loop();
        let wanted = self.wanted.clone().unwrap_or_default();
        if wanted.start_at.is_empty() {
            self.is_waiting = false;
            let now = wanted.stop_immediately;
            if said.is_busy() && (now || said.state != STOPPING) {
                self.send(&Command {
                    act: "stop",
                    now,
                    ..Command::default()
                });
            }
            return;
        }
        if !self.take_start(&wanted.start_at, &said, now) {
            return;
        }
        let tempo = wanted.tempo.or(USUAL_TEMPO);
        if self.is_waiting {
            if !said.is_busy() {
                self.is_waiting = false;
                self.asked = tempo;
                self.send(&Command {
                    act: "start",
                    run: self.taken.clone(),
                    tempo: Some(tempo),
                    listen: self.listen(&wanted).is_some(),
                    ..Command::default()
                });
            }
        } else if said.goes_on() && tempo != self.asked {
            self.asked = tempo;
            self.send(&Command {
                act: "change",
                tempo: Some(tempo),
                ..Command::default()
            });
        }
        self.pass_enter(&wanted, &said);
    }

    /// What the Recorder says about a count-in without an end, when it's about the start
    /// that this program took.
    fn listen<'a>(&self, wanted: &'a Clock) -> Option<&'a Listen> {
        let listen = wanted.chord_loop.as_ref()?.listen.as_ref()?;
        (listen.start_at == self.taken).then_some(listen)
    }

    /// Says where the bar 1 begins. It comes after the loop, so that bar has its chords.
    fn pass_enter(&mut self, wanted: &Clock, said: &ConductorState) {
        let can_enter = said.listening.is_some() || said.state == STARTING;
        if !can_enter || said.run != self.taken {
            return;
        }
        let Some(beat) = self.listen(wanted).and_then(|listen| listen.enter_at) else {
            return;
        };
        let command = Command {
            act: "enter",
            run: self.taken.clone(),
            beat: Some(beat),
            ..Command::default()
        };
        if self.entered.as_ref() != Some(&command) {
            self.send(&command);
            self.entered = Some(command);
        }
    }

    /// Takes a `startAt` that is new to this program. It returns false when the clock
    /// can't start with it.
    fn take_start(&mut self, start_at: &str, said: &ConductorState, now: jiff::Timestamp) -> bool {
        if self.taken.is_empty() && start_at == said.run {
            // This program started again, and the conductor went on.
            self.taken = start_at.to_string();
            self.is_heard = true;
            self.asked = said.tempo;
        } else if self.taken.is_empty() && start_at == self.last_start.start_at {
            // The program in an earlier pod took it.
            self.taken = start_at.to_string();
            self.is_heard = true;
            if !self.last_start.reason.is_empty() {
                let last = &self.last_start;
                self.refuse(Refusal::new(&last.reason, last.message.as_str()));
            } else if self.last_start.running {
                self.refuse(Refusal::new("ConductorRestarted", CONDUCTOR_RESTARTED));
            }
        } else if start_at != self.taken {
            self.taken = start_at.to_string();
            (self.is_heard, self.is_waiting, self.refusal) = (false, false, None);
            if said.goes_on() {
                self.say(format!(
                    "The clock runs already, so the startAt {start_at} changes nothing"
                ));
                self.is_heard = true;
            } else if let Some(why) = judge(start_at, now) {
                self.refuse(why);
                return false;
            } else {
                self.is_waiting = true;
            }
        }
        true
    }

    /// Sends the loop when the conductor has another one. A loop that nobody can read is
    /// none, because wrong chords are worse.
    fn pass_loop(&mut self) {
        let mut why = String::new();
        let line = match loop_command(self.wanted.as_ref()) {
            Ok(command) => line_of(&command),
            Err(error) => {
                why = format!("The clock runs without a chord loop: {error}");
                NO_LOOP.to_string()
            }
        };
        if !why.is_empty() && why != self.unreadable {
            self.say(why.clone());
        }
        self.unreadable = why;
        if line != self.loop_line {
            self.loop_line.clone_from(&line);
            self.send_line(line);
        }
    }

    fn refuse(&mut self, why: Refusal) {
        self.say(why.message.clone());
        self.refusal = Some(why);
    }

    fn send(&mut self, command: &Command) {
        self.send_line(line_of(command));
    }

    fn send_line(&mut self, line: String) {
        self.say(format!("To the conductor: {line}"));
        self.commands.push(line);
    }

    fn say(&mut self, line: String) {
        self.log.push(line);
    }

    /// Returns the state for the operator. A refused start hides what the conductor says
    /// about an earlier one, but not a clock that runs.
    pub fn state(&self) -> ConductorState {
        let connecting = |message: &str| ConductorState {
            state: CONNECTING.to_string(),
            message: message.to_string(),
            ..ConductorState::default()
        };
        let Some(said) = self.said.as_ref().filter(|_| self.is_read) else {
            return connecting(if self.is_read {
                "The program that sends the clock hasn't answered yet"
            } else {
                "It hasn't read the Recorder yet"
            });
        };
        if let Some(refusal) = self.refusal.as_ref().filter(|_| !said.is_busy()) {
            return ConductorState {
                state: STOPPED.to_string(),
                run: self.taken.clone(),
                reason: refusal.reason.clone(),
                message: refusal.message.clone(),
                ..ConductorState::default()
            };
        }
        let mut state = said.clone();
        let told = state.changes.len().saturating_sub(MOST_CHANGES_TOLD);
        state.changes.drain(..told);
        state
    }

    /// The same as a line of JSON.
    pub fn line(&self) -> String {
        line_of(&self.state())
    }
}
