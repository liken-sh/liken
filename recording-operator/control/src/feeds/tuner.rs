//! The connection to the tuner. A line of its `GET /state` looks like this:
//!
//! ```json
//! {"source":"node-1-usb-mixer","state":"listening","channels":[{"number":4,"name":"trumpet","hertz":462.84}],"plays":true}
//! ```
//!
//! The tuner sends a line every 50 ms while a channel has a pitch, also when it stays the
//! same. It sends one at once for another state, and otherwise each second. A line has no
//! time in it, because the tuner can be on a machine whose clock differs. Each one is about
//! the moment in which it was sent, so everything here counts from its arrival.

use std::collections::BTreeSet;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::Deserialize;

use super::http::Client;
use super::lines::{Following, Hears, LineStream};
use super::{Tell, lock, read};
use crate::now::Clock;
use crate::time::Time;

/// How long the tuner can say nothing.
const SILENCE: Duration = Duration::from_secs(3);

/// The rate of the sound that the tuner looks at, in hertz. No pitch is above it.
const PITCH_RATE: f64 = 8000.0;

const STATES: [&str; 3] = ["starting", "listening", "failed"];

/// A channel of a Source. Its number counts from 1.
#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct Channel {
    pub number: i64,
    pub name: String,
}

/// The sound that a tuner hears. The channels are all of one Source.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Wish {
    pub source: String,
    pub channels: Vec<Channel>,
}

/// One line of the stream.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct State {
    pub source: String,
    pub state: String,
    /// Why the tuner failed.
    pub message: String,
    /// Every channel that the tuner hears.
    pub channels: Vec<Tuning>,
    /// Somebody holds a note now.
    pub plays: bool,
}

/// A channel with its pitch, which is 0 while it has none.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Tuning {
    #[serde(flatten)]
    pub channel: Channel,
    pub hertz: f64,
    /// This is the common pitch of some strings, below all of them, and no note that
    /// somebody plays.
    pub several: bool,
}

/// Reads a line, and refuses one that nobody could draw. The logarithm of a negative pitch
/// isn't a number.
pub fn read_state(line: &[u8]) -> Result<State, String> {
    let state: State = read(line)?;
    if !STATES.contains(&state.state.as_str()) {
        return Err(format!(
            "the tuner has the state {:?}, want {}",
            state.state,
            STATES.join(", ")
        ));
    }
    for each in &state.channels {
        if !(0.0..=PITCH_RATE).contains(&each.hertz) {
            let (name, hertz) = (&each.channel.name, each.hertz);
            return Err(format!(
                "the channel {name} has a pitch of {hertz} Hz, want 0 to {PITCH_RATE}"
            ));
        }
    }
    Ok(state)
}

/// What the tuner said last.
#[derive(Clone, Debug, PartialEq)]
pub struct Tuned {
    pub state: String,
    pub message: String,
    /// The pitch of each channel of the wish in hertz, 0 for one without any, and when they
    /// came.
    pub pitches: Vec<f64>,
    pub at: Time,
    /// The channels whose pitch is the one of a chord.
    pub several: BTreeSet<String>,
    /// When somebody last held a note.
    pub played_at: Time,
    /// When the last line about the wish came.
    pub answered_at: Time,
}

impl Default for Tuned {
    fn default() -> Self {
        Self {
            state: STATES[0].to_owned(),
            message: String::new(),
            pitches: vec![],
            at: Time::NEVER,
            several: BTreeSet::new(),
            played_at: Time::NEVER,
            answered_at: Time::NEVER,
        }
    }
}

impl Tuned {
    /// Returns what is known after a line.
    ///
    /// After an edit of the Studio, the tuner hears the channels of before until its pod is
    /// replaced. Their pitches could be on the wrong rows, so they don't count.
    fn after(&self, line: State, wish: &Wish, now: Time) -> Self {
        let mut next = Self {
            played_at: self.played_at,
            answered_at: self.answered_at,
            ..Self::default()
        };
        let hears = line.channels.iter().map(|each| &each.channel);
        if line.source != wish.source || !hears.eq(&wish.channels) {
            return next;
        }
        (next.at, next.answered_at) = (now, now);
        (next.state, next.message) = (line.state, line.message);
        for each in line.channels {
            next.pitches.push(each.hertz);
            if each.several {
                next.several.insert(each.channel.name);
            }
        }
        if line.plays {
            next.played_at = now;
        }
        next
    }
}

/// Follows the tuner at one address.
pub struct TunerFeed {
    pub address: String,
    pub wish: Wish,
    last: Arc<Mutex<Tuned>>,
    _state: Following,
}

struct Lines {
    wish: Wish,
    clock: Clock,
    last: Arc<Mutex<Tuned>>,
    tell: Tell,
}

impl Hears for Lines {
    /// Keeps a line. The loop needs to know only when something changes.
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let state = read_state(line)?;
        let changed = {
            let mut last = lock(&self.last);
            let next = last.after(state, &self.wish, self.clock.now());
            let changed = (&last.state, &last.message, &last.pitches)
                != (&next.state, &next.message, &next.pitches);
            *last = next;
            changed
        };
        if changed {
            (self.tell)();
        }
        Ok(())
    }

    /// Forgets the pitches.
    fn ended(&mut self) {
        {
            let mut last = lock(&self.last);
            last.state = STATES[0].to_owned();
            last.message.clear();
            last.pitches.clear();
        }
        (self.tell)();
    }
}

impl TunerFeed {
    #[must_use]
    pub fn start(client: Client, address: String, wish: Wish, clock: Clock, tell: Tell) -> Self {
        let last = Arc::new(Mutex::new(Tuned::default()));
        let stream = LineStream {
            program: "tuner",
            client,
            address: address.clone(),
            path: "/state".to_owned(),
            silence: SILENCE,
            paced: true,
        };
        let state = stream.follow(Lines {
            wish: wish.clone(),
            clock,
            last: last.clone(),
            tell,
        });
        Self {
            address,
            wish,
            last,
            _state: state,
        }
    }

    #[must_use]
    pub fn take(&self) -> Tuned {
        lock(&self.last).clone()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The examples are the contract with the tuner (recorder/TUNER.md).
    #[test]
    fn control_reads_the_examples_of_the_tuner() {
        let examples = include_str!("../../../recorder/testdata/tuner-state.jsonl");
        let lines: Vec<_> = examples
            .lines()
            .map(|line| read_state(line.as_bytes()).unwrap())
            .collect();
        let states: Vec<_> = lines.iter().map(|line| &*line.state).collect();
        assert!(STATES.iter().all(|state| states.contains(state)));
        assert!(lines.iter().all(|line| line.source == "node-1-usb-mixer"));
        assert!(lines.iter().any(|line| line.plays));
        assert!(lines.iter().any(|line| !line.message.is_empty()));
        let channels: Vec<_> = lines.iter().flat_map(|line| &line.channels).collect();
        assert!(channels.iter().all(|each| each.channel.number > 0));
        assert!(channels.iter().any(|each| each.hertz > 0.0 && each.several));
    }

    #[test]
    fn a_line_that_nobody_can_draw() {
        for line in [
            "",
            "<!DOCTYPE html>",
            "{}",
            r#"{"state":"ready"}"#,
            r#"{"state":"listening","channels":[{"number":1,"name":"kick","hertz":-5}]}"#,
            r#"{"state":"listening","channels":[{"number":1,"name":"kick","hertz":1e300}]}"#,
        ] {
            assert!(read_state(line.as_bytes()).is_err(), "{line}");
        }
    }
}
