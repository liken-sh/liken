//! The role against a Jellyfin in the process of the test.

mod broker;
mod fake;
mod scenarios;
mod server;
mod threads;

use std::sync::{Arc, Mutex};
use std::time::{Duration, UNIX_EPOCH};

use progress::{PlaybackTopics, Topics};
use serde_json::Value;

use super::api::Api;
use super::bus::Bus;
use super::outbound::Outbound;
use super::{Role, date};
use crate::clock::Clock;
use crate::log::{Lines, Log};
use fake::Jellyfin;

const KEY: &str = "the-key";

/// The number that the role puts into the versions that it makes.
const ORIGIN: u128 = 0x1234_5678_9abc_def0_1234_5678_9abc_def0;

/// A message that the role sent.
#[derive(Clone, Debug, PartialEq)]
struct Message {
    topic: String,
    payload: Vec<u8>,
    retained: bool,
}

/// A bus that takes every message, until a test closes it.
#[derive(Default)]
struct Messages {
    sent: Mutex<Vec<Message>>,
    is_full: Mutex<bool>,
}

impl Messages {
    fn take(&self) -> Vec<Message> {
        std::mem::take(&mut self.sent.lock().unwrap())
    }

    fn add(&self, topic: &str, payload: Vec<u8>, retained: bool) -> bool {
        let is_full = *self.is_full.lock().unwrap();
        if !is_full {
            self.sent.lock().unwrap().push(Message {
                topic: topic.to_string(),
                payload,
                retained,
            });
        }
        !is_full
    }
}

impl Bus for Messages {
    fn play(&self, topic: &str, payload: Vec<u8>, _: Duration) -> Result<(), String> {
        self.add(topic, payload, false)
            .then_some(())
            .ok_or_else(|| "the list is full".to_string())
    }

    fn keep(&self, topic: &str, payload: Vec<u8>) -> bool {
        self.add(topic, payload, true)
    }
}

/// One role with everything that it reaches.
struct Rig {
    role: Arc<Role>,
    jellyfin: Arc<Jellyfin>,
    messages: Arc<Messages>,
    clock: Clock,
    log: Log,
    lines: Lines,
}

fn topics() -> Topics {
    Topics::new("liken/library", "house")
}

impl Rig {
    fn new(server: Value) -> Self {
        let jellyfin = Arc::new(Jellyfin::new(server));
        let clock = Clock::by_hand(date::read("2026-09-08T20:04:05Z").unwrap_or(UNIX_EPOCH));
        let (log, lines) = Log::in_memory();
        let messages = Arc::new(Messages::default());
        let out = outbound(&jellyfin, &clock, &log);
        let playback = PlaybackTopics::new("liken/media", "house");
        let role = Arc::new(Role::new(topics(), playback, out, messages.clone()));
        Rig {
            role,
            jellyfin,
            messages,
            clock,
            log,
            lines,
        }
    }

    fn outbound(&self) -> Arc<Outbound> {
        outbound(&self.jellyfin, &self.clock, &self.log)
    }
}

fn outbound(jellyfin: &Arc<Jellyfin>, clock: &Clock, log: &Log) -> Arc<Outbound> {
    let api = Api::new("http://jellyfin.example/", KEY, jellyfin.clone());
    let versions = progress_clock::Clock::with_origin(ORIGIN);
    Arc::new(Outbound::new(api, clock.clone(), log.clone(), versions))
}
