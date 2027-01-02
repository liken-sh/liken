//! An open node under `/dev/input`, and what the kernel says about it.

use std::fs::{File, read_dir};
use std::io::{self, Read};
use std::os::fd::{AsFd, AsRawFd, RawFd};
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::task::{Context, Poll, ready};

use rustix::fs::{Mode, OFlags};
use rustix::io::Errno;
use rustix::ioctl::{Opcode, Setter, Updater, ioctl, opcode};
use tokio::io::unix::AsyncFd;
use tokio::io::{AsyncRead, Interest, ReadBuf};

use crate::codes::{Codes, KEY_BYTES, Kind};

/// Where the kernel puts the nodes.
pub const DIRECTORY: &str = "/dev/input";

/// The longest name that the kernel gives. It cuts a longer one.
type Name = [u8; 128];

/// The kernel's `struct input_mask`.
#[repr(C)]
struct InputMask {
    kind: u32,
    size: u32,
    codes: u64,
}

/// `EVIOCGNAME(128)`, which asks for the name of a device.
const NAME: Opcode = opcode::read::<Name>(b'E', 0x06);

/// `EVIOCGBIT(kind, size)`, which asks for the codes of a device. The size is a part of the
/// number, and the kernel writes as many bytes.
const KEYS: Opcode = opcode::read::<[u8; KEY_BYTES]>(b'E', 0x20 + Kind::Keys as u8);
const AXES: Opcode = opcode::read::<[u8; 8]>(b'E', 0x20 + Kind::Axes as u8);
const TYPES: Opcode = opcode::read::<[u8; 8]>(b'E', 0x20 + Kind::Types as u8);

/// `EVIOCSMASK`, which says what the kernel sends.
const MASK: Opcode = opcode::write::<InputMask>(b'E', 0x93);

/// The nodes of a directory in the order of their names. There are none when nobody can read it.
#[must_use]
pub fn paths(directory: &Path) -> Vec<PathBuf> {
    let entries = read_dir(directory).into_iter().flatten().flatten();
    let is_event = |name: &std::ffi::OsString| name.as_encoded_bytes().starts_with(b"event");
    let names = entries.map(|entry| entry.file_name()).filter(is_event);
    let mut paths: Vec<_> = names.map(|name| directory.join(name)).collect();
    paths.sort();
    paths
}

/// An open node that nobody reads yet.
#[derive(Debug)]
pub struct Device(File);

impl Device {
    /// Opens a node. The kernel can take a while for it, because it wakes a USB device that
    /// sleeps.
    pub fn open(path: &Path) -> io::Result<Self> {
        let flags = OFlags::RDONLY | OFlags::NONBLOCK | OFlags::CLOEXEC;
        Ok(Self(rustix::fs::open(path, flags, Mode::empty())?.into()))
    }

    /// The name of the device, such as the one of the product.
    pub fn name(&self) -> io::Result<String> {
        let mut name = [0; size_of::<Name>()];
        ask::<NAME, _>(&self.0, &mut name)?;
        Ok(text(&name))
    }

    /// The codes that the device can send. It fails for a file that is no input device.
    pub fn codes(&self, kind: Kind) -> io::Result<Codes> {
        let mut codes = [0; KEY_BYTES];
        let mut few = [0; 8];
        match kind {
            Kind::Keys => ask::<KEYS, _>(&self.0, &mut codes)?,
            Kind::Axes => ask::<AXES, _>(&self.0, &mut few)?,
            Kind::Types => ask::<TYPES, _>(&self.0, &mut few)?,
        }
        if kind != Kind::Keys {
            codes[..few.len()].copy_from_slice(&few);
        }
        Ok(Codes(codes))
    }

    /// Lets only these codes of a type through to this program, and replaces what was said
    /// before. The kernel always sends the events that end a report. It sends nothing again that
    /// it held back.
    #[expect(unsafe_code, reason = "no crate has this ioctl")]
    pub fn allow(&self, kind: Kind, codes: &Codes) -> io::Result<()> {
        let codes = &codes.0[..kind.size()];
        let mask = InputMask {
            kind: kind.number().into(),
            size: u32::try_from(codes.len()).unwrap_or_default(),
            codes: codes.as_ptr().expose_provenance() as u64,
        };
        // SAFETY: `InputMask` is the argument of this ioctl. The kernel reads `size` bytes at
        // `codes`, which live until the call returns, and keeps neither.
        Ok(unsafe { ioctl(&self.0, Setter::<MASK, InputMask>::new(mask)) }?)
    }

    /// Starts to read the device. It needs the tokio runtime of the caller.
    #[expect(
        unsafe_code,
        reason = "tokio can't know that a file keeps its descriptor"
    )]
    pub fn events(self) -> io::Result<Events> {
        // SAFETY: the `File` owns its descriptor until the `AsyncFd` is dropped, and nothing
        // replaces it.
        let node = unsafe { AsyncFd::register_with_interest(self, Interest::READABLE) }?;
        Ok(Events(node))
    }
}

/// A text of the kernel, which ends at the first zero. One that the kernel cut has none.
fn text(bytes: &[u8]) -> String {
    let text = bytes.split(|&byte| byte == 0).next().unwrap_or_default();
    String::from_utf8_lossy(text).into_owned()
}

impl AsRawFd for Device {
    fn as_raw_fd(&self) -> RawFd {
        self.0.as_raw_fd()
    }
}

/// The file of a node that is open already.
impl From<File> for Device {
    fn from(file: File) -> Self {
        Self(file)
    }
}

/// Asks the kernel for something that it writes into `space`. It can write less.
#[expect(unsafe_code, reason = "no crate has these ioctls")]
fn ask<const NUMBER: Opcode, Space>(node: impl AsFd, space: &mut Space) -> Result<(), Errno>
where
    Space: AsMut<[u8]>,
{
    // SAFETY: the number of each ioctl here has the size of its space, and the kernel writes no
    // more than that. The space is made of bytes, so each value that it writes is a valid one.
    unsafe { ioctl(node, Updater::<NUMBER, Space>::new(space)) }
}

/// The bytes of a node, as they come. A read ends with an error when the device is gone.
#[derive(Debug)]
pub struct Events(AsyncFd<Device>);

impl Events {
    #[must_use]
    pub fn device(&self) -> &Device {
        self.0.get_ref()
    }
}

impl AsyncRead for Events {
    fn poll_read(
        self: Pin<&mut Self>,
        context: &mut Context<'_>,
        space: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        loop {
            let mut guard = ready!(self.0.poll_read_ready(context))?;
            let read = guard.try_io(|device| {
                let mut file = &device.get_ref().0;
                file.read(space.initialize_unfilled())
            });
            if let Ok(read) = read {
                space.advance(read?);
                return Poll::Ready(Ok(()));
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use std::io::Write;
    use std::os::fd::OwnedFd;

    use rustix::pipe::{PipeFlags, pipe_with};
    use tokio::io::AsyncReadExt;

    use super::*;

    /// The number of an ioctl has the size of its argument, and the kernel refuses any other
    /// number. These are the values of the C macros.
    #[test]
    fn the_numbers_of_the_ioctls() {
        let numbers = [NAME, TYPES, KEYS, AXES, MASK];
        let want = [
            0x8080_4506,
            0x8008_4520,
            0x8060_4521,
            0x8008_4523,
            0x4010_4593,
        ];
        assert_eq!(numbers, want);
    }

    fn pipe() -> (Device, File) {
        let (reader, writer): (OwnedFd, OwnedFd) = pipe_with(PipeFlags::NONBLOCK).unwrap();
        (Device::from(File::from(reader)), writer.into())
    }

    /// A pipe has the same end for a reader as a node: it blocks until something comes, and
    /// it ends when the other side goes.
    #[tokio::test]
    async fn a_node_waits_for_its_events_and_ends() {
        let (device, mut writer) = pipe();
        let mut events = device.events().unwrap();
        let read = tokio::spawn(async move {
            let (mut event, mut rest) = ([0; 24], Vec::new());
            events.read_exact(&mut event).await.unwrap();
            events.read_to_end(&mut rest).await.unwrap();
            (event, rest)
        });
        tokio::task::yield_now().await;
        writer.write_all(&[7; 24]).unwrap();
        writer.write_all(&[8; 3]).unwrap();
        drop(writer);
        assert_eq!(read.await.unwrap(), ([7; 24], vec![8; 3]));
    }

    /// The kernel knows the ioctls only for an input node.
    #[tokio::test]
    async fn a_file_that_is_no_input_device() {
        let missing = Device::open(Path::new("/dev/input/nothing")).unwrap_err();
        assert_eq!(missing.kind(), io::ErrorKind::NotFound);
        let no_ioctl = Some(Errno::NOTTY.kind());
        let kind = |result: io::Result<()>| result.err().map(|error| error.kind());
        let (pipe, _writer) = pipe();
        for device in [Device::open(Path::new("/dev/null")).unwrap(), pipe] {
            let keys = Codes::from_iter([2]);
            assert_eq!(kind(device.name().map(drop)), no_ioctl);
            assert_eq!(kind(device.allow(Kind::Keys, &keys)), no_ioctl);
            for asked in [Kind::Types, Kind::Keys, Kind::Axes] {
                assert_eq!(kind(device.codes(asked).map(drop)), no_ioctl);
            }
        }
    }

    #[test]
    fn a_name_ends_at_the_first_zero() {
        let names = [
            &b"Pad\0\0left over"[..],
            b"a name that is cut",
            b"\0",
            b"P\xffd\0",
        ];
        let want = ["Pad", "a name that is cut", "", "P\u{fffd}d"];
        assert_eq!(names.map(text), want);
    }

    #[test]
    fn the_nodes_come_in_the_order_of_their_names() {
        let directory = std::env::temp_dir().join(format!("evdev-{}", std::process::id()));
        std::fs::create_dir(&directory).unwrap();
        for name in ["event2", "mouse0", "event10", "js0"] {
            File::create(directory.join(name)).unwrap();
        }
        let found = paths(&directory);
        std::fs::remove_dir_all(&directory).unwrap();
        assert_eq!(
            found,
            ["event10", "event2"].map(|name| directory.join(name))
        );
        assert!(paths(&directory).is_empty());
    }
}
