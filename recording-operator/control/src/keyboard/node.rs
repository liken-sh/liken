//! The nodes of the keyboards under `/dev/input`.
//!
//! A person can type a password on this keyboard. With a mask, the kernel gives this program
//! the space bar, the shift keys, the keys that do something on the page that is open, and no
//! other key.

use std::fs::{File, read_dir};
use std::io::{self, Read};
use std::os::fd::AsFd;
use std::path::Path;
use std::pin::Pin;
use std::task::{Context, Poll, ready};

use rustix::fs::{Mode, OFlags};
use rustix::io::Errno;
use rustix::ioctl::{Getter, Opcode, Setter, ioctl, opcode};
use tokio::io::unix::AsyncFd;
use tokio::io::{AsyncRead, Interest, ReadBuf};

use super::Node;
use crate::keys::{LEFT_SHIFT, RIGHT_SHIFT, SPACE_BAR};

const DIRECTORY: &str = "/dev/input";

const KEY_EVENT: u8 = 1;

/// A bit for each key, because the kernel's `KEY_MAX` is 0x2ff.
type KeyBits = [u8; 96];

/// A bit for each type of events. The kernel has 32 of them, and a mask has to be a whole
/// number of words.
type TypeBits = [u8; 8];

/// The kernel's `struct input_mask`.
#[repr(C)]
struct InputMask {
    kind: u32,
    size: u32,
    codes: u64,
}

/// `EVIOCGBIT(EV_KEY, 96)`, which asks for the keys of a device.
const KEYS: Opcode = opcode::read::<KeyBits>(b'E', 0x20 + KEY_EVENT);

/// `EVIOCSMASK`, which says what the kernel sends.
const MASK: Opcode = opcode::write::<InputMask>(b'E', 0x93);

/// Opens each input node that has a space bar. The kernel can take a while for it, because it
/// wakes a USB device that sleeps, so it happens on another thread.
pub async fn open() -> Vec<Box<dyn Node>> {
    // It fails only when the program ends.
    tokio::task::spawn_blocking(open_all)
        .await
        .unwrap_or_default()
}

fn open_all() -> Vec<Box<dyn Node>> {
    let entries = read_dir(DIRECTORY).into_iter().flatten().flatten();
    let is_event = |name: &std::ffi::OsString| name.as_encoded_bytes().starts_with(b"event");
    let mut names: Vec<_> = entries
        .map(|entry| entry.file_name())
        .filter(is_event)
        .collect();
    names.sort();
    names
        .iter()
        .filter_map(|name| open_keyboard(&Path::new(DIRECTORY).join(name)).ok()?)
        .map(|keyboard| Box::new(keyboard) as Box<dyn Node>)
        .collect()
}

/// Returns `None` for a node without a space bar.
fn open_keyboard(path: &Path) -> io::Result<Option<OpenNode>> {
    let flags = OFlags::RDONLY | OFlags::NONBLOCK | OFlags::CLOEXEC;
    let node = rustix::fs::open(path, flags, Mode::empty())?;
    if !has(&keys_of(&node)?, SPACE_BAR) {
        return Ok(None);
    }
    // Without the masks the program still ignores every other key, so a kernel that refuses
    // them is no reason to give up.
    let _ = allow(
        &node,
        0,
        &bits::<{ size_of::<TypeBits>() }>([KEY_EVENT.into()]),
    );
    let _ = allow(&node, KEY_EVENT.into(), &mask(&[]));
    Ok(Some(OpenNode(watched(node.into())?)))
}

#[expect(
    unsafe_code,
    reason = "tokio can't know that a file keeps its descriptor"
)]
fn watched(node: File) -> io::Result<AsyncFd<File>> {
    // SAFETY: the `File` owns its descriptor until the `AsyncFd` is dropped, and nothing
    // replaces it.
    Ok(unsafe { AsyncFd::register_with_interest(node, Interest::READABLE) }?)
}

/// An open character node.
struct OpenNode(AsyncFd<File>);

impl Node for OpenNode {
    fn allow(&self, codes: &[u16]) -> io::Result<()> {
        Ok(allow(self.0.get_ref(), KEY_EVENT.into(), &mask(codes))?)
    }
}

impl AsyncRead for OpenNode {
    fn poll_read(
        self: Pin<&mut Self>,
        context: &mut Context<'_>,
        space: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        loop {
            let mut guard = ready!(self.0.poll_read_ready(context))?;
            let read = guard.try_io(|node| {
                let mut node = node.get_ref();
                node.read(space.initialize_unfilled())
            });
            if let Ok(read) = read {
                space.advance(read?);
                return Poll::Ready(Ok(()));
            }
        }
    }
}

/// Returns the keys that the kernel sends. A mask replaces the one before it, so each has the
/// space bar. The shift keys are always there too: somebody can hold one while the page
/// changes, and the kernel doesn't send a key again that it held back.
#[must_use]
pub fn mask(codes: &[u16]) -> KeyBits {
    let always = [SPACE_BAR, LEFT_SHIFT, RIGHT_SHIFT];
    bits(always.into_iter().chain(codes.iter().copied()))
}

fn bits<const SIZE: usize>(codes: impl IntoIterator<Item = u16>) -> [u8; SIZE] {
    let mut bits = [0; SIZE];
    for code in codes {
        bits[usize::from(code / 8)] |= 1 << (code % 8);
    }
    bits
}

pub(super) fn has(bits: &[u8], code: u16) -> bool {
    bits[usize::from(code / 8)] & (1 << (code % 8)) != 0
}

#[expect(unsafe_code, reason = "no crate has this ioctl")]
fn keys_of(node: impl AsFd) -> Result<KeyBits, Errno> {
    // SAFETY: the kernel writes at most the 96 bytes that the number of the ioctl has, and
    // each byte is a valid one.
    unsafe { ioctl(node, Getter::<KEYS, KeyBits>::new()) }
}

/// Lets only some codes of a type of events through. The type 0 selects the mask of the types
/// themselves. The kernel always sends the events that end a report.
#[expect(unsafe_code, reason = "no crate has this ioctl")]
fn allow(node: impl AsFd, kind: u32, codes: &[u8]) -> Result<(), Errno> {
    let mask = InputMask {
        kind,
        size: u32::try_from(codes.len()).unwrap_or_default(),
        codes: codes.as_ptr().expose_provenance() as u64,
    };
    // SAFETY: `InputMask` is the argument of this ioctl. The kernel reads `size` bytes at
    // `codes`, which live until the call returns, and keeps neither.
    unsafe { ioctl(node, Setter::<MASK, InputMask>::new(mask)) }
}

#[cfg(test)]
mod tests {
    use std::io::Write;

    use tokio::io::AsyncReadExt;

    use super::*;

    /// The number of an ioctl has the size of its argument, and the kernel refuses any other
    /// number. These are the values of the C macros.
    #[test]
    fn the_numbers_of_the_ioctls() {
        assert_eq!((KEYS, MASK), (0x8060_4521, 0x4010_4593));
    }

    /// A pipe has the same end for a reader as a node: it blocks until something comes, and
    /// it ends when the other side goes.
    #[tokio::test]
    async fn a_node_waits_for_its_events_and_ends() {
        let (reader, mut writer) = io::pipe().unwrap();
        let node = File::from(std::os::fd::OwnedFd::from(reader));
        rustix::fs::fcntl_setfl(&node, OFlags::NONBLOCK).unwrap();
        let mut node = OpenNode(watched(node).unwrap());
        let read = tokio::spawn(async move {
            let (mut event, mut rest) = ([0; 24], Vec::new());
            node.read_exact(&mut event).await.unwrap();
            node.read_to_end(&mut rest).await.unwrap();
            (event, rest)
        });
        tokio::task::yield_now().await;
        writer.write_all(&[7; 24]).unwrap();
        writer.write_all(&[8; 3]).unwrap();
        drop(writer);
        assert_eq!(read.await.unwrap(), ([7; 24], vec![8; 3]));
    }

    /// The kernel knows the two ioctls only for an input node, so none of these is a keyboard.
    #[tokio::test]
    async fn a_file_that_is_no_keyboard() {
        let kind = |path| {
            open_keyboard(Path::new(path))
                .err()
                .map(|error| error.kind())
        };
        assert_eq!(kind("/dev/input/nothing"), Some(io::ErrorKind::NotFound));
        let no_ioctl = Some(Errno::NOTTY.kind());
        assert_eq!(kind("/dev/null"), no_ioctl);
        let node =
            OpenNode(watched(std::os::fd::OwnedFd::from(io::pipe().unwrap().0).into()).unwrap());
        assert_eq!(node.allow(&[2]).err().map(|error| error.kind()), no_ioctl);
    }
}
