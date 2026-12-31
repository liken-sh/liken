//! The records of an input device: the kernel's `struct input_event`, with a time, a type, a
//! code, and a value.

use std::io;
use std::pin::Pin;
use std::task::{Context, Poll, ready};

use tokio::io::{AsyncRead, ReadBuf};

use super::Node;
use crate::keys::{BACKSPACE, KeyPress, LEFT_SHIFT, REPEATING, RIGHT_SHIFT};

const SIZE: usize = 24;

const KEY_EVENT: u16 = 1;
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
    fn press(&mut self, record: &[u8; SIZE]) -> Option<KeyPress> {
        let kind = u16::from_le_bytes([record[16], record[17]]);
        let code = u16::from_le_bytes([record[18], record[19]]);
        let value = i32::from_le_bytes([record[20], record[21], record[22], record[23]]);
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
    node: Box<dyn Node>,
    /// What was read of some records, and how much of it is there and done.
    held: [u8; 32 * SIZE],
    filled: usize,
    done: usize,
    shift: Shift,
}

impl Records {
    pub fn of(node: Box<dyn Node>) -> Self {
        Self {
            node,
            held: [0; 32 * SIZE],
            filled: 0,
            done: 0,
            shift: Shift::default(),
        }
    }

    pub fn allow(&self, codes: &[u16]) -> io::Result<()> {
        self.node.allow(codes)
    }

    /// Returns the next key that somebody presses.
    pub fn poll_press(&mut self, context: &mut Context<'_>) -> Poll<io::Result<KeyPress>> {
        loop {
            while let Some((record, _)) = self.held[self.done..self.filled].split_first_chunk() {
                self.done += SIZE;
                if let Some(key) = self.shift.press(record) {
                    return Poll::Ready(Ok(key));
                }
            }
            self.held.copy_within(self.done..self.filled, 0);
            (self.filled, self.done) = (self.filled - self.done, 0);
            let mut space = ReadBuf::new(&mut self.held[self.filled..]);
            ready!(Pin::new(&mut self.node).poll_read(context, &mut space))?;
            if space.filled().is_empty() {
                return Poll::Ready(Err(io::ErrorKind::UnexpectedEof.into()));
            }
            self.filled += space.filled().len();
        }
    }
}
