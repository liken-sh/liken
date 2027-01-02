//! The samples on their way from the thread with PipeWire to the task with the client.
//!
//! The thread never waits for the client, because PipeWire's graph has the next block a few
//! milliseconds later. What a slow client hasn't taken stays in memory, up to [`HELD`] of sound.
//! Then a block has no place any more and is lost as a whole, so that the channels behind it keep
//! their order.

use crate::graph::Found;
use bytes::Bytes;
use rustix::event::{EventfdFlags, eventfd};
use std::io;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};
use tokio::sync::Notify;

/// How much sound waits for a slow client, in seconds.
const HELD: usize = 2;

/// The part of the sound that the client asked for.
#[derive(Clone, Copy, Debug)]
pub struct Span {
    /// The samples from before this are discarded.
    pub starts: Instant,
    /// How long it is, or nothing when it goes on until the client leaves.
    pub length: Option<Duration>,
}

#[derive(Debug, Default)]
struct State {
    held: Vec<u8>,
    /// The thread adds nothing more.
    is_over: bool,
    /// The whole span was in the samples.
    is_whole: bool,
    discarded: u64,
    lost: u64,
}

#[derive(Debug)]
struct Shared {
    state: Mutex<State>,
    /// Something changed in the state.
    changed: Notify,
    /// Readable when the reader is gone, so a loop of PipeWire can wait for it.
    gone: OwnedFd,
}

impl Shared {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }
}

/// The end of the thread with PipeWire.
#[derive(Debug)]
pub struct Writer {
    shared: Arc<Shared>,
    span: Span,
    /// The bytes that the span still needs.
    left: Option<u64>,
    capacity: usize,
}

/// The end of the task with the client. The thread ends when this goes away.
#[derive(Debug)]
pub struct Reader(Arc<Shared>);

/// Makes the two ends.
pub fn channel(span: Span) -> io::Result<(Writer, Reader)> {
    let shared = Arc::new(Shared {
        state: Mutex::default(),
        changed: Notify::new(),
        gone: eventfd(0, EventfdFlags::NONBLOCK | EventfdFlags::CLOEXEC)?,
    });
    let writer = Writer {
        shared: shared.clone(),
        span,
        left: None,
        capacity: 0,
    };
    Ok((writer, Reader(shared)))
}

impl Writer {
    /// Says what the samples are, before the first one.
    pub fn starts(&mut self, found: &Found) {
        let second = found.rate as usize * found.frame();
        let bytes = |length: Duration| (length.as_secs_f64() * second as f64) as u64;
        self.left = self.span.length.map(bytes);
        self.capacity = HELD * second;
    }

    /// Adds a block of whole samples of every channel, and says whether the span needs another
    /// one.
    pub fn push(&mut self, block: &[u8]) -> bool {
        self.push_at(Instant::now(), block)
    }

    fn push_at(&mut self, now: Instant, block: &[u8]) -> bool {
        let mut state = self.shared.state();
        if now < self.span.starts {
            state.discarded += block.len() as u64;
            return true;
        }
        let wanted = match self.left {
            Some(left) => &block[..block.len().min(usize::try_from(left).unwrap_or(usize::MAX))],
            None => block,
        };
        if state.held.len() + wanted.len() > self.capacity {
            state.lost += wanted.len() as u64;
            return true;
        }
        state.held.extend_from_slice(wanted);
        if let Some(left) = &mut self.left {
            *left -= wanted.len() as u64;
            state.is_whole = *left == 0;
        }
        let goes_on = !state.is_whole;
        drop(state);
        self.shared.changed.notify_one();
        goes_on
    }

    /// Becomes readable when nobody reads any more.
    pub fn gone(&self) -> BorrowedFd<'_> {
        self.shared.gone.as_fd()
    }
}

impl Drop for Writer {
    fn drop(&mut self) {
        self.shared.state().is_over = true;
        self.shared.changed.notify_one();
    }
}

impl Reader {
    /// Waits for the next samples, and returns nothing after the last one.
    pub async fn next(&mut self) -> Option<Bytes> {
        loop {
            {
                let mut state = self.0.state();
                if !state.held.is_empty() {
                    return Some(std::mem::take(&mut state.held).into());
                }
                if state.is_over || state.is_whole {
                    return None;
                }
            }
            self.0.changed.notified().await;
        }
    }

    /// What became of the samples.
    pub fn account(&self) -> Account {
        let state = self.0.state();
        Account {
            is_whole: state.is_whole && state.held.is_empty(),
            discarded: state.discarded,
            lost: state.lost,
        }
    }
}

impl Drop for Reader {
    fn drop(&mut self) {
        // The counter of an eventfd takes this one write in any case.
        let _ = rustix::io::write(&self.0.gone, &1_u64.to_ne_bytes());
    }
}

/// What became of the samples of a tap.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Account {
    /// The reader got the whole span.
    pub is_whole: bool,
    /// The bytes from before the span.
    pub discarded: u64,
    /// The bytes that had no place, because the client was too slow.
    pub lost: u64,
}

#[cfg(test)]
mod tests {
    use super::*;
    use rustix::event::{PollFd, PollFlags, Timespec, poll};

    /// Two channels at 1000 samples in a second, so 4 bytes are a millisecond.
    const FOUND: Found = Found {
        id: 1,
        rate: 1000,
        channels: 2,
    };

    fn open(starts: Duration, length: Option<u64>) -> (Writer, Reader, Instant) {
        let now = Instant::now();
        let span = Span {
            starts: now + starts,
            length: length.map(Duration::from_millis),
        };
        let (mut writer, reader) = channel(span).expect("a channel");
        writer.starts(&FOUND);
        (writer, reader, now)
    }

    async fn rest(reader: &mut Reader) -> Vec<u8> {
        let mut read = Vec::new();
        while let Some(samples) = reader.next().await {
            read.extend_from_slice(&samples);
        }
        read
    }

    #[tokio::test]
    async fn the_samples_arrive_from_the_begin_to_the_end() {
        let (mut writer, mut reader, now) = open(Duration::from_millis(5), Some(3));
        assert!(writer.push_at(now, &[1; 8]));
        assert!(writer.push_at(now + Duration::from_millis(4), &[2; 8]));
        assert!(writer.push_at(now + Duration::from_millis(5), &[3; 8]));
        assert!(!writer.push_at(now + Duration::from_millis(7), &[4; 8]));
        assert_eq!(
            rest(&mut reader).await,
            [3, 3, 3, 3, 3, 3, 3, 3, 4, 4, 4, 4]
        );
        let account = Account {
            is_whole: true,
            discarded: 16,
            lost: 0,
        };
        assert_eq!(reader.account(), account);
    }

    #[tokio::test]
    async fn a_span_that_breaks_off_is_not_whole() {
        let (mut writer, mut reader, now) = open(Duration::ZERO, Some(3));
        assert!(writer.push_at(now, &[1; 8]));
        drop(writer);
        assert_eq!(rest(&mut reader).await, [1; 8]);
        assert!(!reader.account().is_whole);
    }

    #[tokio::test]
    async fn the_samples_that_a_slow_client_leaves_are_lost_in_whole_blocks() {
        let (mut writer, mut reader, now) = open(Duration::ZERO, None);
        let seconds = HELD as u8;
        for second in 0..=seconds {
            assert!(writer.push_at(now, &[second; 4000]));
        }
        let held = reader.next().await.expect("samples");
        assert_eq!(held.len(), 4000 * HELD);
        assert_eq!(reader.account().lost, 4000);
        assert!(writer.push_at(now, &[9; 4]));
        assert_eq!(reader.next().await.expect("samples"), [9; 4].as_slice());
    }

    #[tokio::test]
    async fn the_reader_waits_for_the_first_samples() {
        let (mut writer, mut reader, now) = open(Duration::ZERO, None);
        let first = tokio::spawn(async move { reader.next().await });
        tokio::task::yield_now().await;
        writer.push_at(now, &[7; 4]);
        assert_eq!(
            first.await.expect("the task").expect("samples"),
            [7; 4].as_slice()
        );
    }

    #[test]
    fn the_thread_learns_that_the_client_left() {
        let (writer, reader, _) = open(Duration::ZERO, None);
        let is_gone = || {
            let mut waits = [PollFd::from_borrowed_fd(writer.gone(), PollFlags::IN)];
            poll(&mut waits, Some(&Timespec::default())).expect("a poll") == 1
        };
        assert!(!is_gone());
        drop(reader);
        assert!(is_gone());
    }
}
