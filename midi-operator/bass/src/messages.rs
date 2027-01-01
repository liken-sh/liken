/// Finds the notes and the controllers in the bytes of a keyboard or of the drums.
#[derive(Default)]
pub struct Messages {
    message: [u8; 2],
    length: usize,
}

impl Messages {
    /// Takes one byte, and returns the message of three bytes that it completes. Programs,
    /// pressure, and SysEx are none, and neither is a tick or a Start.
    pub fn receive(&mut self, byte: u8) -> Option<[u8; 3]> {
        match byte {
            0xF8..=0xFF => None, // A timing message can come inside of another one.
            0x80..=0xF7 => {
                (self.message[0], self.length) = (byte, 1);
                None
            }
            _ if self.length == 0 || self.message[0] >= 0xF0 => None,
            _ if self.length == 1 => {
                // A program and a pressure have one data byte.
                if !matches!(self.message[0] & 0xF0, 0xC0 | 0xD0) {
                    (self.message[1], self.length) = (byte, 2);
                }
                None
            }
            _ => {
                self.length = 1; // A status byte that repeats is left out.
                let [status, key] = self.message;
                Some([status, key, byte])
            }
        }
    }
}
