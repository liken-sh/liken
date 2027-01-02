//! The rules for a lost registration, on a bus that follows a script.
//! `testdata/registration.json` has what happens on the bus, and when the program connects,
//! reads, and calls the registration lost.

use std::collections::VecDeque;
use std::time::Duration;

use audio_daemons::registration::{Found, Registration, Step};
use serde::Deserialize;

#[derive(Deserialize)]
struct Case {
    name: String,
    registered: bool,
    until_ms: u64,
    events: Option<Vec<Happened>>,
    #[serde(default)]
    during_reads: Vec<bool>,
    outcome: Vec<Did>,
}

#[derive(Deserialize)]
struct Happened {
    at_ms: u64,
    #[serde(rename = "do")]
    what: String,
}

#[derive(Debug, Deserialize, PartialEq)]
struct Did {
    at_ms: u64,
    did: String,
}

/// A bus with one bluetoothd, and the watch that reads it.
struct Bus {
    registration: Registration,
    found: Found,
    connected: bool,
    refuses: bool,
    hangs: String,
    /// What the registration becomes while bluetoothd answers each of the next reads.
    during_reads: VecDeque<bool>,
    did: Vec<Did>,
}

impl Bus {
    fn step(&mut self, now: Duration, step: Option<Step>) {
        let mut next = step;
        while let Some(step) = next.take() {
            match step {
                Step::Connect => {
                    self.note(now, "dial");
                    self.connected = !self.refuses;
                    if self.refuses {
                        self.registration.failed(now);
                    } else if self.hangs != "Hello" && self.hangs != "AddMatch" {
                        next = Some(self.registration.subscribed(now));
                    }
                }
                Step::Read if self.hangs == "GetManagedObjects" => {}
                Step::Read => {
                    self.note(now, "read");
                    let found = self.found;
                    if let Some(registered) = self.during_reads.pop_front() {
                        self.found = Found {
                            adapters: 1,
                            registered,
                        };
                        assert_eq!(
                            self.registration.changed(now),
                            None,
                            "a second read at the same time"
                        );
                    }
                    next = self.registration.found(now, found);
                }
                Step::GiveUp => {
                    self.connected = false;
                    self.registration.failed(now);
                }
                Step::Lost => self.note(now, "lost"),
            }
        }
    }

    fn note(&mut self, now: Duration, did: &str) {
        self.did.push(Did {
            at_ms: now.as_millis() as u64,
            did: did.into(),
        });
    }

    fn is_lost(&self) -> bool {
        self.did.last().is_some_and(|last| last.did == "lost")
    }

    fn run_until(&mut self, until: Duration) {
        while !self.is_lost() && self.registration.deadline() <= until {
            let now = self.registration.deadline();
            let step = self.registration.due(now);
            self.step(now, step);
        }
    }

    fn happens(&mut self, now: Duration, what: &str) {
        let (what, detail) = what.split_once(' ').unwrap_or((what, ""));
        match what {
            "register" => {
                self.found = Found {
                    adapters: 1,
                    registered: true,
                }
            }
            "unregister" => {
                self.found = Found {
                    adapters: 1,
                    registered: false,
                }
            }
            "remove-adapter" => {
                self.found = Found {
                    adapters: 0,
                    registered: false,
                }
            }
            "changed" => {
                let step = self.registration.changed(now);
                self.step(now, step);
            }
            "close" | "owner-changed" => {
                self.connected = false;
                self.registration.failed(now);
            }
            "hang" => self.hangs = detail.into(),
            "answer" => self.hangs.clear(),
            "refuse" => self.refuses = true,
            "accept" => self.refuses = false,
            "during-reads" => {
                self.during_reads = detail.split(' ').map(|word| word == "register").collect()
            }
            _ => panic!("unknown event {what}"),
        }
    }
}

#[test]
fn the_watch_does_what_the_go_program_did() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../testdata/registration.json")).unwrap();
    assert!(cases.len() >= 19);
    for case in cases {
        let mut bus = Bus {
            registration: Registration::new(),
            found: Found {
                adapters: 1,
                registered: case.registered,
            },
            connected: false,
            refuses: false,
            hangs: String::new(),
            during_reads: case.during_reads.into(),
            did: Vec::new(),
        };
        for event in case.events.unwrap_or_default() {
            let now = Duration::from_millis(event.at_ms);
            bus.run_until(now);
            if bus.is_lost() {
                break;
            }
            bus.happens(now, &event.what);
        }
        bus.run_until(Duration::from_millis(case.until_ms));
        assert_eq!(bus.did, case.outcome, "{}", case.name);
    }
}
