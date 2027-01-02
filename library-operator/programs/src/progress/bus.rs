//! The recorder on the bus, from its start to its end.

use std::future::pending;
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::time::Duration;

use mqtt_client::{Client, Event, Events, Options};
use progress::{Message, StoreReport};
use sqlite_client::{Stop, Store};
use tokio::runtime::{Builder, Runtime};
use tokio::time::{sleep, timeout};

use super::attempts::Attempts;
use super::history::History;
use super::recorder::{Answer, LIMIT, Recorder};
use super::{MODE, Settings, start, totals};
use crate::Program;
use crate::catalog::stop_at;
use crate::ending::Ended;

/// How long an answer waits while the broker takes no more.
const ROOM: Duration = Duration::from_secs(10);

/// How long the last messages have at the end.
const GOODBYE: Duration = Duration::from_secs(5);

/// The threads of the recorder keep little on their stacks.
const STACK: usize = 256 * 1024;

const ONLINE: &str = "online";
const OFFLINE: &str = "offline";

/// Records until the end of the program.
pub fn serve(program: &Program, settings: &Settings) -> Result<(), String> {
    let stop = stop_at(&program.ending)?;
    // SQLite blocks the thread of this runtime, so the connection has a thread of its own and can
    // answer the broker in the meantime.
    let runtime = Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|error| format!("could not start the runtime: {error}"))?;
    let log = program.log.clone();
    let options = Options::new(
        &settings.broker,
        mqtt_client::client_id(MODE.name, &settings.namespace, &settings.catalog),
    )
    .map_err(|error| error.to_string())?
    .will(settings.topics.availability(), OFFLINE)
    .log(move |line| log.line(line));
    let (client, mut events, connection) = mqtt_client::open(options);
    let log = program.log.clone();
    let connection = thread("bus", move || {
        if let Err(error) = connection.run_blocking() {
            log.line(&format!(
                "could not run the connection to the broker: {error}"
            ));
        }
    })?;

    let recorded = match begin(program, settings, &client, &stop) {
        Ok(store) => record(
            program,
            settings,
            &client,
            &mut events,
            &stop,
            store,
            &runtime,
        ),
        Err(Ended) => Ok(()),
    };

    runtime.block_on(async {
        publish(
            program,
            &client,
            Answer {
                topic: settings.topics.availability(),
                payload: OFFLINE.into(),
            },
        )
        .await;
        if let Err(error) = client.close(GOODBYE).await {
            program
                .log
                .line(&format!("ended before the broker had everything: {error}"));
        }
    });
    let _ = connection.join();
    recorded
}

fn thread(
    name: &str,
    work: impl FnOnce() + Send + 'static,
) -> Result<std::thread::JoinHandle<()>, String> {
    std::thread::Builder::new()
        .name(name.to_owned())
        .stack_size(STACK)
        .spawn(work)
        .map_err(|error| format!("could not start the thread {name}: {error}"))
}

// Gets the store, and then listens to every topic and says that the recorder is there. The jellyfin
// role reads all positions again when it reads that.
fn begin(
    program: &Program,
    settings: &Settings,
    client: &Client,
    stop: &Stop,
) -> Result<Store, Ended> {
    let report = |waits_for_import| {
        let report = StoreReport {
            database: settings.database.clone(),
            waits_for_import,
        };
        state(program, client, &settings.topics.store(), report.payload());
    };
    let store = start::open(program, settings, stop)?;
    if settings.waits_for_import {
        start::wait_for_import(program, settings, &store, stop, || report(true))?;
    }
    report(false);
    for filter in Recorder::filters(&settings.topics, &settings.playback) {
        if let Err(error) = client.subscribe(&filter) {
            program
                .log
                .line(&format!("could not subscribe to {filter}: {error}"));
        }
    }
    state(
        program,
        client,
        &settings.topics.availability(),
        ONLINE.into(),
    );
    Ok(store)
}

fn record(
    program: &Program,
    settings: &Settings,
    client: &Client,
    events: &mut Events,
    stop: &Stop,
    store: Store,
    runtime: &Runtime,
) -> Result<(), String> {
    let counting = {
        let (store, log, clock) = (store.clone(), program.log.clone(), program.clock.clone());
        let (ending, stop) = (program.ending.clone(), stop.clone());
        let (client, topic) = (client.clone(), settings.topics.totals());
        thread("totals", move || {
            let publish = |payload| {
                if let Err(error) = client.state(&topic, payload) {
                    log.line(&format!("could not publish on {topic}: {error}"));
                }
            };
            let _ = totals::follow(&store, &log, &clock, &ending, &stop, publish);
        })?
    };
    let mut recorder = Recorder {
        namespace: settings.namespace.clone(),
        topics: settings.topics.clone(),
        playback: settings.playback.clone(),
        history: History { store },
        log: program.log.clone(),
        clock: program.clock.clone(),
        stop: stop.clone(),
        limit: LIMIT,
        attempts: Attempts::default(),
        clears: Default::default(),
    };
    let recorded = runtime.block_on(until_the_end(program, client, events, &mut recorder));
    // Without the end, it stopped on a failure, and the process ends with the thread.
    if recorded.is_ok() {
        let _ = counting.join();
    }
    recorded
}

async fn until_the_end(
    program: &Program,
    client: &Client,
    events: &mut Events,
    recorder: &mut Recorder,
) -> Result<(), String> {
    // The end is a socket that becomes readable, and nobody reads from it.
    let ending = program
        .ending
        .as_fd()
        .try_clone_to_owned()
        .map(UnixStream::from)
        .and_then(|ending| {
            ending.set_nonblocking(true)?;
            tokio::net::UnixStream::from_std(ending)
        })
        .map_err(|error| format!("could not wait for the end: {error}"))?;
    loop {
        let clear = recorder.next_clear().map(|at| {
            at.duration_since(program.clock.now())
                .unwrap_or(Duration::ZERO)
        });
        let clear = async {
            match clear {
                Some(time) => sleep(time).await,
                None => pending().await,
            }
        };
        let answers = tokio::select! {
            biased;
            _ = ending.readable() => return Ok(()),
            event = events.recv() => match event {
                Some(Event::Message(message)) => {
                    recorder.receive(&message.topic, &message.payload).into_iter().collect()
                }
                Some(Event::Connected | Event::Disconnected) => Vec::new(),
                None => return Err("the connection to the broker ended".to_owned()),
            },
            () = clear => recorder.clear_marks(),
        };
        for answer in answers {
            publish(program, client, answer).await;
        }
    }
}

// Publishes a message that the recorder sends once. The operator keeps a Play until it reads that the
// row has ended, so the client keeps the message until the broker has it.
async fn publish(program: &Program, client: &Client, answer: Answer) {
    let sent = timeout(ROOM, client.record(&answer.topic, answer.payload)).await;
    let error = match sent {
        Ok(Ok(_)) => return,
        Ok(Err(error)) => error.to_string(),
        Err(_) => "the broker took nothing for 10 seconds".to_owned(),
    };
    program
        .log
        .line(&format!("could not publish on {}: {error}", answer.topic));
}

fn state(program: &Program, client: &Client, topic: &str, payload: Vec<u8>) {
    if let Err(error) = client.state(topic, payload) {
        program
            .log
            .line(&format!("could not publish on {topic}: {error}"));
    }
}
