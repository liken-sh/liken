//! The MIDI device that the clock goes out on.

use std::fs::{File, OpenOptions};
use std::io::{self, Write};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

use crate::conductor::message::STOP;
use crate::midi::device::{drop_output, prepare_output};

/// What the kernel keeps when nobody takes the bytes. In a meter of two beats or more,
/// that's about four quarter notes or more with a chord loop, and about eight without
/// one. More would only be old by the time that somebody gets it.
pub const BUFFER_BYTES: usize = 256;

/// Where the messages go.
pub trait Cable: Send {
    /// Sends the whole message, and never waits.
    fn send(&mut self, message: &[u8]) -> io::Result<()>;

    /// Sends Stop, also when there is no room for it. A device that is gone
    /// gets none.
    fn stop(&mut self);
}

pub struct Device(File);

impl Device {
    pub fn open(path: &Path) -> io::Result<Self> {
        let file = OpenOptions::new()
            .write(true)
            .custom_flags(libc::O_NONBLOCK | libc::O_CLOEXEC)
            .open(path)?;
        prepare_output(&file, BUFFER_BYTES);
        Ok(Self(file))
    }
}

impl Cable for Device {
    fn send(&mut self, message: &[u8]) -> io::Result<()> {
        self.0.write_all(message)
    }

    fn stop(&mut self) {
        if let Err(error) = self.0.write_all(&[STOP])
            && error.kind() == io::ErrorKind::WouldBlock
        {
            drop_output(&self.0);
            let _ = self.0.write_all(&[STOP]);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::midi::device::tests::Cable as Fifo;
    use std::io::Read;

    #[test]
    fn messages_go_out_whole_until_nobody_takes_them() {
        let directory = tempfile::tempdir().unwrap();
        let mut fifo = Fifo::new(directory.path(), "clock");
        let mut device = Device::open(&fifo.path).unwrap();
        device.send(&[0xF8, 0xFA]).unwrap();
        device.stop();
        let mut heard = [0; 3];
        let reader = fifo.player.as_mut().unwrap();
        reader.read_exact(&mut heard).unwrap();
        assert_eq!(heard, [0xF8, 0xFA, STOP]);
        let refused = (0..100_000).find_map(|_| device.send(&[0xF8; 64]).err());
        assert_eq!(refused.unwrap().kind(), io::ErrorKind::WouldBlock);
        device.stop();
    }

    #[test]
    fn a_device_that_is_not_there_does_not_open() {
        let directory = tempfile::tempdir().unwrap();
        let missing = Device::open(&directory.path().join("midiC9D0"));
        assert_eq!(missing.err().unwrap().kind(), io::ErrorKind::NotFound);
    }
}
