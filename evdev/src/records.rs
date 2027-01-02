//! The records of an input device: the kernel's `struct input_event` of a machine with 64 bits,
//! with a time, a type, a code, and a value.

use std::future::poll_fn;
use std::io;
use std::pin::Pin;
use std::task::{Context, Poll, ready};

use tokio::io::{AsyncRead, ReadBuf};

const SIZE: usize = 24;

/// One event. The crate leaves out the time, because a program reads an event when it happens.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Record {
    /// The number of the type, such as [`Kind::Keys`](crate::Kind::Keys).
    pub kind: u16,
    pub code: u16,
    /// For a key, 1 is a press, 0 is the release, and 2 is a repeat of the kernel.
    pub value: i32,
}

impl Record {
    fn of(bytes: &[u8; SIZE]) -> Self {
        Self {
            kind: u16::from_le_bytes([bytes[16], bytes[17]]),
            code: u16::from_le_bytes([bytes[18], bytes[19]]),
            value: i32::from_le_bytes([bytes[20], bytes[21], bytes[22], bytes[23]]),
        }
    }
}

/// Reads the records of a node. Anything that gives the same bytes can be in its place.
#[derive(Debug)]
pub struct Records<Node> {
    node: Node,
    /// What was read of some records, and how much of it is there and done.
    held: [u8; 32 * SIZE],
    filled: usize,
    done: usize,
}

impl<Node: AsyncRead + Unpin> Records<Node> {
    pub fn of(node: Node) -> Self {
        Self {
            node,
            held: [0; 32 * SIZE],
            filled: 0,
            done: 0,
        }
    }

    pub fn node(&self) -> &Node {
        &self.node
    }

    /// Returns the next record. It fails when the device is gone.
    pub async fn next(&mut self) -> io::Result<Record> {
        poll_fn(|context| self.poll_next(context)).await
    }

    /// The same for a program that waits for several nodes at once.
    pub fn poll_next(&mut self, context: &mut Context<'_>) -> Poll<io::Result<Record>> {
        loop {
            if let Some((record, _)) = self.held[self.done..self.filled].split_first_chunk() {
                self.done += SIZE;
                return Poll::Ready(Ok(Record::of(record)));
            }
            self.held.copy_within(self.done..self.filled, 0);
            (self.filled, self.done) = (self.filled - self.done, 0);
            let mut space = ReadBuf::new(&mut self.held[self.filled..]);
            ready!(Pin::new(&mut self.node).poll_read(context, &mut space))?;
            if space.filled().is_empty() {
                return Poll::Ready(Err(io::ErrorKind::UnexpectedEof.into()));
            }
            self.filled += space.filled().len();
        }
    }
}

#[cfg(test)]
mod tests {
    use tokio::io::{AsyncWriteExt, duplex};

    use super::*;

    fn bytes(kind: u16, code: u16, value: i32) -> Vec<u8> {
        let mut bytes = 1_797_898_502_i64.to_le_bytes().to_vec();
        bytes.extend(120_000_i64.to_le_bytes());
        bytes.extend(kind.to_le_bytes());
        bytes.extend(code.to_le_bytes());
        bytes.extend(value.to_le_bytes());
        bytes
    }

    #[tokio::test]
    async fn the_records_come_whole_however_the_bytes_come() {
        let count = 100;
        let sent: Vec<u8> = (0..count).flat_map(|code| bytes(3, code, -1)).collect();
        for size in [1, 25, 24 * 32, 1 << 16] {
            let (node, mut writer) = duplex(size);
            let mut sent = sent.clone();
            // A part of a record at the end is lost with the device.
            sent.extend([1; 23]);
            tokio::spawn(async move { writer.write_all(&sent).await });
            let mut records = Records::of(node);
            for code in 0..count {
                let want = Record {
                    kind: 3,
                    code,
                    value: -1,
                };
                assert_eq!(records.next().await.unwrap(), want, "{size} bytes at once");
            }
            let end = records.next().await.unwrap_err();
            assert_eq!(end.kind(), io::ErrorKind::UnexpectedEof);
        }
    }
}
