//! The presses among the events of a keyboard.

use std::io;
use std::task::{Context, Poll, ready};

use evdev::{Kind, Record};

use super::Node;
use crate::keys::{BACKSPACE, KeyPress, LEFT_SHIFT, REPEATING, RIGHT_SHIFT};

const KEY_EVENT: u16 = Kind::Keys.number();
const RELEASED: i32 = 0;
const PRESSED: i32 = 1;
/// The kernel repeats a key while somebody holds it.
const REPEATED: i32 = 2;

/// The kernel sends this code with the type 0 when a program read too slowly and some events
/// are lost.
const DROPPED: u16 = 3;

/// The two shift keys. Each node has its own, because two keyboards can be plugged in.
#[derive(Default)]
struct Shift {
    left: bool,
    right: bool,
}

impl Shift {
    /// Takes a record, and returns the key that somebody pressed. The shift keys are never
    /// sent alone.
    fn press(&mut self, record: Record) -> Option<KeyPress> {
        let Record { kind, code, value } = record;
        match (kind, code, value) {
            // The release of a shift key can be one of the lost events.
            (0, DROPPED, _) => *self = Self::default(),
            (KEY_EVENT, LEFT_SHIFT, _) => self.left = value != RELEASED,
            (KEY_EVENT, RIGHT_SHIFT, _) => self.right = value != RELEASED,
            (KEY_EVENT, _, PRESSED | REPEATED) => {
                let repeat = value == REPEATED;
                let goes_on = REPEATING.contains(&code) || code == BACKSPACE;
                return (!repeat || goes_on).then(|| KeyPress {
                    code,
                    shift: self.left || self.right,
                    repeat,
                    ..KeyPress::default()
                });
            }
            _ => {}
        }
        None
    }
}

/// Reads the records of a node.
pub(super) struct Records {
    records: evdev::Records<Box<dyn Node>>,
    shift: Shift,
}

impl Records {
    pub fn of(node: Box<dyn Node>) -> Self {
        Self {
            records: evdev::Records::of(node),
            shift: Shift::default(),
        }
    }

    pub fn allow(&self, codes: &[u16]) -> io::Result<()> {
        self.records.node().allow(codes)
    }

    /// Returns the next key that somebody presses.
    pub fn poll_press(&mut self, context: &mut Context<'_>) -> Poll<io::Result<KeyPress>> {
        loop {
            let record = ready!(self.records.poll_next(context))?;
            if let Some(key) = self.shift.press(record) {
                return Poll::Ready(Ok(key));
            }
        }
    }
}
