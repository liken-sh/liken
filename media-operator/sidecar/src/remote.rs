//! The program of a `Remote`'s pod. It reads the input nodes of a controller, translates
//! each event with the key table that the operator publishes, and publishes the key. The
//! pod has no credentials of the Kubernetes API.
//!
//! The pod goes on while the controller sleeps, so the first press after it wakes reaches
//! the bus. It says nothing about the link, because the `Peripheral` of
//! bluetooth-operator has that.

mod discovery;
mod key_names;
mod keys;
mod names;
mod nodes;
mod table;
mod translator;

use std::future::poll_fn;
use std::path::Path;
use std::process::ExitCode;
use std::task::Poll;
use std::time::{Duration, Instant};

use evdev::{Record, Records};
use mqtt_client::{Client, Event, Events, Options, Refused};
use tokio::signal::unix::{SignalKind, signal};
use tokio::time::{sleep, sleep_until};

use crate::{logline, topics};
use keys::Key;
use nodes::{About, Declared, Node, Scan};
use translator::Translator;

/// The time between two looks for the nodes while there are none. The nodes are in the
/// container from its start, and nothing in `/dev/input` changes when one of them works
/// again. What changes is the device of the kernel behind it: when bluetooth-operator
/// starts again, a node fails until the device with its number is back. A look opens a
/// few files, and there is none while the program reads the controller.
const LOOK_AGAIN: Duration = Duration::from_secs(2);

pub async fn run() -> ExitCode {
    // The kernel drops a signal to the first process of a container that has no handler for
    // it, so these come before everything else.
    let signals = (
        signal(SignalKind::terminate()),
        signal(SignalKind::interrupt()),
    );
    let (Ok(mut terminate), Ok(mut interrupt)) = signals else {
        eprintln!("remote: installing the handlers of the signals");
        return ExitCode::FAILURE;
    };
    let settings = match Settings::of(|name| std::env::var(name).unwrap_or_default()) {
        Ok(settings) => settings,
        Err(problem) => {
            eprintln!("remote: {problem}");
            return ExitCode::FAILURE;
        }
    };
    let Settings {
        topics,
        options,
        connected,
        discovery,
    } = settings;
    let options = options.log(|line| eprintln!("bus: {line}"));
    let (client, events, connection) = mqtt_client::open(options);
    let open = move || nodes::scan(Path::new(evdev::DIRECTORY), discovery);
    let reader = Reader {
        translator: translator(&client, topics, discovery, logline::write),
        client,
        events,
        connected,
        verdicts: Vec::new(),
        open,
    };
    // The program ends without a goodbye to the broker, which then publishes the will, and
    // the controller is offline.
    tokio::select! {
        biased;
        _ = terminate.recv() => {}
        _ = interrupt.recv() => {}
        () = connection.run() => {}
        () = reader.run() => {}
    }
    ExitCode::SUCCESS
}

struct Settings {
    topics: topics::Remote,
    options: Options,
    /// The line of the log at each connect.
    connected: String,
    discovery: bool,
}

impl Settings {
    /// The operator sets the variables in the pod of each `Remote`.
    fn of(variable: impl Fn(&str) -> String) -> Result<Self, String> {
        const NAMESPACE: &str = "MEDIA_REMOTE_NAMESPACE";
        const NAME: &str = "MEDIA_REMOTE_NAME";
        const ADDRESS: &str = "MEDIA_BUS_ADDRESS";
        let [namespace, name, address] = [NAMESPACE, NAME, ADDRESS].map(&variable);
        if namespace.is_empty() || name.is_empty() || address.is_empty() {
            return Err(format!(
                "{NAMESPACE}, {NAME}, and {ADDRESS} must all be set. The operator sets them in every Remote pod"
            ));
        }
        let base = match variable("MEDIA_TOPIC_BASE") {
            base if base.is_empty() => topics::DEFAULT_BASE.to_string(),
            base => base,
        };
        let topics = topics::remote(&base, &namespace, &name);
        let id = mqtt_client::client_id("remote", &namespace, &name);
        let connected = format!("bus: connected to {address} as {id:?}");
        let options = Options::new(&address, id)
            .map_err(|error| format!("reading {ADDRESS}: {error}"))?
            .will(&topics.availability, "offline")
            .subscribe([&topics.keys]);
        Ok(Self {
            topics,
            options,
            connected,
            discovery: variable("MEDIA_REMOTE_DISCOVERY") == "true",
        })
    }
}

/// Publishes each key as an event of the bus. It is not retained, and the client keeps none
/// that it can't send now: an old press must not act later.
fn translator<Log: Fn(&str)>(
    client: &Client,
    topics: topics::Remote,
    discovery: bool,
    log: Log,
) -> Translator<impl Fn(&Key) -> Result<(), Refused> + use<Log>, Log> {
    let (client, topic) = (client.clone(), topics.events.clone());
    let send = move |key: &Key| {
        let payload = serde_json::to_vec(key).unwrap_or_default();
        client.event(&topic, payload)
    };
    Translator::new(topics, discovery, send, log)
}

struct Reader<Open, Send, Log> {
    translator: Translator<Send, Log>,
    client: Client,
    events: Events,
    connected: String,
    /// What the last look at the nodes had for the log.
    verdicts: Vec<String>,
    open: Open,
}

impl<Open, Send, Log> Reader<Open, Send, Log>
where
    Open: Fn() -> Scan,
    Send: Fn(&Key) -> Result<(), Refused>,
    Log: Fn(&str),
{
    /// Reads the controller for as long as it is polled.
    async fn run(mut self) {
        self.state(&self.translator.topics.availability, "online");
        self.state(&self.translator.topics.codes, "");
        loop {
            let nodes = self.find().await;
            self.serve(nodes).await;
        }
    }

    /// The client publishes the last state again at each connect, because a broker that
    /// started again can have lost it.
    fn state(&self, topic: &str, payload: impl Into<Vec<u8>>) {
        if let Err(error) = self.client.state(topic, payload) {
            eprintln!("remote: publishing to {topic}: {error}");
        }
    }

    /// Looks for the nodes until there are some.
    async fn find(&mut self) -> Vec<Node> {
        loop {
            let nodes = self.look();
            if !nodes.is_empty() {
                return nodes;
            }
            let again = sleep(LOOK_AGAIN);
            tokio::pin!(again);
            loop {
                tokio::select! {
                    event = self.events.recv() => self.hear(event),
                    () = &mut again => break,
                }
            }
        }
    }

    /// Writes what it found when that is not what it found before.
    fn look(&mut self) -> Vec<Node> {
        let scan = (self.open)();
        for problem in scan.problems {
            self.translator.log(&format!("remote: {problem}"));
        }
        if scan.verdicts != self.verdicts {
            for verdict in &scan.verdicts {
                self.translator.log(&format!("remote: {verdict}"));
            }
            self.verdicts = scan.verdicts;
        }
        scan.nodes
    }

    /// Takes what the bus says. The only message is a new key table.
    fn hear(&mut self, event: Option<Event>) {
        match event {
            Some(Event::Message(message)) => self.translator.replace_table(&message.payload),
            Some(Event::Connected) => eprintln!("{}", self.connected),
            Some(Event::Disconnected) | None => {}
        }
    }

    /// Publishes the keys of the controller until one of its nodes closes.
    async fn serve(&mut self, nodes: Vec<Node>) {
        let (about, mut records): (Vec<About>, Vec<_>) = nodes
            .into_iter()
            .map(|node| (node.about, Records::of(node.events)))
            .unzip();
        let declared = Declared::of(&about);
        let labels: Vec<&str> = about.iter().map(|about| about.label.as_str()).collect();
        let labels = labels.join(", ");
        let count = declared.count();
        self.translator.log(&format!(
            "remote: controller connected on {labels}: {count}"
        ));
        let codes = serde_json::to_string(&declared).unwrap_or_default();
        self.state(&self.translator.topics.codes, codes);

        loop {
            let repeat = self.translator.next_repeat();
            // An event comes before a repeat, because it can be the release.
            tokio::select! {
                biased;
                event = self.events.recv() => self.hear(event),
                record = next(&mut records) => match record {
                    Some((node, event)) => self.translator.take(&about[node].label, &event, Instant::now()),
                    None => break,
                },
                () = at(repeat) => self.translator.repeat(Instant::now()),
            }
        }

        self.translator.let_go();
        self.state(&self.translator.topics.codes, "");
        self.translator.log(&format!(
            "remote: controller disconnected from {labels}: its input nodes closed"
        ));
    }
}

/// The next event of any node, or `None` when a node is gone. The events of the other nodes
/// that are there already come before that.
async fn next<Stream>(nodes: &mut [Records<Stream>]) -> Option<(usize, Record)>
where
    Stream: tokio::io::AsyncRead + Unpin,
{
    poll_fn(|context| {
        let mut is_gone = false;
        for (at, node) in nodes.iter_mut().enumerate() {
            match node.poll_next(context) {
                Poll::Ready(Ok(record)) => return Poll::Ready(Some((at, record))),
                Poll::Ready(Err(_)) => is_gone = true,
                Poll::Pending => {}
            }
        }
        if is_gone {
            Poll::Ready(None)
        } else {
            Poll::Pending
        }
    })
    .await
}

async fn at(time: Option<Instant>) {
    match time {
        Some(time) => sleep_until(time.into()).await,
        None => std::future::pending().await,
    }
}

#[cfg(test)]
mod tests;
