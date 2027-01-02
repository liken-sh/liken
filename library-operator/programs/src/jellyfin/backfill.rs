//! The mode that sends everything Jellyfin has to the recorder once. The operator runs it as a Job.
//! A Job that fails runs again, and the recorder drops each play that it has already.

use std::sync::Arc;
use std::time::Duration;

use mqtt_client::{Event, Events};
use tokio::runtime::{Builder, Handle};
use tokio::task::{spawn, spawn_blocking};

use super::bus::Broker;
use super::history::{Counts, History, Left, Whose};
use super::limit::Limit;
use super::settings::Settings;
use crate::Program;
use crate::modes::Mode;
use crate::stop;

pub const MODE: Mode = Mode {
    name: "jellyfin-backfill",
    does: "send the progress that Jellyfin has to the recorder, once",
    run,
};

/// How long the broker may take to answer. Then the Job fails, and Kubernetes runs it again.
const CONNECT: Duration = Duration::from_secs(30);

/// How long the broker may take for the last plays.
const LAST: Duration = Duration::from_secs(30);

fn run(program: &Program) -> Result<(), String> {
    run_within(program, LAST)
}

/// Runs the mode with this much time for the broker to take the last plays.
pub fn run_within(program: &Program, last: Duration) -> Result<(), String> {
    let settings = Settings::read(program)?;
    let log = &program.log;
    log.line(&format!(
        "backfilling the progress of {} from {}",
        settings.namespace, settings.address
    ));
    let runtime = Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|error| error.to_string())?;
    let (counts, done) = runtime.block_on(send(program, &settings, last));
    runtime.shutdown_background();
    log.line(&format!(
        "backfilled {} users: {} plays published, {} items skipped",
        counts.users, counts.published, counts.skipped,
    ));
    done.map_err(|error| format!("the jellyfin backfill failed: {error}"))
}

async fn send(
    program: &Program,
    settings: &Settings,
    last: Duration,
) -> (Counts, Result<(), String>) {
    let options = match settings.bus(MODE.name, program) {
        Ok(options) => options,
        Err(error) => return (Counts::default(), Err(error)),
    };
    let (client, mut events, connection) = mqtt_client::open(options);
    spawn(connection.run());
    if let Err(error) = connected(&mut events, program).await {
        return (Counts::default(), Err(error));
    }
    let history = History::new(
        settings.outbound(program),
        Arc::new(Broker::new(client.clone(), Handle::current())),
        settings.topics.clone(),
    );
    let (clock, ending) = (program.clock.clone(), program.ending.clone());
    let limit = Limit::until_the_end(&clock, &ending);
    let reading = spawn_blocking(move || {
        history.send(&Whose::Everybody, &limit, &|time| {
            let _ = clock.wait(&ending, time);
        })
    });
    let Left {
        counts, mut errors, ..
    } = match reading.await {
        Ok(left) => left,
        Err(error) => return (Counts::default(), Err(error.to_string())),
    };
    // Only now does the broker have every play.
    if let Err(undelivered) = client.close(last).await {
        errors.push(undelivered.to_string());
    }
    let done = if errors.is_empty() {
        Ok(())
    } else {
        Err(errors.join("\n"))
    };
    (counts, done)
}

async fn connected(events: &mut Events, program: &Program) -> Result<(), String> {
    let first = async {
        while let Some(event) = events.recv().await {
            if matches!(event, Event::Connected) {
                return;
            }
        }
    };
    let mut ended = std::pin::pin!(stop::of(&program.ending)?);
    let mut first = std::pin::pin!(tokio::time::timeout(CONNECT, first));
    std::future::poll_fn(|context| {
        if ended.as_mut().poll(context).is_ready() {
            return std::task::Poll::Ready(Err("the container was told to stop".to_string()));
        }
        let late = |_| {
            format!(
                "the broker did not answer within {} seconds",
                CONNECT.as_secs()
            )
        };
        first
            .as_mut()
            .poll(context)
            .map(|answered| answered.map_err(late))
    })
    .await
}
