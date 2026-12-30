//! Passes the commands of the clients on to the desk.

use std::collections::VecDeque;
use std::sync::{Arc, Mutex, PoisonError};

use crate::conductor::contract::Command;
use crate::player::tape::Bell;

/// A queue whose receiver never waits. A `std::sync::mpsc` can't do that: when
/// the receiver interrupts a `send` in its middle, `try_recv` spins until the
/// `send` ends. With realtime priority on the same CPU, it never lets it end.
#[derive(Clone)]
pub struct Inbox {
    commands: Arc<Mutex<VecDeque<Command>>>,
    bell: Bell,
}

impl Inbox {
    /// `bell` rings after each command.
    pub fn new(bell: Bell) -> Self {
        Self {
            commands: Arc::default(),
            bell,
        }
    }

    pub fn send(&self, command: Command) {
        let mut commands = self.commands.lock().unwrap_or_else(PoisonError::into_inner);
        commands.push_back(command);
        drop(commands);
        self.bell.ring();
    }

    /// The next command. While a client sends one, this returns `None`, and the
    /// bell rings after it.
    pub fn take(&self) -> Option<Command> {
        self.commands.try_lock().ok()?.pop_front()
    }

    #[cfg(test)]
    pub fn while_locked(&self, run: impl FnOnce()) {
        crate::conductor::while_locked(&self.commands, run);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    use std::time::{Duration, Instant};

    #[test]
    fn the_bell_rings_for_a_command_that_the_desk_could_not_take() {
        let bell = Bell::new().unwrap();
        let inbox = Inbox::new(bell.clone());
        inbox.while_locked(|| assert_eq!(inbox.take(), None));
        inbox.send(Command::Stop { now: false });
        inbox.send(Command::Stop { now: true });
        let began = Instant::now();
        bell.wait(Duration::from_secs(60));
        assert!(began.elapsed() < Duration::from_secs(30));
        assert_eq!(inbox.take(), Some(Command::Stop { now: false }));
        assert_eq!(inbox.take(), Some(Command::Stop { now: true }));
        assert_eq!(inbox.take(), None);
    }
}
