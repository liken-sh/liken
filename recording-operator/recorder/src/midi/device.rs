//! One raw MIDI device, such as `/dev/snd/midiC1D0`, read with the
//! kernel's time for each group of bytes.

use std::fs::{File, OpenOptions};
use std::io::{self, Read};
use std::mem;
use std::os::fd::{AsFd, AsRawFd, BorrowedFd};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

use crate::time::monotonic;

/// The bytes that a frame has room for (`SNDRV_RAWMIDI_FRAMING_DATA_LENGTH`).
const FRAME_DATA_BYTES: usize = 16;

/// The size of `struct snd_rawmidi_framing_tstamp`: the type, the length, 2
/// reserved bytes, the nanoseconds, the seconds, and the data.
const FRAME_BYTES: usize = 32;

/// The most that the kernel lets a device keep for its reader. A MIDI cable
/// needs half a minute to fill it with short messages, so a disk that stalls
/// the reader for some seconds loses no note.
const KERNEL_BUFFER_BYTES: usize = 1024 * 1024;

/// How much one read takes. It's the whole buffer of the kernel, so a loss
/// is always after the last byte of a read.
const READ_BYTES: usize = KERNEL_BUFFER_BYTES;

/// `struct snd_rawmidi_params`. The bit field `no_active_sensing` is the
/// lowest bit of its integer.
#[repr(C)]
#[derive(Default)]
struct Params {
    stream: libc::c_int,
    buffer_size: usize,
    avail_min: usize,
    no_active_sensing: libc::c_uint,
    mode: libc::c_uint,
    reserved: [u8; 12],
}

/// `struct snd_rawmidi_status`, with a 64-bit time.
#[repr(C)]
#[derive(Default)]
struct Status {
    stream: libc::c_int,
    padding: u32,
    seconds: i64,
    nanoseconds: i64,
    available: usize,
    /// The bytes that didn't fit since the last time that somebody asked.
    overruns: usize,
    reserved: [u8; 16],
}

const INPUT: libc::c_int = 1;
const OUTPUT: libc::c_int = 0;

/// `SNDRV_RAWMIDI_MODE_FRAMING_TSTAMP` with
/// `SNDRV_RAWMIDI_MODE_CLOCK_MONOTONIC`.
const FRAMES_WITH_MONOTONIC_TIME: libc::c_uint = 1 | 2 << 3;

/// The version of the raw MIDI protocol whose `mode` this program sets. The
/// kernel ignores the field unless the program says that it knows it.
const PROTOCOL: libc::c_int = 2 << 16 | 4;

/// `_IOW('W', 0x02, int)`
const USER_PROTOCOL: libc::Ioctl = request(1, 0x02, mem::size_of::<libc::c_int>());
/// `_IOWR('W', 0x10, struct snd_rawmidi_params)`
const PARAMS: libc::Ioctl = request(3, 0x10, mem::size_of::<Params>());
/// `_IOWR('W', 0x20, struct snd_rawmidi_status)`
const STATUS: libc::Ioctl = request(3, 0x20, mem::size_of::<Status>());
/// `_IOW('W', 0x30, int)`
const DROP: libc::Ioctl = request(1, 0x30, mem::size_of::<libc::c_int>());

/// The number of an ioctl of the raw MIDI interface, as `_IOC` makes it.
const fn request(direction: u32, number: u32, bytes: usize) -> libc::Ioctl {
    (direction << 30 | (bytes as u32) << 16 | (b'W' as u32) << 8 | number) as libc::Ioctl
}

/// Who gives each byte its time.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Stamp {
    /// The kernel, when the byte arrives.
    Kernel,
    /// This program, when it reads the byte. The time is late by however
    /// long the program was busy.
    Reader,
}

pub struct Device {
    file: File,
    stamp: Stamp,
    buffer: Box<[u8]>,
}

impl Device {
    /// Opens a device, and starts it with a first read. A virtual cable
    /// delivers nothing that was sent before that.
    pub fn open(path: &Path) -> io::Result<Self> {
        Self::open_as(path, |file| match ask_for_frames(file) {
            Ok(()) => Stamp::Kernel,
            Err(_) => Stamp::Reader,
        })
    }

    /// `set_up` prepares the open file and says who stamps the bytes.
    pub fn open_as(path: &Path, set_up: impl FnOnce(&File) -> Stamp) -> io::Result<Self> {
        let file = OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_NONBLOCK | libc::O_CLOEXEC)
            .open(path)?;
        let stamp = set_up(&file);
        Ok(Self {
            file,
            stamp,
            buffer: vec![0; READ_BYTES].into(),
        })
    }

    pub fn stamp(&self) -> Stamp {
        self.stamp
    }

    /// Reads what has arrived. `take` gets each group of bytes with its
    /// time. Returns whether there was anything.
    pub fn read(&mut self, mut take: impl FnMut(u64, &[u8])) -> io::Result<bool> {
        let bytes = match self.file.read(&mut self.buffer) {
            Ok(0) => return Err(io::ErrorKind::UnexpectedEof.into()),
            Ok(bytes) => &self.buffer[..bytes],
            Err(error) if error.kind() == io::ErrorKind::WouldBlock => return Ok(false),
            Err(error) if error.kind() == io::ErrorKind::Interrupted => return Ok(false),
            Err(error) => return Err(error),
        };
        match self.stamp {
            Stamp::Reader => take(monotonic(), bytes),
            // The kernel only returns whole frames.
            Stamp::Kernel => bytes.as_chunks().0.iter().for_each(|frame| {
                if let Some((at, data)) = read_frame(frame) {
                    take(at, data);
                }
            }),
        }
        Ok(true)
    }

    /// The bytes that the kernel dropped since the last call, because its
    /// buffer was full.
    pub fn overruns(&self) -> usize {
        let mut status = Status {
            stream: INPUT,
            ..Status::default()
        };
        // SAFETY: STATUS writes one `struct snd_rawmidi_status` to the
        // pointer, which is valid for the call.
        let result = unsafe { libc::ioctl(self.file.as_raw_fd(), STATUS, &raw mut status) };
        // Without an answer, the parser still finds a message that was cut.
        if result == 0 { status.overruns } else { 0 }
    }
}

impl AsFd for Device {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.file.as_fd()
    }
}

/// Makes the kernel put 32-byte frames with the time in front of the bytes.
/// Linux can do that since 5.14.
fn ask_for_frames(file: &File) -> io::Result<()> {
    let check = |result| match result {
        0 => Ok(()),
        _ => Err(io::Error::last_os_error()),
    };
    let protocol = PROTOCOL;
    let mut params = Params {
        stream: INPUT,
        buffer_size: KERNEL_BUFFER_BYTES,
        avail_min: FRAME_BYTES,
        mode: FRAMES_WITH_MONOTONIC_TIME,
        ..Params::default()
    };
    // SAFETY: the first request reads an int from its pointer, and the
    // second one reads and writes a `struct snd_rawmidi_params`. Both
    // pointers are valid for the call.
    unsafe {
        let file = file.as_raw_fd();
        check(libc::ioctl(file, USER_PROTOCOL, &raw const protocol))?;
        check(libc::ioctl(file, PARAMS, &raw mut params))
    }
}

/// Sets the size of the kernel's buffer for a device that this program writes
/// to. Closing the device then sends no Active Sensing. Linux would send one by
/// default, and an instrument that gets it ends its notes when no other follows.
pub fn prepare_output(file: &File, buffer_size: usize) {
    let mut params = Params {
        stream: OUTPUT,
        buffer_size,
        avail_min: 1,
        no_active_sensing: 1,
        ..Params::default()
    };
    // SAFETY: PARAMS reads and writes a `struct snd_rawmidi_params`, and the
    // pointer is valid for the call. When a kernel refuses it, the device
    // keeps its own settings and works all the same.
    unsafe { libc::ioctl(file.as_raw_fd(), PARAMS, &raw mut params) };
}

/// Forgets what is still in the kernel's buffer of a device.
pub fn drop_output(file: &File) {
    let stream = OUTPUT;
    // SAFETY: DROP reads an int from the pointer, which is valid for the call.
    unsafe { libc::ioctl(file.as_raw_fd(), DROP, &raw const stream) };
}

/// Returns the time of a frame in nanoseconds, and its bytes. Returns `None`
/// for a type of frame that this program doesn't know.
fn read_frame(frame: &[u8; FRAME_BYTES]) -> Option<(u64, &[u8])> {
    let nanoseconds = u32::from_ne_bytes(*frame[4..].first_chunk()?);
    let seconds = u64::from_ne_bytes(*frame[8..].first_chunk()?);
    let data = frame[FRAME_BYTES - FRAME_DATA_BYTES..].get(..usize::from(frame[1]))?;
    (frame[0] == 0).then_some((seconds * 1_000_000_000 + u64::from(nanoseconds), data))
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use rustix::fs::{CWD, FileType, Mode, mknodat};
    use std::io::Write;
    use std::path::PathBuf;

    /// The frames that the kernel makes of bytes that arrive together.
    pub fn frames(at: u64, bytes: &[u8]) -> Vec<u8> {
        bytes
            .chunks(FRAME_DATA_BYTES)
            .flat_map(|chunk| {
                let mut frame = vec![0, chunk.len() as u8, 0, 0];
                frame.extend(((at % 1_000_000_000) as u32).to_ne_bytes());
                frame.extend((at / 1_000_000_000).to_ne_bytes());
                frame.extend(chunk);
                frame.resize(FRAME_BYTES, 0);
                frame
            })
            .collect()
    }

    /// A FIFO in place of a device, and the end that plays.
    pub struct Cable {
        pub path: PathBuf,
        pub player: Option<File>,
    }

    impl Cable {
        pub fn new(directory: &Path, name: &str) -> Self {
            let path = directory.join(name);
            mknodat(CWD, &path, FileType::Fifo, Mode::from_raw_mode(0o600), 0).unwrap();
            let mut cable = Self { path, player: None };
            cable.plug_in();
            cable
        }

        pub fn plug_in(&mut self) {
            // Opening a FIFO for both directions doesn't wait for a reader.
            let mut both = OpenOptions::new();
            self.player = Some(both.read(true).write(true).open(&self.path).unwrap());
        }

        /// Sends bytes that the kernel got at `at`, in nanoseconds.
        pub fn play(&mut self, at: u64, bytes: &[u8]) {
            self.send(&frames(at, bytes));
        }

        pub fn send(&mut self, bytes: &[u8]) {
            self.player.as_mut().unwrap().write_all(bytes).unwrap();
        }
    }

    /// Opens a FIFO as a device that has frames.
    pub fn open_framed(path: &Path) -> io::Result<Device> {
        Device::open_as(path, |_| Stamp::Kernel)
    }

    fn read(device: &mut Device) -> Vec<(u64, Vec<u8>)> {
        let mut all = Vec::new();
        while device
            .read(|at, bytes| all.push((at, bytes.to_vec())))
            .unwrap()
        {}
        all
    }

    /// The answer of a JV-2080 to an identity request, as the kernel framed
    /// it, and a note.
    #[test]
    fn a_frame_has_the_time_and_the_bytes() {
        let directory = tempfile::tempdir().unwrap();
        let mut cable = Cable::new(directory.path(), "midi");
        let mut device = open_framed(&cable.path).unwrap();
        assert_eq!(read(&mut device), []);
        let reply = [
            0xF0, 0x7E, 0x10, 0x06, 0x02, 0x41, 0x6A, 0, 3, 0, 0, 0, 0, 0, 0xF7,
        ];
        cable.play(5_000_000_007, &reply);
        cable.play(5_000_000_008, &[0x90, 0x3C, 0x64]);
        let want = [
            (5_000_000_007, reply.to_vec()),
            (5_000_000_008, vec![0x90, 0x3C, 0x64]),
        ];
        assert_eq!(read(&mut device), want);
        assert_eq!(device.overruns(), 0);
    }

    #[test]
    fn a_frame_of_another_type_or_with_a_wrong_length_is_skipped() {
        let mut frame: [u8; FRAME_BYTES] = frames(1, &[0x90, 0x3C, 0x64]).try_into().unwrap();
        assert_eq!(read_frame(&frame), Some((1, &[0x90, 0x3C, 0x64][..])));
        frame[1] = 17;
        assert_eq!(read_frame(&frame), None);
        frame[..2].copy_from_slice(&[1, 3]);
        assert_eq!(read_frame(&frame), None);
    }

    #[test]
    fn a_device_without_frames_gets_the_time_of_the_read() {
        let directory = tempfile::tempdir().unwrap();
        let mut cable = Cable::new(directory.path(), "midi");
        // A FIFO refuses the request for frames, like an old kernel.
        let mut device = Device::open(&cable.path).unwrap();
        assert_eq!(device.stamp(), Stamp::Reader);
        let before = monotonic();
        cable.send(&[0x90, 0x3C, 0x64]);
        let all = read(&mut device);
        assert_eq!(all[0].1, [0x90, 0x3C, 0x64]);
        assert!((before..=monotonic()).contains(&all[0].0));
    }

    /// `_IOWR('W', 0x10, ...)` with 48 bytes is what the kernel accepted
    /// from a program in Python on 2026-12-25.
    #[test]
    #[cfg(target_pointer_width = "64")]
    fn the_requests_are_those_of_the_kernels_header() {
        assert_eq!(mem::size_of::<Params>(), 48);
        assert_eq!(mem::size_of::<Status>(), 56);
        assert_eq!(FRAMES_WITH_MONOTONIC_TIME, 17);
        assert_eq!(PARAMS as u32, 0xC030_5710);
        assert_eq!(STATUS as u32, 0xC038_5720);
        assert_eq!(USER_PROTOCOL as u32, 0x4004_5702);
    }
}
