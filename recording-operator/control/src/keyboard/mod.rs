//! The keys of the studio's keyboard. Which of them do something is up to the page that is
//! open. The kernel gives each input device a character node under `/dev/input`, and a read
//! on a node returns records of a fixed size, which are a stable ABI. The compositor offers
//! its clients no keyboard, so control reads the node of the keyboard in its claim.

mod node;
mod queue;
mod records;

use std::future::poll_fn;
use std::io;
use std::sync::Arc;
use std::task::Poll;
use std::time::Duration;

use tokio::io::AsyncRead;
use tokio::time::sleep;

pub use node::{mask, open};
pub use queue::KeyQueue;
use records::Records;

use crate::feeds::Log;
use crate::feeds::http::words;

/// How long control waits before it looks for a keyboard again. The keyboard's nodes are in
/// the container from its start, and nothing tells a program when one that failed works
/// again.
const REOPEN: Duration = Duration::from_secs(2);

/// An input device that has a space bar.
pub trait Node: AsyncRead + Send + Unpin {
    /// Says which keys the kernel sends beside the space bar and the shift keys, which it
    /// always sends.
    fn allow(&self, codes: &[u16]) -> io::Result<()>;
}

/// Follows every node that has a space bar. One keyboard can have several nodes, and only one
/// of them reports a press.
pub struct Keyboard<Open, Found> {
    pub open: Open,
    pub keys: Arc<KeyQueue>,
    /// Runs whenever the keyboard is there or gone.
    pub found: Found,
    pub log: Log,
}

impl<Open, Opened, Found> Keyboard<Open, Found>
where
    Open: Fn() -> Opened + Send,
    Opened: Future<Output = Vec<Box<dyn Node>>> + Send,
    Found: Fn(bool) + Send,
{
    /// Reads the keyboard for as long as it is polled. A keyboard can vanish, for example when
    /// its USB hub loses power, and then every read fails.
    pub async fn run(self) {
        loop {
            let nodes = (self.open)().await;
            (self.found)(!nodes.is_empty());
            if !nodes.is_empty() {
                let error = self.read(nodes).await;
                (self.log)(format!("reading the keyboard: {}", words(&error)));
            }
            sleep(REOPEN).await;
        }
    }

    /// Returns after the first node fails, with every node closed.
    async fn read(&self, nodes: Vec<Box<dyn Node>>) -> io::Error {
        let mut nodes: Vec<_> = nodes.into_iter().map(Records::of).collect();
        let mut allowed = vec![];
        loop {
            let wanted = self.keys.codes();
            if wanted != allowed {
                self.allow(&nodes, &wanted);
                allowed = wanted;
            }
            let pressed = poll_fn(|context| {
                for node in &mut nodes {
                    if let Poll::Ready(result) = node.poll_press(context) {
                        return Poll::Ready(result);
                    }
                }
                Poll::Pending
            });
            tokio::select! {
                pressed = pressed => match pressed {
                    Ok(key) => self.keys.add(key),
                    Err(error) => return error,
                },
                () = self.keys.changed() => {}
            }
        }
    }

    /// Tells the kernel which keys to send. Without it the other keys do nothing, and the space
    /// bar works as before.
    fn allow(&self, nodes: &[Records], codes: &[u16]) {
        for node in nodes {
            if let Err(error) = node.allow(codes) {
                let why = words(&error);
                (self.log)(format!("asking the kernel for the keys of the page: {why}"));
            }
        }
    }
}

#[cfg(test)]
mod tests;
