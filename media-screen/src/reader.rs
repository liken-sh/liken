//! The bus connection of a screen client. The reader thread runs the
//! connection, which `mqtt-client` opens, and passes each message to the
//! [`Screen`] rules. The clock thread fires the rules' timers: the fade
//! timer that puts the screen to sleep and the off timer that requests the
//! panel off. Both threads publish what the rules produce on the same
//! connection.
//!
//! A client keeps a [`Reader`], calls [`Bus::drain`] each time its loop
//! wakes, and draws the [`Moment`]s it returns. The client opens no
//! connection and does not need this crate's topic names.

use std::sync::mpsc;
use std::sync::{Arc, Mutex, Weak};
use std::time::Instant;

// `mqtt-client`'s `Client` is renamed so that it is not mistaken for the
// client program that uses this crate.
use mqtt_client::{Client as Broker, Event, Events, Options, Refused};
use tokio::sync::oneshot;

use crate::screen::{Effect, Moment, Publish, Screen};
use crate::wiring::{self, Wiring};

mod alarm;

use alarm::Alarm;

/// A function that wakes the client's event loop. It can be called from any
/// thread.
pub type Waker = Arc<dyn Fn() + Send + Sync>;

/// What a client needs from the bus. A client's tests can supply their own
/// implementation, which feeds in real moments and records the requests
/// without a socket.
pub trait Bus: std::fmt::Debug {
    /// Returns the moments that arrived since the last call. It never
    /// blocks.
    fn drain(&self) -> Vec<Moment>;

    /// Puts the screen to sleep, for a client that handles key presses
    /// itself. The idle screen calls it on a back press. A client with
    /// nested screens calls it only on a back press at its top screen,
    /// because only the client can tell whether back has a screen to return
    /// to.
    fn sleep(&self);

    /// Publishes something that matters only now, such as the request for a
    /// `Play`. The broker does not retain it. While there is no session it is
    /// refused, and nothing sends it later.
    ///
    /// This and the two calls below send on this crate's connection, so a
    /// client that publishes on topics of its own opens no second connection
    /// with a second client identifier. The [`Screen`] rules ignore those
    /// topics. Messages on one reach the client only when the client passed
    /// the topic to [`Reader::open`].
    fn event(&self, topic: &str, payload: Vec<u8>) -> Result<(), Refused>;

    /// Publishes the present value of a topic, retained. Each later session
    /// sends the last value again.
    fn state(&self, topic: &str, payload: Vec<u8>);

    /// Publishes something that must arrive, such as a mark that a person
    /// set, retained. It waits while there is no session, and goes out until
    /// the broker acknowledges it. So the broker can get it twice.
    fn record(&self, topic: &str, payload: Vec<u8>);

    /// Registers a function that the threads call after they send moments,
    /// so the client draws a key press on its next frame. Without a waker, a
    /// moment waits in the channel until the client's loop wakes on its own.
    fn wake_on_delivery(&self, wake: Waker);
}

/// The client registers its waker after the threads start, so the threads
/// read it from here each time they send moments.
type SharedWaker = Arc<Mutex<Option<Waker>>>;

/// The client's handle to the bus connection. Dropping it ends both
/// threads.
pub struct Reader {
    moments: mpsc::Receiver<Moment>,
    /// The only strong reference to the rules. The threads hold `Weak` ones
    /// and end when they can no longer upgrade them.
    screen: Arc<Mutex<Screen>>,
    threads: Threads,
    /// Nothing is sent on it. Its drop ends the connection.
    _open: oneshot::Sender<()>,
}

impl std::fmt::Debug for Reader {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Reader").finish_non_exhaustive()
    }
}

impl Reader {
    /// Connects to the broker in `wiring` and subscribes. It returns `None`
    /// when `wiring` has no broker address, when the address is not one that
    /// `mqtt-client` reads, when there is no topic to subscribe to, or when
    /// a thread fails to start. A client with no reader runs on a
    /// workstation with only its built-in content.
    ///
    /// For an `mqtts://` address, the client presents the certificate and
    /// checks the broker against the CA at the paths where a pod mounts them,
    /// which the `README.md` of `mqtt-client` gives.
    ///
    /// Build `client_id` with [`client_id`], because a broker closes the
    /// older connection when two connections use one identifier.
    ///
    /// # Panics
    ///
    /// When `wiring` has a broker address and topics, and no namespace.
    ///
    /// The reader subscribes to `client_topics` in each session, beside the
    /// screen's own topics, and each message on one arrives as a
    /// [`Moment::Message`]. A client that passes one of its own topics gets a
    /// reader even when `wiring` has no topics.
    pub fn open(wiring: &Wiring, client_id: &str, client_topics: &[String]) -> Option<Self> {
        Self::connect(wiring, client_id, client_topics, |options| options)
    }

    /// `adjust` lets a test shorten the wait before a reconnect.
    fn connect(
        wiring: &Wiring,
        client_id: &str,
        client_topics: &[String],
        adjust: impl FnOnce(Options) -> Options,
    ) -> Option<Self> {
        let screen = Screen::new(wiring).reading(client_topics);
        if wiring.bus_address.trim().is_empty() {
            return None;
        }
        let options = Options::new(&wiring.bus_address, client_id)
            .inspect_err(|error| {
                eprintln!(
                    "media-screen: the screen does not connect to the bus: reading {}: {error}",
                    wiring::BUS_ADDRESS
                )
            })
            .ok()?;
        if screen.filters().is_empty() {
            return None;
        }
        // Without the namespace, two screens of one name in two namespaces
        // would connect with one identifier and close each other's session
        // about once a second. A screen that runs with no bus looks like a
        // working screen that ignores its remote, so the process stops,
        // and the message is in the container's log.
        assert!(
            !wiring.namespace.trim().is_empty(),
            "media-screen: {} is not set, and the client identifier on the bus needs the pod's namespace. \
             Set {} from the downward API field metadata.namespace in the screen's container",
            wiring::NAMESPACE,
            wiring::NAMESPACE,
        );

        let options = options
            .subscribe(screen.filters())
            .log(|line| eprintln!("media-screen: {line}"));
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .inspect_err(|error| {
                eprintln!("media-screen: starting the runtime of the bus connection: {error}")
            })
            .ok()?;
        let (client, events, connection) = mqtt_client::open(adjust(options));
        // `media_bus_connected` reads 0 until the first session connects. The
        // metric is absent when `open` returned `None` before this line:
        // the broker address is unset or does not parse, or there is no
        // topic to subscribe to.
        crate::metrics::bus_connected(false);

        let (sender, moments) = mpsc::channel();
        let screen = Arc::new(Mutex::new(screen));
        let threads = Threads {
            screen: Arc::downgrade(&screen),
            client,
            sender,
            waker: Arc::default(),
            alarm: Arc::default(),
        };

        let (open, closed) = oneshot::channel();
        let reading = threads.clone();
        spawn("media-bus", move || {
            runtime.block_on(async {
                tokio::select! {
                    () = connection.run() => {}
                    () = read(&reading, events) => {}
                    _ = closed => {}
                }
            });
        })?;
        let ticking = threads.clone();
        spawn("media-clock", move || clock(&ticking))?;

        Some(Self {
            moments,
            screen,
            threads,
            _open: open,
        })
    }
}

impl Bus for Reader {
    fn drain(&self) -> Vec<Moment> {
        self.moments.try_iter().collect()
    }

    /// The resulting [`Moment::Sleep`] comes back through [`Bus::drain`] like
    /// every other moment, so the client handles one stream.
    fn sleep(&self) {
        let effects = run_rule(&self.screen, &self.threads.alarm, |screen| {
            screen.sleep(Instant::now())
        });
        perform(&self.threads, effects);
    }

    fn event(&self, topic: &str, payload: Vec<u8>) -> Result<(), Refused> {
        self.threads.client.event(topic, payload)
    }

    fn state(&self, topic: &str, payload: Vec<u8>) {
        sent(self.threads.client.state(topic, payload));
    }

    fn record(&self, topic: &str, payload: Vec<u8>) {
        // The record goes out whether or not somebody waits for its receipt.
        sent(self.threads.client.try_record(topic, payload).map(drop));
    }

    fn wake_on_delivery(&self, wake: Waker) {
        *self
            .threads
            .waker
            .lock()
            .expect("the waker lock is poisoned") = Some(wake);
    }
}

/// The reader thread ends when `_open` drops. The clock thread can be waiting
/// with no timeout, so the drop closes the alarm to wake it.
impl Drop for Reader {
    fn drop(&mut self) {
        self.threads.alarm.close();
    }
}

/// The state that the reader thread and the clock thread share.
#[derive(Clone)]
struct Threads {
    screen: Weak<Mutex<Screen>>,
    client: Broker,
    sender: mpsc::Sender<Moment>,
    waker: SharedWaker,
    alarm: Arc<Alarm>,
}

impl Threads {
    fn screen(&self) -> Option<Arc<Mutex<Screen>>> {
        self.screen.upgrade()
    }
}

/// Starts a named thread. A failure is logged, because the client then
/// gets no reader and runs without the bus until the pod restarts.
fn spawn(name: &str, body: impl FnOnce() + Send + 'static) -> Option<()> {
    std::thread::Builder::new()
        .name(name.into())
        .spawn(body)
        .inspect_err(|error| eprintln!("media-screen: starting the {name} thread: {error}"))
        .ok()
        .map(|_| ())
}

/// The reader thread's loop, beside the connection that it reads.
async fn read(threads: &Threads, mut events: Events) {
    while let Some(event) = events.recv().await {
        if !receive(threads, event) {
            return;
        }
    }
}

/// Passes one event of the connection through the rules, and only the
/// moments that they produce reach the client. Returns false when the client
/// dropped its reader, and the calling thread then ends.
fn receive(threads: &Threads, event: Event) -> bool {
    let Some(screen) = threads.screen() else {
        return false;
    };
    let effects = match event {
        Event::Connected => {
            crate::metrics::bus_connected(true);
            run_rule(&screen, &threads.alarm, Screen::connected)
        }
        Event::Message(message) => run_rule(&screen, &threads.alarm, |screen| {
            screen.deliver(
                &message.topic,
                &message.payload,
                message.retained,
                Instant::now(),
            )
        }),
        Event::Disconnected => {
            crate::metrics::bus_connected(false);
            Vec::new()
        }
    };
    perform(threads, effects)
}

/// The clock thread's loop. It sleeps until the next timer's deadline, or
/// with no timeout while no timer is armed, so an idle screen does not wake
/// it. A thread that arms a timer or moves one earlier signals the alarm, and
/// the clock reads the deadline again.
fn clock(threads: &Threads) {
    loop {
        let Some(screen) = threads.screen() else {
            return;
        };
        let signals = threads.alarm.signal_count();
        let deadline = screen
            .lock()
            .expect("the screen lock is poisoned")
            .next_deadline();
        // Drop the strong reference before waiting, or the rules stay alive
        // after the client drops its reader.
        drop(screen);
        if !threads.alarm.wait(signals, deadline) {
            return;
        }

        let Some(screen) = threads.screen() else {
            return;
        };
        let effects = run_rule(&screen, &threads.alarm, |screen| {
            screen.tick(Instant::now())
        });
        if !perform(threads, effects) {
            return;
        }
    }
}

/// Runs `rule` under the lock, and logs the lines it produced before the
/// lock is released, so the lines of both threads appear in the order the
/// rules ran.
///
/// When the next deadline moves earlier, `run_rule` signals the alarm so the
/// clock waits for the new deadline. A deadline that moves later needs no
/// signal, because the clock wakes at the earlier one, finds nothing due, and
/// waits again.
fn run_rule(
    screen: &Mutex<Screen>,
    alarm: &Alarm,
    rule: impl FnOnce(&mut Screen) -> Vec<Effect>,
) -> Vec<Effect> {
    let mut screen = screen.lock().expect("the screen lock is poisoned");
    let before = screen.next_deadline();
    let effects = rule(&mut screen);
    for line in screen.take_lines() {
        eprintln!("media-screen: {line}");
    }
    let earlier = screen
        .next_deadline()
        .is_some_and(|at| before.is_none_or(|then| at < then));
    drop(screen);
    if earlier {
        alarm.signal();
    }
    effects
}

/// Sends each moment to the client and queues each publish. Then, when any
/// moment was sent, it calls the client's waker once, so the client handles
/// all the moments of one rule on one wake. It returns false when the client
/// dropped its receiver, and the calling thread then ends.
fn perform(threads: &Threads, effects: Vec<Effect>) -> bool {
    let mut sent_moment = false;
    for effect in effects {
        match effect {
            Effect::Moment(moment) => {
                if threads.sender.send(moment).is_err() {
                    return false;
                }
                sent_moment = true;
            }
            Effect::Publish(publish) => send(&threads.client, publish),
        }
    }
    if sent_moment
        && let Some(wake) = threads
            .waker
            .lock()
            .expect("the waker lock is poisoned")
            .as_ref()
    {
        wake();
    }
    true
}

/// Sends one publish of the rules. What the rules retain is the present value
/// of its topic, and the rest matters only now.
fn send(client: &Broker, publish: Publish) {
    sent(match publish.retained {
        true => client.state(&publish.topic, publish.payload),
        false => client.event(&publish.topic, publish.payload),
    });
}

fn sent(result: Result<(), Refused>) {
    if let Err(error) = result {
        eprintln!("media-screen: publishing to the bus: {error}");
    }
}

/// Builds the MQTT client identifier from `prefix`, the client's own name,
/// the pod's namespace in `POD_NAMESPACE`, and `hostname`, which in a pod is
/// the pod's name, as in `idle-screen/den/tv-idle`. So each pod connects
/// under its own identifier. [`mqtt_client::client_id`] gives the form.
pub fn client_id(prefix: &str, hostname: &str) -> String {
    let namespace = std::env::var(wiring::NAMESPACE).unwrap_or_default();
    mqtt_client::client_id(prefix, &namespace, hostname)
}

/// Reads the host name from `/etc/hostname`, or returns an empty string when
/// the file is missing. In a pod it is the pod's name.
pub fn hostname() -> String {
    std::fs::read_to_string("/etc/hostname").unwrap_or_default()
}

#[cfg(test)]
mod tests;
