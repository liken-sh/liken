//! What becomes of each event of a controller. An event and the time go in, and the key
//! to publish comes out. Nothing here reads a device, a clock, or the bus.

use std::collections::BTreeMap;
use std::time::{Duration, Instant};

use evdev::{Kind, Record};
use serde::Serialize;

use super::names;
use super::table::{NONE, Row, Table};

const RELEASED: i32 = 0;
const PRESSED: i32 = 1;
const REPEATED: i32 = 2;

/// The longest that one repeat goes on. A controller that falls asleep while somebody
/// holds a control sends no release, and the repeat would go on until the film ends.
const LONGEST_HOLD: Duration = Duration::from_secs(30);

/// The message of the topic `events`. The value is the one of the kernel: 1 for a press,
/// 0 for the release, and 2 for a repeat.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct Key {
    pub key: String,
    pub value: i32,
}

#[derive(Debug, PartialEq, Eq)]
pub enum Outcome {
    /// A release or a repeat of a control that publishes nothing.
    Ignored,
    /// A press that publishes nothing: what somebody pressed, and the reason.
    Nothing { press: String, why: &'static str },
    /// A key to publish. Only a press says what somebody pressed, so one press has one
    /// line in the log.
    Publish { key: Key, press: Option<String> },
}

const MAPPED_TO_NONE: &str = "because the key table maps it to none";
const NO_ROW: &str = "because the key table has no row for it";
const NO_NAME: &str =
    "because the kernel gives the code no name and the key table has no row for it";

/// A button or an axis, by its type and its code, because the two can have the same code.
type Control = (u16, u16);

struct Repeat {
    key: String,
    next: Instant,
    every: Duration,
    end: Instant,
}

pub struct Keys {
    table: Table,
    /// The key that each hat axis pressed last. The release of a hat says no direction.
    held: BTreeMap<u16, String>,
    repeats: BTreeMap<Control, Repeat>,
}

impl Keys {
    pub fn new(table: Table) -> Self {
        Self {
            table,
            held: BTreeMap::new(),
            repeats: BTreeMap::new(),
        }
    }

    /// Takes a new table, and returns whether it is another one. A control that somebody
    /// holds keeps its repeat.
    pub fn replace(&mut self, table: Table) -> bool {
        let is_new = self.table != table;
        self.table = table;
        is_new
    }

    /// Takes an event that a `Keymap` can bind.
    pub fn take(&mut self, event: &Record, now: Instant) -> Outcome {
        if event.kind == Kind::Axes.number() {
            self.axis(event, now)
        } else {
            self.button(event, now)
        }
    }

    /// A code with no row publishes the kernel's name for it.
    fn button(&mut self, event: &Record, now: Instant) -> Outcome {
        let name = names::key(event.code);
        let press = || format!("{} pressed", names::with_number(name, event.code));
        let row = self.table.row(event).cloned();
        let key = row.as_ref().map(|row| row.key.as_str()).or(name);
        let Some(key) = key.filter(|key| !key.is_empty() && *key != NONE) else {
            if event.value != PRESSED {
                return Outcome::Ignored;
            }
            let why = if row.is_some() {
                MAPPED_TO_NONE
            } else {
                NO_NAME
            };
            return Outcome::Nothing {
                press: press(),
                why,
            };
        };
        let key = key.to_string();
        let control = (event.kind, event.code);
        match event.value {
            RELEASED => {
                self.repeats.remove(&control);
            }
            PRESSED => self.repeat(control, row.as_ref(), now),
            // The kernel repeats the keys of a keyboard itself.
            _ => {}
        }
        Outcome::Publish {
            press: (event.value == PRESSED).then(press),
            key: Key {
                key,
                value: event.value,
            },
        }
    }

    /// The value of a hat is its direction, and 0 is its return to the middle.
    fn axis(&mut self, event: &Record, now: Instant) -> Outcome {
        let control = (event.kind, event.code);
        if event.value == RELEASED {
            let held = self.held.remove(&event.code).unwrap_or_default();
            if held.is_empty() {
                return Outcome::Ignored;
            }
            self.repeats.remove(&control);
            return Outcome::Publish {
                press: None,
                key: Key {
                    key: held,
                    value: RELEASED,
                },
            };
        }
        let name = names::with_number(names::hat(event.code), event.code);
        let press = format!("{name} {} pressed", event.value);
        let Some(row) = self.table.row(event).cloned() else {
            return Outcome::Nothing { press, why: NO_ROW };
        };
        if row.key == NONE {
            let why = MAPPED_TO_NONE;
            return Outcome::Nothing { press, why };
        }
        // Both directions are one control, so another direction with no release between
        // them takes the place of the first.
        self.held.insert(event.code, row.key.clone());
        self.repeat(control, Some(&row), now);
        Outcome::Publish {
            press: Some(press),
            key: Key {
                key: row.key,
                value: PRESSED,
            },
        }
    }

    /// Starts the repeat of a control, in the place of one that runs.
    fn repeat(&mut self, control: Control, row: Option<&Row>, now: Instant) {
        let Some((delay, every)) = row.and_then(Row::repeat) else {
            return;
        };
        let repeat = Repeat {
            key: row.map(|row| row.key.clone()).unwrap_or_default(),
            next: now + delay + every,
            every,
            end: now + delay + LONGEST_HOLD,
        };
        if repeat.next < repeat.end {
            self.repeats.insert(control, repeat);
        } else {
            self.repeats.remove(&control);
        }
    }

    /// When the next repeat is due.
    pub fn next_repeat(&self) -> Option<Instant> {
        self.repeats.values().map(|repeat| repeat.next).min()
    }

    /// The repeats that are due. A program that comes late sends one of each, and not all
    /// that it missed.
    pub fn due(&mut self, now: Instant) -> Vec<Key> {
        let mut due = Vec::new();
        for repeat in self.repeats.values_mut().filter(|each| each.next <= now) {
            due.push(Key {
                key: repeat.key.clone(),
                value: REPEATED,
            });
            while repeat.next <= now {
                repeat.next += repeat.every;
            }
        }
        self.repeats.retain(|_, repeat| repeat.next < repeat.end);
        due
    }

    /// Forgets what somebody holds. A device that goes away sends no release.
    pub fn let_go(&mut self) {
        self.held.clear();
        self.repeats.clear();
    }
}
