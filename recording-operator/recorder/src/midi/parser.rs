//! Makes messages of a stream of MIDI bytes.
//!
//! A cable is a stream without frames. A message can leave out its status
//! byte when it has the same one as the message before it (running status),
//! a realtime byte can come between any two bytes, and a system exclusive
//! message (SysEx) has any length.

/// The longest SysEx that the parser keeps, in bytes. Synthesizers split
/// their dumps into messages of a few hundred bytes. The limit keeps a cable
/// that lost the end of a message from filling the memory.
const MOST_SYSEX_BYTES: usize = 64 * 1024;

const SYSEX: u8 = 0xF0;
const SYSEX_END: u8 = 0xF7;
const CLOCK: u8 = 0xF8;
const ACTIVE_SENSING: u8 = 0xFE;

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Heard<'a> {
    /// A whole message, with its status byte.
    Message(&'a [u8]),
    /// Bytes are missing, or belong to no message. A note off can be one of
    /// them.
    Lost,
}

/// The state between two bytes of one cable.
#[derive(Debug, Default)]
pub struct Parser {
    /// The message so far, with its status byte. Between two messages it's
    /// only the running status, or empty without one.
    message: Vec<u8>,
    /// When the first byte of the message came.
    at: u64,
    /// Whether the message has begun and isn't complete.
    unfinished: bool,
    /// Whether bytes without a status were reported as lost already.
    skipping: bool,
}

impl Parser {
    /// Takes one byte that came at `at`. `heard` gets what it completes,
    /// with the time of the message's first byte.
    pub fn push(&mut self, at: u64, byte: u8, heard: &mut impl FnMut(u64, Heard)) {
        match byte {
            // Both come many times a second, whether somebody plays or not.
            CLOCK | ACTIVE_SENSING => {}
            // MIDI 1.0 doesn't define these two.
            0xF9 | 0xFD => {}
            0xFA..=0xFF => heard(at, Heard::Message(&[byte])),
            SYSEX_END => self.end_sysex(at, heard),
            0x80.. => self.begin(at, byte, heard),
            _ => self.data(at, byte, heard),
        }
    }

    /// Forgets the message so far, because bytes after it are missing.
    pub fn reset(&mut self) {
        *self = Self {
            // The caller knows of the loss already.
            skipping: true,
            ..Self::default()
        };
    }

    fn end_sysex(&mut self, at: u64, heard: &mut impl FnMut(u64, Heard)) {
        if self.unfinished && self.message.first() == Some(&SYSEX) {
            self.message.push(SYSEX_END);
            heard(self.at, Heard::Message(&self.message));
        } else if self.unfinished {
            heard(at, Heard::Lost);
        }
        self.message.clear();
        self.unfinished = false;
    }

    fn begin(&mut self, at: u64, status: u8, heard: &mut impl FnMut(u64, Heard)) {
        if self.unfinished {
            heard(at, Heard::Lost);
        }
        self.message.clear();
        self.message.push(status);
        self.at = at;
        self.unfinished = true;
        self.skipping = false;
        self.finish_if_whole(heard);
    }

    fn data(&mut self, at: u64, byte: u8, heard: &mut impl FnMut(u64, Heard)) {
        if self.message.is_empty() {
            if !self.skipping {
                heard(at, Heard::Lost);
            }
            self.skipping = true;
            return;
        }
        if !self.unfinished {
            self.at = at;
            self.unfinished = true;
        }
        self.message.push(byte);
        if self.message.len() > MOST_SYSEX_BYTES {
            heard(at, Heard::Lost);
            self.reset();
            return;
        }
        self.finish_if_whole(heard);
    }

    fn finish_if_whole(&mut self, heard: &mut impl FnMut(u64, Heard)) {
        let status = self.message[0];
        let length = match status {
            0xC0..=0xDF | 0xF1 | 0xF3 => 2,
            0x80..=0xEF | 0xF2 => 3,
            SYSEX => return,
            // Tune request. MIDI 1.0 doesn't define 0xF4 and 0xF5, and they
            // have no data either.
            _ => 1,
        };
        if self.message.len() < length {
            return;
        }
        if !matches!(status, 0xF4 | 0xF5) {
            heard(self.at, Heard::Message(&self.message));
        }
        // Only a channel message leaves a running status.
        self.message.truncate(usize::from(status < SYSEX));
        self.unfinished = false;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Parses bytes that come one nanosecond apart. A loss has no bytes.
    fn parse(bytes: &[u8]) -> Vec<(u64, Vec<u8>)> {
        let mut parser = Parser::default();
        let mut all = Vec::new();
        for (at, byte) in bytes.iter().enumerate() {
            parser.push(at as u64, *byte, &mut |at, heard| {
                all.push(match heard {
                    Heard::Message(message) => (at, message.to_vec()),
                    Heard::Lost => (at, Vec::new()),
                });
            });
        }
        all
    }

    #[test]
    fn a_stream_becomes_messages_with_the_time_of_their_first_byte() {
        for (name, bytes, want) in [
            (
                "a note",
                &[0x90, 60, 100][..],
                vec![(0, vec![0x90, 60, 100])],
            ),
            (
                "running status",
                &[0x90, 60, 100, 60, 0, 62, 9],
                vec![
                    (0, vec![0x90, 60, 100]),
                    (3, vec![0x90, 60, 0]),
                    (5, vec![0x90, 62, 9]),
                ],
            ),
            (
                "messages of two bytes",
                &[0xC0, 5, 6, 0xD1, 7],
                vec![(0, vec![0xC0, 5]), (2, vec![0xC0, 6]), (3, vec![0xD1, 7])],
            ),
            (
                "a start inside a note",
                &[0x90, 0xFA, 60, 100],
                vec![(1, vec![0xFA]), (0, vec![0x90, 60, 100])],
            ),
            (
                "clock and active sensing",
                &[0xFE, 0x90, 0xF8, 60, 0xFE, 100, 0xF8],
                vec![(1, vec![0x90, 60, 100])],
            ),
            (
                "SysEx with a clock inside, which ends the running status",
                &[0x90, 60, 1, 0xF0, 0x41, 0xF8, 0x10, 0xF7, 60, 0],
                vec![
                    (0, vec![0x90, 60, 1]),
                    (3, vec![0xF0, 0x41, 0x10, 0xF7]),
                    (8, vec![]),
                ],
            ),
            (
                "system common messages",
                &[0xF1, 3, 0xF2, 1, 2, 0xF3, 4, 0xF6, 0xF4, 0xF7],
                vec![
                    (0, vec![0xF1, 3]),
                    (2, vec![0xF2, 1, 2]),
                    (5, vec![0xF3, 4]),
                    (7, vec![0xF6]),
                ],
            ),
            (
                "a lost data byte",
                &[0x90, 60, 0x90, 62, 100],
                vec![(2, vec![]), (2, vec![0x90, 62, 100])],
            ),
            (
                "a lost status byte",
                &[60, 100, 62, 100, 0x80, 60, 0],
                vec![(0, vec![]), (4, vec![0x80, 60, 0])],
            ),
            (
                "SysEx without its end",
                &[0xF0, 1, 2, 0xC0, 3],
                vec![(3, vec![]), (3, vec![0xC0, 3])],
            ),
            (
                "the end of a SysEx in a note",
                &[0x90, 60, 0xF7],
                vec![(2, vec![])],
            ),
        ] {
            assert_eq!(parse(bytes), want, "{name}");
        }
    }

    #[test]
    fn a_sysex_that_never_ends_is_dropped() {
        let mut bytes = vec![1; MOST_SYSEX_BYTES + 100];
        bytes[0] = SYSEX;
        bytes.extend([0x90, 60, 100]);
        let all = parse(&bytes);
        assert_eq!(all.len(), 2);
        assert!(all[0].1.is_empty());
        assert_eq!(all[1].1, [0x90, 60, 100]);
    }

    #[test]
    fn after_a_reset_nothing_is_read_until_a_status_byte() {
        let mut parser = Parser::default();
        let mut all = Vec::new();
        let mut heard = |at: u64, heard: Heard| all.push((at, format!("{heard:?}")));
        for byte in [0x90, 60, 100, 60] {
            parser.push(1, byte, &mut heard);
        }
        parser.reset();
        for byte in [0, 61, 0xC0, 3] {
            parser.push(2, byte, &mut heard);
        }
        assert_eq!(
            all,
            [
                (1, "Message([144, 60, 100])".to_owned()),
                (2, "Message([192, 3])".to_owned())
            ]
        );
    }
}
