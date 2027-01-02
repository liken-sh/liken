//! What the modes send on the bus.

use std::time::Duration;

use mqtt_client::Client;
use tokio::runtime::Handle;

/// How long a message may wait for its place in the list of those that the broker doesn't have yet.
pub const ROOM: Duration = Duration::from_secs(30);

/// Where the messages go: the broker in a program, and a list in a test.
pub trait Bus: Send + Sync {
    /// Sends a play that ran outside the cluster. Nobody sends it again, so this waits while the
    /// list is full, and an error means that the play is not in it.
    fn play(&self, topic: &str, payload: Vec<u8>, time: Duration) -> Result<(), String>;

    /// Sends a message that the broker keeps, and returns whether it is in the list. It doesn't
    /// wait. An empty payload clears the topic.
    fn keep(&self, topic: &str, payload: Vec<u8>) -> bool;
}

/// The broker. The client sends each message of its list again in every session, until the broker
/// has it.
pub struct Broker {
    client: Client,
    /// The runtime of the connection. The callers are threads outside of it.
    runtime: Handle,
}

impl Broker {
    pub fn new(client: Client, runtime: Handle) -> Self {
        Broker { client, runtime }
    }
}

impl Bus for Broker {
    fn play(&self, topic: &str, payload: Vec<u8>, time: Duration) -> Result<(), String> {
        let sent = async {
            tokio::time::timeout(time, self.client.record_unretained(topic, payload)).await
        };
        match self.runtime.block_on(sent) {
            Ok(Ok(_)) => Ok(()),
            Ok(Err(refused)) => Err(refused.to_string()),
            Err(_) => Err(format!(
                "the broker took no message for {} seconds",
                time.as_secs()
            )),
        }
    }

    fn keep(&self, topic: &str, payload: Vec<u8>) -> bool {
        self.client.try_record(topic, payload).is_ok()
    }
}
