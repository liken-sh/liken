//! The connection to the broker. One loop owns `rumqttc`'s event loop, and
//! it alone gives `rumqttc` something to send, and only while a session is
//! open. `rumqttc` has a queue that it does not empty when a session ends,
//! so a program that wrote into it during an outage would send old requests
//! at the next connect, and a full queue would have no room for the
//! SUBSCRIBE.

use std::future::Future;
use std::pin::pin;
use std::sync::Arc;
use std::time::Duration;

use rumqttc::{
    AsyncClient, ConnectionError, EventLoop, LastWill, MqttOptions, MqttState, NetworkOptions,
    Outgoing, Packet, QoS, SubscribeFilter, SubscribeReasonCode, TlsConfiguration, Transport,
};
use tokio::sync::{mpsc, watch};
use tokio::time::Instant;

use crate::address::Scheme;
use crate::backoff::{Backoff, jitter};
use crate::client::{Client, Shared};
use crate::connection_log::ConnectionLog;
use crate::log::Log;
use crate::options::Options;
use crate::outbox::{Outbox, Request};
use crate::topic;

/// The client sends a PINGREQ each keepalive, and `rumqttc` ends the session
/// when the one before it has no answer. So the client finds a broker that
/// went silent, such as one on a machine that lost power, after at most two
/// keepalives. `media-operator/bus.go` uses the same interval.
const KEEPALIVE: Duration = Duration::from_secs(30);

/// The limits, in seconds, of the attempts after the start or after a session.
/// The last one is also the limit of each later attempt. A limit is for the
/// name lookup, the TCP connect, the TLS handshake, and the CONNACK together,
/// because `rumqttc` has one limit for all of them.
///
/// The first is short, because an attempt can go to an address where nothing
/// answers, such as that of a broker pod that was replaced, and the next one
/// goes to the new pod. The last is long, for a slow machine and for a link
/// that loses packets: Linux repeats a SYN after 1, 3, and 7 seconds, so a
/// link that loses two of them still connects.
const ATTEMPT_SECONDS: [u64; 3] = [3, 5, 10];

/// The limit of each write in a session.
const WRITE_SECONDS: u64 = 10;

/// The largest packet that the client accepts. The broker has the limit
/// that counts. This one only keeps a damaged length from reserving
/// memory without end.
const MAX_INCOMING: usize = 16 * 1024 * 1024;

/// The size of a packet beside its topic and its payload, at most.
const PACKET_OVERHEAD: usize = 64;

/// How many packets with an identifier `rumqttc` allows at one time. It
/// counts the identifiers from 1 to this number and then starts again, and
/// it sends nothing more when the next one is still in use. The outbox keeps
/// fewer records on the way than that ([`crate::outbox::WINDOW`]).
const IDENTIFIERS: u16 = 100;

/// The room in `rumqttc`'s queue. What is in it is lost when the session
/// ends, which is right for an event, and the outbox still has the rest.
const QUEUE: usize = 64;

/// The waits between the attempts after a close. Its limit can be a few
/// seconds, and a broker that comes back within them has to get the records,
/// so the longest wait is short.
const CLOSING: Backoff = Backoff {
    shortest: Duration::from_millis(100),
    longest: Duration::from_millis(400),
};

/// How long the client waits for the broker to close the connection after
/// the DISCONNECT. If the client closed it first with unread messages in the
/// socket, the kernel would send a reset, and the broker could lose the last
/// packets before the DISCONNECT.
pub(crate) const GOODBYE: Duration = Duration::from_secs(1);

/// Something that happened on the connection.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Event {
    /// A session is open, and the client sent its subscriptions. The
    /// retained messages of each filter follow.
    Connected,
    Message(Message),
    /// The session ended, and the client dials again.
    Disconnected,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Message {
    pub topic: String,
    pub payload: Vec<u8>,
    /// The broker had the message before this subscription. A live message
    /// has `false` here (MQTT 3.1.1 section 3.3.1.3).
    pub retained: bool,
}

/// What arrives on the connection. The channel has no bound, so a program
/// that reads slowly loses nothing and does not stop the keepalive.
#[derive(Debug)]
pub struct Events(mpsc::UnboundedReceiver<Event>);

impl Events {
    /// Waits for the next event. It is `None` after the connection ended.
    pub async fn recv(&mut self) -> Option<Event> {
        self.0.recv().await
    }

    /// As [`Events::recv`], for a thread with no runtime.
    pub fn blocking_recv(&mut self) -> Option<Event> {
        self.0.blocking_recv()
    }

    /// The next event that is already here.
    pub fn try_recv(&mut self) -> Option<Event> {
        self.0.try_recv().ok()
    }
}

/// Opens nothing yet: the connection starts when the [`Connection`] runs.
pub fn open(options: Options) -> (Client, Events, Connection) {
    let Options {
        address,
        client_id,
        will,
        filters,
        log,
        record_limit,
        backoff,
        gives_up,
        files,
    } = options;
    let (filters, refused): (Vec<_>, Vec<_>) = filters
        .into_iter()
        .partition(|filter| topic::check_filter(filter).is_ok());
    for filter in refused {
        log.line(&format!(
            "the client does not subscribe to {filter:?}, because MQTT does not allow it as a filter"
        ));
    }

    let mut mqtt = MqttOptions::new(client_id, address.host, address.port);
    mqtt.set_keep_alive(KEEPALIVE);
    mqtt.set_max_packet_size(MAX_INCOMING, topic::MAX_MESSAGE + PACKET_OVERHEAD);
    mqtt.set_inflight(IDENTIFIERS);
    if let Some((topic, payload)) = will {
        mqtt.set_last_will(LastWill::new(topic, payload, QoS::AtMostOnce, true));
    }
    if address.scheme == Scheme::Mqtts {
        let config = crate::tls::client_config(&files, log.clone());
        mqtt.set_transport(Transport::tls_with_config(TlsConfiguration::Rustls(
            Arc::new(config),
        )));
    }
    let (requests, eventloop) = AsyncClient::new(mqtt, QUEUE);

    let shared = Arc::new(Shared::new(Outbox::new(filters), record_limit));
    let (ends, ended) = watch::channel(());
    let (sender, events) = mpsc::unbounded_channel();
    (
        Client {
            shared: Arc::clone(&shared),
            ended,
        },
        Events(events),
        Connection {
            shared,
            eventloop,
            requests,
            queued: 0,
            failures: 0,
            gives_up,
            goodbye: None,
            events: sender,
            log,
            lines: ConnectionLog::default(),
            backoff,
            _ends: ends,
        },
    )
}

/// `rumqttc` has one limit, for an attempt to connect and for each write.
fn network(seconds: u64) -> NetworkOptions {
    let mut network = NetworkOptions::new();
    network.set_connection_timeout(seconds);
    // Without this, a press waits for the broker's acknowledgement of the
    // packet before it.
    network.set_tcp_nodelay(true);
    network
}

/// The work of the connection. Nothing connects until it runs. Dropping it
/// ends the connection with no DISCONNECT, and the broker then publishes the
/// will.
#[must_use = "nothing connects until the connection runs"]
pub struct Connection {
    shared: Arc<Shared>,
    eventloop: EventLoop,
    /// The way into `rumqttc`'s queue.
    requests: AsyncClient,
    /// How many requests `rumqttc` has not taken from its queue.
    queued: usize,
    /// How many attempts failed since the start or the last session.
    failures: usize,
    /// Set when the program ends its work at the first failure.
    gives_up: bool,
    /// Set when the DISCONNECT is on its way: when to stop waiting for the
    /// broker.
    goodbye: Option<Instant>,
    events: mpsc::UnboundedSender<Event>,
    log: Log,
    lines: ConnectionLog,
    backoff: Backoff,
    _ends: watch::Sender<()>,
}

/// Why a session, or an attempt to open one, ended.
enum End {
    Closed,
    Failed { connected: bool, reason: String },
}

/// How the wait before an attempt ended.
enum Pause {
    Over,
    /// The client was closed during the wait, or before it.
    Closing,
    /// The client was closed, and nothing is left to dial for.
    Done,
}

impl Connection {
    /// Keeps a session open until [`Client::close`]. It needs a tokio runtime
    /// with its timer and its I/O, and one thread is enough.
    pub async fn run(mut self) {
        let mut backoff = self.backoff;
        let mut wait = backoff.shortest;
        let mut closing = false;
        loop {
            let (connected, reason) = match self.session().await {
                End::Closed => return,
                End::Failed { connected, reason } => (connected, reason),
            };
            if connected {
                wait = backoff.shortest;
            }
            if let Some(line) = self.lines.failed(&reason) {
                self.log.line(&line);
            }
            match self.pause(jitter(wait), closing).await {
                Pause::Over => wait = backoff.after(wait),
                Pause::Closing => {
                    closing = true;
                    backoff = CLOSING;
                    wait = backoff.shortest;
                }
                Pause::Done => return,
            }
        }
    }

    /// Runs the connection on this thread, with a runtime of its own.
    pub fn run_blocking(self) -> std::io::Result<()> {
        block_on(self.run())
    }

    /// Waits before the next attempt. `closing` is whether an earlier wait
    /// ended with [`Pause::Closing`]. Without that, a close ends this wait at
    /// once.
    ///
    /// It borrows the connection as `mut`, because `rumqttc`'s event loop is
    /// not `Sync`, and a task that holds a shared borrow of it at an `await`
    /// cannot be spawned.
    async fn pause(&mut self, wait: Duration, closing: bool) -> Pause {
        let over = Instant::now() + wait;
        loop {
            let limit = self.shared.outbox().closing;
            if let Some(deadline) = limit {
                if self.shared.outbox().is_empty() || Instant::now() >= deadline {
                    return Pause::Done;
                }
                if !closing {
                    return Pause::Closing;
                }
            }
            tokio::select! {
                () = tokio::time::sleep_until(over) => return Pause::Over,
                () = until(limit) => {}
                () = self.shared.changed.notified() => {}
            }
        }
    }

    /// Opens one session and serves it until it ends.
    async fn session(&mut self) -> End {
        let mut connected = false;
        let last = ATTEMPT_SECONDS.len() - 1;
        let attempt = if self.gives_up {
            last
        } else {
            self.failures.min(last)
        };
        let limit = ATTEMPT_SECONDS[attempt];
        self.eventloop.set_network_options(network(limit));
        loop {
            if let Some(end) = self.send(connected) {
                return end;
            }
            let event = {
                // The poll goes on while the client sends, because a poll that
                // is dropped can lose its connect.
                let poll = pin!(self.eventloop.poll());
                let mut queue = Queue {
                    shared: &self.shared,
                    requests: &self.requests,
                    queued: &mut self.queued,
                    goodbye: &mut self.goodbye,
                };
                match queue.serve(poll, connected).await {
                    Some(event) => event,
                    None => return End::Closed,
                }
            };
            match event {
                Ok(event) => connected |= self.handle(event),
                Err(error) => {
                    self.lose(connected);
                    self.failures = match connected {
                        true => 0,
                        false => self.failures + 1,
                    };
                    if self.goodbye.is_some() {
                        return End::Closed;
                    }
                    return End::Failed {
                        connected,
                        reason: error.to_string(),
                    };
                }
            }
        }
    }

    fn send(&mut self, connected: bool) -> Option<End> {
        Queue {
            shared: &self.shared,
            requests: &self.requests,
            queued: &mut self.queued,
            goodbye: &mut self.goodbye,
        }
        .fill(connected)
        .then_some(End::Closed)
    }

    /// Applies one event of `rumqttc`. Returns whether it opened the session.
    fn handle(&mut self, event: rumqttc::Event) -> bool {
        use rumqttc::Event::{Incoming, Outgoing as Sent};
        match event {
            Incoming(Packet::ConnAck(_)) => {
                self.eventloop.set_network_options(network(WRITE_SECONDS));
                self.shared.outbox().session_started();
                if let Some(line) = self.lines.connected() {
                    self.log.line(&line);
                }
                self.tell(Event::Connected);
                return true;
            }
            Incoming(Packet::Publish(message)) => {
                let payload = Vec::from(message.payload);
                if self.shared.outbox().delivers(&message.topic, &payload) {
                    self.tell(Event::Message(Message {
                        topic: message.topic,
                        payload,
                        retained: message.retain,
                    }));
                }
            }
            Incoming(Packet::PubAck(answer)) => self.shared.outbox().acknowledged(answer.pkid),
            Incoming(Packet::SubAck(answer)) => {
                let refused: Vec<bool> = answer
                    .return_codes
                    .iter()
                    .map(|code| *code == SubscribeReasonCode::Failure)
                    .collect();
                let filters = self.shared.outbox().answered(answer.pkid, &refused);
                for filter in filters {
                    self.log.line(&format!(
                        "the broker refused the subscription to {filter:?}, so no message of it arrives"
                    ));
                }
            }
            Incoming(Packet::UnsubAck(answer)) => {
                self.shared.outbox().answered(answer.pkid, &[]);
            }
            Sent(Outgoing::Publish(packet)) => {
                self.queued = self.queued.saturating_sub(1);
                // A message at QoS 0 has no identifier.
                if packet != 0 {
                    self.shared.outbox().record_sent(packet);
                }
            }
            Sent(Outgoing::Subscribe(packet) | Outgoing::Unsubscribe(packet)) => {
                self.queued = self.queued.saturating_sub(1);
                self.shared.outbox().question_sent(packet);
            }
            _ => {}
        }
        false
    }

    /// Cleans up after a session. `rumqttc` moved what it had not sent to
    /// `pending`, and would send it in the next session. Its state can also
    /// have a packet that waits for an identifier of the old session, and
    /// with that it would send nothing in the new one.
    fn lose(&mut self, connected: bool) {
        // The broker can send messages and then close the connection, and
        // `rumqttc` reports the error first.
        for event in std::mem::take(&mut self.eventloop.state.events) {
            self.handle(event);
        }
        self.shared.outbox().session_ended();
        self.eventloop.clean();
        self.eventloop.pending.clear();
        self.eventloop.state = MqttState::new(IDENTIFIERS, false);
        self.queued = 0;
        if connected {
            self.tell(Event::Disconnected);
        }
    }

    /// A program that only sends can drop its [`Events`].
    fn tell(&self, event: Event) {
        let _ = self.events.send(event);
    }
}

/// Runs `work` on this thread, with a runtime of its own.
fn block_on(work: impl Future<Output = ()>) -> std::io::Result<()> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?;
    runtime.block_on(work);
    // Dropping the runtime would wait for a name lookup that is under way,
    // and a name server that does not answer can hold that for many seconds.
    runtime.shutdown_background();
    Ok(())
}

/// Tells everyone who waits for a receipt or for room that the connection is
/// gone.
impl Drop for Connection {
    fn drop(&mut self) {
        self.shared.room.close();
        self.shared.outbox().end();
    }
}

/// The part of a [`Connection`] that fills `rumqttc`'s queue, apart from the
/// event loop, which a poll borrows for its whole time.
struct Queue<'a> {
    shared: &'a Shared,
    requests: &'a AsyncClient,
    queued: &'a mut usize,
    goodbye: &'a mut Option<Instant>,
}

impl Queue<'_> {
    /// Waits for the next event of `rumqttc`, and sends what the program
    /// gives meanwhile. `None` when the connection has to end.
    async fn serve(
        &mut self,
        mut poll: impl Future<Output = Result<rumqttc::Event, ConnectionError>> + Unpin,
        connected: bool,
    ) -> Option<Result<rumqttc::Event, ConnectionError>> {
        loop {
            let deadline = self.goodbye.or(self.shared.outbox().closing);
            tokio::select! {
                biased;
                event = &mut poll => return Some(event),
                () = self.shared.changed.notified() => {}
                () = until(deadline) => {}
            }
            if self.fill(connected) {
                return None;
            }
        }
    }

    /// Moves requests from the outbox to `rumqttc`. Returns true when the
    /// connection has to end.
    fn fill(&mut self, connected: bool) -> bool {
        let now = Instant::now();
        if let Some(goodbye) = *self.goodbye {
            return now >= goodbye;
        }
        let mut outbox = self.shared.outbox();
        // One place stays free for the DISCONNECT.
        while *self.queued < QUEUE - 1 {
            let Some(request) = outbox.next() else {
                break;
            };
            *self.queued += 1;
            give(self.requests, request);
        }
        let Some(deadline) = outbox.closing else {
            return false;
        };
        let over = now >= deadline || outbox.is_empty();
        if over && connected {
            // The DISCONNECT is behind everything that is in the queue.
            let _ = self.requests.try_disconnect();
            *self.goodbye = Some(now + GOODBYE);
        }
        over && !connected
    }
}

/// The queue has room, and the outbox checked every topic and filter, so
/// `rumqttc` takes each request.
fn give(requests: &AsyncClient, request: Request) {
    let given = match request {
        Request::Subscribe(filters) => {
            requests.try_subscribe_many(filters.into_iter().map(|path| SubscribeFilter {
                path,
                // A message that is lost with a session is not sent again. That
                // is acceptable, because the broker sends each retained message
                // again after the next SUBSCRIBE.
                qos: QoS::AtMostOnce,
            }))
        }
        Request::Unsubscribe(topic) => requests.try_unsubscribe(topic),
        Request::Publish {
            topic,
            payload,
            retained,
            acknowledged,
        } => {
            let qos = match acknowledged {
                true => QoS::AtLeastOnce,
                false => QoS::AtMostOnce,
            };
            requests.try_publish(topic, qos, retained, payload)
        }
    };
    given.expect("rumqttc refused a request that the outbox allowed");
}

/// Waits until `deadline`, or for ever without one.
async fn until(deadline: Option<Instant>) {
    match deadline {
        Some(at) => tokio::time::sleep_until(at).await,
        None => std::future::pending().await,
    }
}

#[cfg(test)]
#[cfg(test)]
mod tests;
