use crate::loops::{LOOP_MESSAGE_SIZE, LoopBar};

/// The Bar Marker of a song that stands still.
pub const NOT_RUNNING: i64 = -0x2000;
/// The Bar Marker of a song that runs without numbers.
pub const BAR_UNKNOWN: i64 = 0x1FFF;

/// What the clock says, in the order of its bytes.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Message {
    Tick,
    Start,
    Stop,
    /// The number of the bar that begins at the next tick. The bars of a count-in
    /// end with 0.
    BarMarker(i64),
    /// The beats of a bar and their unit, or 0 and 0 for a bar of several meters.
    Meter(i64, i64),
    Loop(LoopBar),
    /// The number of a pattern, from 1 to 128, as people count.
    Program(usize),
    /// A Control Change.
    Control {
        /// From 1 to 16.
        channel: u8,
        controller: u8,
        value: u8,
    },
}

/// Finds the messages in the bytes of a clock. A timing message can come between
/// the bytes of another one.
#[derive(Default)]
pub struct Reader {
    message: [u8; LOOP_MESSAGE_SIZE],
    length: usize,
}

impl Reader {
    /// Takes one byte, and returns the message that it completes.
    pub fn receive(&mut self, byte: u8) -> Option<Message> {
        match byte {
            0xF8 => return Some(Message::Tick),
            0xFA => return Some(Message::Start),
            0xFC => return Some(Message::Stop),
            0xF9..=0xFF => {}
            // It ends only a SysEx, and cuts any other message short.
            0xF7 if self.message[0] != 0xF0 => self.length = 0,
            0x80..=0xF6 => {
                self.message[0] = byte;
                self.length = 1;
            }
            // A longer message is none of ours.
            _ if self.length == 0 || self.length == self.message.len() => {}
            _ => {
                self.message[self.length] = byte;
                self.length += 1;
                return self.complete();
            }
        }
        None
    }

    fn complete(&mut self) -> Option<Message> {
        let message = &self.message[..self.length];
        if message[0] & 0xF0 == 0xC0 {
            let program = usize::from(message[1]) + 1;
            self.length = 1; // The kernel leaves out a status byte that repeats.
            return Some(Message::Program(program));
        }
        if message[0] & 0xF0 == 0xB0 {
            let &[status, controller, value] = message else {
                return None;
            };
            self.length = 1;
            return Some(Message::Control {
                channel: (status & 0x0F) + 1,
                controller,
                value,
            });
        }
        if message[0] != 0xF0 || message[self.length - 1] != 0xF7 {
            return None;
        }
        self.length = 0;
        if let Some(bar) = LoopBar::read(message) {
            return Some(Message::Loop(bar));
        }
        // Universal Real Time, for any device, with Notation Information.
        if message.len() < 8 || message[1] != 0x7F || message[3] != 0x03 {
            return None;
        }
        match message[4] {
            // The number of a Bar Marker has 14 bits, and can be negative.
            0x01 => {
                let bar = i64::from(message[5]) | i64::from(message[6]) << 7;
                Some(Message::BarMarker(if bar >= 0x2000 {
                    bar - 0x4000
                } else {
                    bar
                }))
            }
            // Time Signature, now or from the next bar on. More than one pair of
            // numbers is a bar of several meters, and no pattern has one.
            0x02 | 0x42 if message.len() == 11 && message[7] <= 6 => {
                Some(Message::Meter(i64::from(message[6]), 1 << message[7]))
            }
            0x02 | 0x42 => Some(Message::Meter(0, 0)),
            _ => None,
        }
    }
}
