//! From the events of a controller to keys on the bus, with the lines that the log has for
//! them.

use std::time::Instant;

use evdev::Record;
use mqtt_client::Refused;

use super::keys::{Key, Keys, Outcome};
use super::nodes::count;
use super::table::Table;
use super::{discovery, names};
use crate::topics;

pub struct Translator<Send, Log> {
    pub topics: topics::Remote,
    discovery: bool,
    keys: Keys,
    send: Send,
    log: Log,
}

impl<Send, Log> Translator<Send, Log>
where
    Send: Fn(&Key) -> Result<(), Refused>,
    Log: Fn(&str),
{
    pub fn new(topics: topics::Remote, discovery: bool, send: Send, log: Log) -> Self {
        Self {
            topics,
            discovery,
            keys: Keys::new(Table::base()),
            send,
            log,
        }
    }

    pub fn log(&self, line: &str) {
        (self.log)(line);
    }

    /// Takes the payload of the topic `keys`. The topic is retained, so each connect brings
    /// the table again, and only another one has a line in the log: it says that somebody
    /// edited a `Keymap`.
    pub fn replace_table(&mut self, payload: &[u8]) {
        let topic = &self.topics.keys;
        let table = match Table::read(payload) {
            Ok(table) => table,
            Err(error) => {
                return self.log(&format!(
                    "remote: key table on {topic} ignored, the last good table stays: {error}"
                ));
            }
        };
        let rows = count(table.len(), "row", "rows");
        if self.keys.replace(table) {
            self.log(&format!("remote: key table on {topic} applied: {rows}"));
        }
    }

    pub fn next_repeat(&self) -> Option<Instant> {
        self.keys.next_repeat()
    }

    /// A device that goes away sends no release.
    pub fn let_go(&mut self) {
        self.keys.let_go();
    }

    pub fn take(&mut self, node: &str, event: &Record, now: Instant) {
        if !names::can_bind(event.kind, event.code) {
            return;
        }
        // Discovery mode publishes the key too, so the controller works while a person maps
        // it.
        if self.discovery {
            for line in discovery::lines(node, event) {
                self.log(&format!("remote: {line}"));
            }
        }
        let line = match self.keys.take(event, now) {
            Outcome::Ignored => return,
            Outcome::Nothing { press, why } => format!("{press}, published nothing, {why}"),
            Outcome::Publish { key, press } => {
                let sent = (self.send)(&key);
                let Some(press) = press else {
                    return;
                };
                match sent {
                    Ok(()) => format!("{press}, published {} to {}", key.key, self.topics.events),
                    Err(error) => format!("{press}, dropped {}: {error}", key.key),
                }
            }
        };
        self.log(&format!("remote: {node}: {line}"));
    }

    pub fn repeat(&mut self, now: Instant) {
        for key in self.keys.due(now) {
            // The log has one line for each press, and not for its repeats.
            let _ = (self.send)(&key);
        }
    }
}
