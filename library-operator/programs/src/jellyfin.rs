//! The mode that keeps a person's progress the same in the store of the recorder and in a Jellyfin
//! server.
//!
//! What a person plays or marks in the cluster comes on the bus, and goes to Jellyfin as the progress
//! of the user with the person's name. What they do in Jellyfin comes as a post of its Webhook plugin,
//! and goes to the recorder on the bus.

mod api;
pub mod backfill;
mod bus;
mod date;
mod delivery;
mod echoes;
mod head_limit;
mod history;
mod index;
mod item;
mod limit;
mod listing;
mod mark_targets;
mod marks;
mod outbound;
mod plays;
mod reconcile;
mod retry;
mod server;
mod settings;
mod stop;
mod webhook;
mod work;

use std::net::{SocketAddr, TcpListener, ToSocketAddrs};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use mqtt_client::{Client, Event, Events};
use progress::topics::{EVERY, PlayKind, Topic};
use progress::{PlaybackTopics, Topics};
use tokio::runtime::{Builder, Handle};
use tokio::task::{spawn, spawn_blocking};

use bus::{Broker, Bus};
use history::History;
use limit::Limit;
use marks::Marks;
use outbound::Outbound;
use reconcile::Requests;
use settings::Settings;
use webhook::Webhook;

use crate::Program;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::log::Log;
use crate::modes::Mode;

pub const MODE: Mode = Mode {
    name: "jellyfin",
    does: "keep the progress of each person the same in the store and in Jellyfin",
    run,
};

/// How often the positions that moved, and the marks, go to Jellyfin.
const PASS: Duration = Duration::from_secs(10);

/// How long the broker may take for the last messages when the role stops.
const LAST: Duration = Duration::from_secs(10);

/// The role without its sockets.
struct Role {
    topics: Topics,
    playback: PlaybackTopics,
    out: Arc<Outbound>,
    marks: Marks,
    webhook: Arc<Webhook>,
    history: History,
    requests: Requests,
}

impl Role {
    fn new(
        topics: Topics,
        playback: PlaybackTopics,
        out: Arc<Outbound>,
        bus: Arc<dyn Bus>,
    ) -> Self {
        let webhook = Webhook::new(Arc::clone(&out), Arc::clone(&bus), topics.clone());
        Role {
            marks: Marks::new(Arc::clone(&out), Arc::clone(&bus), topics.clone()),
            webhook: Arc::new(webhook),
            history: History::of_the_role(Arc::clone(&out), bus, topics.clone()),
            requests: Requests::default(),
            topics,
            playback,
            out,
        }
    }

    /// Returns the filters of the messages that the role takes.
    fn filters(&self) -> [String; 7] {
        let Role {
            topics, playback, ..
        } = self;
        [
            playback.status(EVERY),
            topics.audience(EVERY),
            topics.last_status(EVERY),
            topics.recorded(EVERY),
            topics.mark_sent(EVERY),
            topics.mark(EVERY),
            topics.availability(),
        ]
    }

    fn receive(&self, topic: &str, payload: &[u8]) {
        let limit = Limit::of_one_event(&self.out.clock);
        if let Some(play) = self.playback.read_status(topic) {
            return self.out.status(play, payload);
        }
        if let Some(Topic::Play { name, kind }) = self.topics.read(topic) {
            return match kind {
                PlayKind::Audience => self.out.audience(name, payload, &limit),
                PlayKind::Recorded => self.out.recorded(name, payload, &limit),
                PlayKind::Final => self.out.last_status(name, payload, &limit),
                PlayKind::Mark => self.marks.receive(name, payload),
                PlayKind::MarkSent => self.marks.receive_sent(name, payload),
                PlayKind::Outside => {}
            };
        }
        // The broker keeps the word, so the first subscription has it. A start of the role or of
        // the recorder is one reading.
        if topic == self.topics.availability() && payload == b"online" {
            self.requests.ask();
        }
    }

    fn pass(&self, limit: &Limit) {
        self.out.write_all(limit);
        self.marks.send_all(limit);
    }

    /// Takes the messages of the bus one after the other, until the connection ends or the role
    /// stops.
    fn listen(&self, mut events: Events, is_stopping: &AtomicBool) {
        while let Some(event) = events.blocking_recv() {
            if is_stopping.load(Ordering::Relaxed) {
                return;
            }
            match event {
                Event::Connected => self.marks.connected(),
                Event::Message(message) => self.receive(&message.topic, &message.payload),
                Event::Disconnected => {}
            }
        }
    }

    /// Makes the passes until the end, and then ends the readings.
    fn write(&self, clock: &Clock, ending: &Ending) {
        let limit = Limit::until_the_end(clock, ending);
        let mut next = PASS;
        while clock.wait(ending, next).is_ok() {
            let began = clock.running();
            self.pass(&limit);
            next = PASS.saturating_sub(clock.running() - began);
        }
        self.requests.end();
    }

    fn reconcile(&self, clock: &Clock, ending: &Ending) {
        let limit = Limit::until_the_end(clock, ending);
        let pause = |time| {
            let _ = clock.wait(ending, time);
        };
        reconcile::run(&self.history, &self.out.log, &self.requests, &limit, &pause);
    }
}

fn run(program: &Program) -> Result<(), String> {
    let settings = Settings::read(program)?;
    program.log.line(&format!(
        "carrying the progress of {} to {}",
        settings.namespace, settings.address
    ));
    // A server that can't listen ends the role. Jellyfin would post each event to nobody.
    let addresses = settings
        .listen
        .iter()
        .filter_map(|address| address.to_socket_addrs().ok());
    let addresses: Vec<SocketAddr> = addresses.flatten().collect();
    let listener = TcpListener::bind(&addresses[..]).map_err(stopped)?;
    run_on(program, &settings, listener)
}

fn run_on(program: &Program, settings: &Settings, listener: TcpListener) -> Result<(), String> {
    let runtime = Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|error| error.to_string())?;
    let done = runtime.block_on(carry(program, settings, listener));
    runtime.shutdown_background();
    done
}

fn stopped(error: std::io::Error) -> String {
    format!("the webhook server stopped: {error}")
}

/// Runs the role until the end. The server is up before the first reading of Jellyfin, so what a
/// person does during the reading comes as a post.
async fn carry(
    program: &Program,
    settings: &Settings,
    listener: TcpListener,
) -> Result<(), String> {
    listener.set_nonblocking(true).map_err(stopped)?;
    let listener = tokio::net::TcpListener::from_std(listener).map_err(stopped)?;
    let (topics, playback) = (settings.topics.clone(), settings.playback.clone());
    let options = settings.bus(MODE.name, program)?;
    let (client, events, connection) = mqtt_client::open(options);
    let bus = Arc::new(Broker::new(client.clone(), Handle::current()));
    let role = Arc::new(Role::new(topics, playback, settings.outbound(program), bus));
    for filter in role.filters() {
        client
            .subscribe(&filter)
            .map_err(|error| error.to_string())?;
    }
    spawn(connection.run());

    let is_stopping = Arc::new(AtomicBool::new(false));
    let listening = {
        let (role, is_stopping) = (Arc::clone(&role), Arc::clone(&is_stopping));
        spawn_blocking(move || role.listen(events, &is_stopping))
    };
    let webhook = Arc::clone(&role.webhook);
    let work = work(role, program.clock.clone(), program.ending.clone());
    server::serve(webhook, program.log.clone(), listener, work).await;

    // The message that the role is at is the last one. The broker keeps the others for the next
    // pod.
    is_stopping.store(true, Ordering::Relaxed);
    close(&client, &program.log).await;
    listening.await.map_err(|error| error.to_string())
}

/// Reads the index, and then makes the passes and the readings until the end.
async fn work(role: Arc<Role>, clock: Clock, ending: Ending) {
    let begin = |run: fn(&Role, &Clock, &Ending)| {
        let (role, clock, ending) = (Arc::clone(&role), clock.clone(), ending.clone());
        spawn_blocking(move || run(&role, &clock, &ending))
    };
    let prime = |role: &Role, clock: &Clock, ending: &Ending| {
        role.out.index.prime(&Limit::until_the_end(clock, ending));
    };
    drop(begin(prime).await);
    let (writes, readings) = (begin(Role::write), begin(Role::reconcile));
    drop(writes.await);
    drop(readings.await);
}

async fn close(client: &Client, log: &Log) {
    if let Err(undelivered) = client.close(LAST).await {
        log.line(&format!("leaving the broker: {undelivered}"));
    }
}

#[cfg(test)]
mod tests;
