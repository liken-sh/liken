//! The handle that a program sends with.

use std::future::Future;
use std::pin::Pin;
use std::sync::{Arc, Mutex, MutexGuard};
use std::task::{Context, Poll};
use std::time::Duration;

use tokio::sync::{Notify, Semaphore, oneshot, watch};
use tokio::time::{Instant, timeout_at};

use crate::connection::GOODBYE;
use crate::outbox::Outbox;
use crate::refused::{Refused, Undelivered};

/// Sends messages. Clones send on the same connection. Every method works
/// from any thread, and only the `async` ones wait.
#[derive(Debug, Clone)]
pub struct Client {
    pub(crate) shared: Arc<Shared>,
    /// Its sender is in the [`crate::Connection`], so the channel closes when
    /// the connection ends, however it ends.
    pub(crate) ended: watch::Receiver<()>,
}

/// What the clients and the connection share.
#[derive(Debug)]
pub(crate) struct Shared {
    outbox: Mutex<Outbox>,
    /// Wakes the connection, which is the only one that waits for it.
    pub changed: Notify,
    /// One permit for each record that can wait.
    pub room: Arc<Semaphore>,
}

impl Shared {
    pub fn new(outbox: Outbox, records: usize) -> Self {
        Self {
            outbox: Mutex::new(outbox),
            changed: Notify::new(),
            room: Arc::new(Semaphore::new(records)),
        }
    }

    pub fn outbox(&self) -> MutexGuard<'_, Outbox> {
        self.outbox.lock().expect("the outbox lock is poisoned")
    }
}

impl Client {
    /// Publishes something that matters only now, such as a key press or a
    /// play request: QoS 0, not retained. Without a session it is
    /// [`Refused::Offline`], and the client never sends it later.
    pub fn event(&self, topic: &str, payload: impl Into<Vec<u8>>) -> Result<(), Refused> {
        self.change(|outbox| outbox.event(topic, payload.into()))
    }

    /// Publishes the present value of a topic, such as an availability or a
    /// report: QoS 0, retained. Without a session the client keeps it. Each
    /// session gets the last value of each topic again, because a broker
    /// that restarted can have lost it. A value that did not go out yet is
    /// replaced by a later one.
    pub fn state(&self, topic: &str, payload: impl Into<Vec<u8>>) -> Result<(), Refused> {
        self.change(|outbox| outbox.state(topic, payload.into()))
    }

    /// Stops sending the state of a topic again. The broker keeps what it
    /// has. To clear the topic, [`Client::record`] an empty payload, which
    /// also does this.
    pub fn forget(&self, topic: &str) {
        self.shared.outbox().forget(topic);
    }

    /// Publishes something that must arrive, such as the end of a film:
    /// QoS 1, retained. The client keeps it, in order, and sends it again in
    /// each session until the broker acknowledges it. So the broker can get
    /// it twice, and its reader must accept the same record again.
    ///
    /// The call waits while [`crate::Options::record_limit`] records wait.
    /// A call that is cancelled sent nothing.
    ///
    /// It takes the place of a [`Client::state`] of the same topic. A state
    /// made after it goes out after the broker acknowledged the record.
    pub async fn record(
        &self,
        topic: &str,
        payload: impl Into<Vec<u8>>,
    ) -> Result<Receipt, Refused> {
        self.keep(topic, payload.into(), true).await
    }

    /// As [`Client::record`], and the broker keeps no copy for a later
    /// subscriber.
    pub async fn record_unretained(
        &self,
        topic: &str,
        payload: impl Into<Vec<u8>>,
    ) -> Result<Receipt, Refused> {
        self.keep(topic, payload.into(), false).await
    }

    /// As [`Client::record`], for code that cannot wait. When the list is
    /// full it is [`Refused::Full`].
    pub fn try_record(&self, topic: &str, payload: impl Into<Vec<u8>>) -> Result<Receipt, Refused> {
        let room =
            Arc::clone(&self.shared.room)
                .try_acquire_owned()
                .map_err(|error| match error {
                    tokio::sync::TryAcquireError::Closed => Refused::Closed,
                    tokio::sync::TryAcquireError::NoPermits => Refused::Full,
                })?;
        self.change(|outbox| outbox.record(topic, payload.into(), true, room))
            .map(Receipt)
    }

    async fn keep(
        &self,
        topic: &str,
        payload: Vec<u8>,
        retained: bool,
    ) -> Result<Receipt, Refused> {
        let room = Arc::clone(&self.shared.room)
            .acquire_owned()
            .await
            .map_err(|_| Refused::Closed)?;
        self.change(|outbox| outbox.record(topic, payload, retained, room))
            .map(Receipt)
    }

    /// Adds a filter to the ones of [`crate::Options::subscribe`], for this
    /// session and each later one.
    pub fn subscribe(&self, filter: &str) -> Result<(), Refused> {
        self.change(|outbox| outbox.subscribe(filter))
    }

    /// Reads the retained message of one topic, and `None` when there is
    /// none. It waits for a session, and starts again when the session ends
    /// midway, so bound it with a timeout.
    ///
    /// The message goes to the caller and not to [`Events`], unless one of
    /// the client's filters matches the topic too. A topic that is itself a
    /// filter of the client is [`Refused::Subscribed`].
    ///
    /// [`Events`]: crate::Events
    pub async fn retained(&self, topic: &str) -> Result<Option<Vec<u8>>, Refused> {
        let answer = self.change(|outbox| outbox.read(topic))?;
        answer.await.unwrap_or(Err(Refused::Closed))
    }

    /// Whether there is a session now. It can end before the next call.
    pub fn connected(&self) -> bool {
        self.shared.outbox().online()
    }

    /// Ends the connection. It waits until the broker acknowledged every
    /// record. When there is no session and a record waits, it dials at once,
    /// and again after short waits until `limit`. Then it sends a DISCONNECT,
    /// so the broker publishes no will, and [`crate::Connection::run`]
    /// returns. After `limit` the connection ends with what is left, and the
    /// error says how many records that is.
    ///
    /// Later calls of the client are [`Refused::Closed`].
    pub async fn close(&self, limit: Duration) -> Result<(), Undelivered> {
        let deadline = Instant::now() + limit;
        self.shared.room.close();
        self.shared.outbox().closing.get_or_insert(deadline);
        self.shared.changed.notify_one();
        // Nothing is ever sent on the channel. It closes at the end of the
        // connection, which is some time after the deadline at the latest. A
        // connection that nobody runs does not end, and the wait does.
        let mut ended = self.ended.clone();
        let _ = timeout_at(deadline + 2 * GOODBYE, ended.changed()).await;
        match self.shared.outbox().undelivered() {
            0 => Ok(()),
            records => Err(Undelivered { records }),
        }
    }

    /// Changes the outbox and wakes the connection, which then looks for
    /// something to send.
    fn change<T>(
        &self,
        change: impl FnOnce(&mut Outbox) -> Result<T, Refused>,
    ) -> Result<T, Refused> {
        let result = change(&mut self.shared.outbox())?;
        self.shared.changed.notify_one();
        Ok(result)
    }
}

/// Ends well once the broker has the record. It says nothing about who read
/// it there. The client sends the record whether or not somebody waits for
/// the receipt.
#[derive(Debug)]
pub struct Receipt(oneshot::Receiver<()>);

impl Future for Receipt {
    type Output = Result<(), Undelivered>;

    fn poll(mut self: Pin<&mut Self>, context: &mut Context<'_>) -> Poll<Self::Output> {
        Pin::new(&mut self.0)
            .poll(context)
            .map_err(|_| Undelivered { records: 1 })
    }
}
