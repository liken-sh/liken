//! What instruments send, read from the kernel's raw MIDI devices.
//!
//! A [`device`] gives bytes with the time at which the kernel got them. A
//! [`parser`] makes messages of them. [`ports`] does both for several
//! devices, and opens one again that went away. [`smf`] writes a standard
//! MIDI file.

pub mod device;
pub mod parser;
pub mod ports;
pub mod smf;

/// The controllers that keep something sounding or changed while a foot is
/// on a pedal: the damper, sostenuto, the soft pedal, and hold 2.
pub const PEDALS: [u8; 4] = [64, 66, 67, 69];

/// What one message does to the notes of a channel.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Action {
    NoteOn {
        note: u8,
        velocity: u8,
    },
    NoteOff {
        note: u8,
    },
    Controller {
        number: u8,
        value: u8,
    },
    Program(u8),
    /// From -8192 to 8191.
    Bend(i16),
    /// Aftertouch, which changes no note.
    Pressure,
}

impl Action {
    /// Whether it changes nothing on a channel that had no message before.
    pub fn releases_only(self) -> bool {
        match self {
            Self::NoteOff { .. } => true,
            Self::Controller { number, value } => {
                self.ends_notes() || PEDALS.contains(&number) && value == 0
            }
            _ => false,
        }
    }

    /// Whether this is a channel mode message that releases every key: all
    /// sound off, all notes off, and the four after it, which imply it.
    pub fn ends_notes(self) -> bool {
        matches!(
            self,
            Self::Controller {
                number: 120 | 123..=127,
                ..
            }
        )
    }
}

/// Reads a channel message. The channel counts from 1. Returns `None` for
/// a message that belongs to no channel.
pub fn action(message: &[u8]) -> Option<(u8, Action)> {
    let status = *message.first()?;
    if !(0x80..0xF0).contains(&status) {
        return None;
    }
    let first = *message.get(1)?;
    let second = message.get(2).copied();
    let action = match status & 0xF0 {
        0x80 => Action::NoteOff { note: first },
        // Many keyboards send this instead of a note off, because running
        // status then saves a byte.
        0x90 if second? == 0 => Action::NoteOff { note: first },
        0x90 => Action::NoteOn {
            note: first,
            velocity: second?,
        },
        0xB0 => Action::Controller {
            number: first,
            value: second?,
        },
        0xC0 => Action::Program(first),
        0xE0 => Action::Bend((i16::from(second?) << 7 | i16::from(first)) - 8192),
        _ => Action::Pressure,
    };
    Some(((status & 0x0F) + 1, action))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_channel_message_has_its_channel_and_what_it_does() {
        let on = |note, velocity| Action::NoteOn { note, velocity };
        for (message, want) in [
            (&[0x90, 60, 100][..], Some((1, on(60, 100)))),
            (&[0x9F, 60, 0], Some((16, Action::NoteOff { note: 60 }))),
            (&[0x81, 60, 64], Some((2, Action::NoteOff { note: 60 }))),
            (
                &[0xB0, 64, 127],
                Some((
                    1,
                    Action::Controller {
                        number: 64,
                        value: 127,
                    },
                )),
            ),
            (&[0xC9, 5], Some((10, Action::Program(5)))),
            (&[0xE0, 0, 64], Some((1, Action::Bend(0)))),
            (&[0xE0, 0, 0], Some((1, Action::Bend(-8192)))),
            (&[0xE0, 127, 127], Some((1, Action::Bend(8191)))),
            (&[0xD0, 9], Some((1, Action::Pressure))),
            (&[0xA0, 60, 9], Some((1, Action::Pressure))),
            (&[0xF0, 0x7E, 0xF7], None),
            (&[0x90, 60], None),
            (&[], None),
        ] {
            assert_eq!(action(message), want, "for {message:02x?}");
        }
    }
}
