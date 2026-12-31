//! The connection to the conductor, which says what the clock of the room does and each bar
//! as it begins (`recorder/CONDUCTOR.md`).

use std::sync::{Arc, Mutex};
use std::time::Duration;

use super::http::Client;
use super::lines::{Following, Hears, LineStream};
use super::{Tell, lock, read};
use crate::clock::{ClockHearing, ClockLine, Going};
use crate::now::Clock;

/// How long the conductor can say nothing. It repeats its line every 10 seconds.
const SILENCE: Duration = Duration::from_secs(25);

/// Reads a line, which has to say what the clock does.
pub fn read_line(line: &[u8]) -> Result<ClockLine, String> {
    let said: ClockLine = read(line)?;
    if said.state == Going::Unknown {
        let line = String::from_utf8_lossy(line);
        return Err(format!("the line {line:?} has no state"));
    }
    Ok(said)
}

/// Follows the conductor at one address.
pub struct ConductorFeed {
    pub address: String,
    heard: Arc<Mutex<ClockHearing>>,
    _state: Following,
}

struct Lines {
    clock: Clock,
    heard: Arc<Mutex<ClockHearing>>,
    tell: Tell,
}

impl Hears for Lines {
    fn hear(&mut self, line: &[u8]) -> Result<(), String> {
        let said = read_line(line)?;
        lock(&self.heard).hear(said, self.clock.now());
        (self.tell)();
        Ok(())
    }

    fn ended(&mut self) {
        lock(&self.heard).lose(self.clock.now());
        (self.tell)();
    }
}

impl ConductorFeed {
    #[must_use]
    pub fn start(client: Client, address: String, clock: Clock, tell: Tell) -> Self {
        let heard = Arc::new(Mutex::new(ClockHearing::default()));
        let stream = LineStream {
            program: "conductor",
            client,
            address: address.clone(),
            path: "/state".to_owned(),
            silence: SILENCE,
            paced: false,
        };
        let state = stream.follow(Lines {
            clock,
            heard: heard.clone(),
            tell,
        });
        Self {
            address,
            heard,
            _state: state,
        }
    }

    #[must_use]
    pub fn take(&self) -> ClockHearing {
        lock(&self.heard).clone()
    }
}
