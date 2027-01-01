use crate::Output;

/// Holds more notes than a beat ever has, so that no write allocates memory while
/// the music plays.
const WRITE_SIZE: usize = 1024;

/// Collects the messages of one moment, and sends them in one write.
pub struct Notes {
    out: Box<dyn Output>,
    channel: u8, // from 0 to 15, as in the messages
    buffer: Vec<u8>,
    pub(crate) error: Option<String>,
}

impl Notes {
    /// The channel counts from 1 to 16.
    pub fn new(out: Box<dyn Output>, channel: u8) -> Self {
        Self {
            out,
            channel: channel - 1,
            buffer: Vec::with_capacity(WRITE_SIZE),
            error: None,
        }
    }

    /// Whether the notes are on a channel from 1 to 16.
    pub(crate) fn is_on(&self, channel: u8) -> bool {
        self.channel + 1 == channel
    }

    /// Starts a note.
    pub fn begin(&mut self, key: u8, velocity: u8) {
        self.buffer.extend([0x90 | self.channel, key, velocity]);
    }

    /// Ends a note.
    pub fn end(&mut self, key: u8) {
        self.buffer.extend([0x80 | self.channel, key, 0]);
    }

    /// Ends every note on the channel, also one whose end the cable lost (All
    /// Notes Off, controller 123).
    pub fn end_all(&mut self) {
        self.buffer.extend([0xB0 | self.channel, 123, 0]);
    }

    /// Writes what was collected. The follower returns the first error.
    pub fn send(&mut self) {
        if self.buffer.is_empty() {
            return;
        }
        if let Err(error) = self.out.write(&self.buffer) {
            self.error
                .get_or_insert(format!("sending notes to the output: {error}"));
        }
        self.buffer.clear();
    }

    /// Gives the writes that are left a limit, because the program has to end.
    pub(crate) fn farewell(&mut self) {
        self.error = None;
        self.out.farewell();
    }
}
