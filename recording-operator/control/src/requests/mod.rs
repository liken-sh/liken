//! What the requests of the keys to the API server have in common: their name, their time,
//! what the screen says when one fails, and their end.

#[cfg(test)]
pub(crate) mod desk;

use std::fmt;
use std::sync::{Mutex, PoisonError};
use std::time::Duration;

use tokio::sync::watch;
use tokio::task::JoinSet;

use crate::cluster::Failure;

/// The field manager of everything that the keys write.
pub const KEYS: &str = "recording-operator-keys";

/// How long the requests of one press can take.
pub const PRESS_TIME: Duration = Duration::from_secs(5);

/// What the screen says about a key press that changed nothing, when the same press can work a
/// moment later. The log has the cause.
pub const NO_ANSWER: &str = "That didn't go through. Try again";

/// An answer that proves that an object wasn't created.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RefusedCreate {
    /// The kind and the name.
    pub object: String,
    pub why: String,
}

impl fmt::Display for RefusedCreate {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(
            f,
            "the API server refused the {}: {}",
            self.object, self.why
        )
    }
}

/// Returns the words of the API server. Some failures have words of our own.
pub fn message_of(failure: &Failure) -> String {
    if failure.not_found() || failure.conflict() || failure.namespace_terminating() {
        return failure.to_string();
    }
    failure.message()
}

/// Returns what the screen says about a press that failed. The caller logs the failure.
pub fn complain(failure: &Failure) -> String {
    let message = message_of(failure);
    if message == failure.to_string() {
        return NO_ANSWER.to_owned();
    }
    not_done(message)
}

/// Returns what the screen says about something that can't work, with its reason.
pub fn not_done(why: impl fmt::Display) -> String {
    format!("That didn't work: {why}")
}

/// The tasks that send requests, until `control` ends.
#[derive(Default)]
pub struct Underway {
    ended: watch::Sender<bool>,
    tasks: Mutex<JoinSet<()>>,
}

impl Underway {
    pub fn spawn(&self, task: impl Future<Output = ()> + Send + 'static) {
        let mut tasks = self.tasks.lock().unwrap_or_else(PoisonError::into_inner);
        while tasks.try_join_next().is_some() {}
        tasks.spawn(task);
    }

    /// Returns when `control` ends.
    pub async fn ended(&self) {
        // It fails without a sender, and this is the sender.
        let _ = self.ended.subscribe().wait_for(|ended| *ended).await;
    }

    /// Ends every wait. A task that has sent something can still wait for the answer.
    pub fn close(&self) {
        self.ended.send_replace(true);
    }

    /// Ends every wait, and returns when no task is left.
    pub async fn end(&self) {
        self.close();
        let mut tasks =
            std::mem::take(&mut *self.tasks.lock().unwrap_or_else(PoisonError::into_inner));
        while tasks.join_next().await.is_some() {}
    }
}
