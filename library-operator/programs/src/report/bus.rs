//! The reporter on the bus, from its start to its end.

use std::thread::{Builder, JoinHandle};
use std::time::Duration;

use mqtt_client::{Client, Event, Events, Options};

use super::MODE;
use super::news::{News, follow};
use super::reporter::{Reporter, Topics};
use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::gaps::ReopenTimes;

/// The name of the `Database` that the catalog is.
const DATABASE_NAME_VARIABLE: &str = "LIBRARY_CATALOG_DATABASE_NAME";

const ONLINE: &str = "online";
const OFFLINE: &str = "offline";

/// How long the last message has at the end.
const GOODBYE: Duration = Duration::from_secs(5);

/// The threads beside the reporter keep little on their stacks.
const STACK: usize = 256 * 1024;

pub fn run(program: &Program) -> Result<(), String> {
    report(program, &News::new()?)
}

/// Reports until the end of the program. What the other threads hear goes through `news`.
pub(super) fn report(program: &Program, news: &News) -> Result<(), String> {
    let environment = &program.environment;
    let namespace = environment.text("LIBRARY_NAMESPACE").to_owned();
    let base = match environment.text("LIBRARY_TOPIC_BASE") {
        "" => "liken/library",
        stated => stated,
    };
    let topics = Topics {
        base: base.to_owned(),
        namespace: namespace.clone(),
    };
    let catalog = Catalog::of_the_container(program)?;
    let database = environment.text(DATABASE_NAME_VARIABLE);
    program.log.line(&format!(
        "reporting the catalog of {namespace} from the Database {database}"
    ));

    let log = program.log.clone();
    let id = mqtt_client::client_id(
        MODE.name,
        &namespace,
        environment.text("LIBRARY_CATALOG_NAME"),
    );
    let options = Options::new(environment.text("LIBRARY_BUS_ADDRESS"), id)
        .map_err(|error| error.to_string())?
        // A reporter that is killed doesn't leave a report that reads as a running one.
        .will(topics.availability(), OFFLINE)
        .subscribe([topics.refresh_filter()])
        .log(move |line| log.line(line));
    let (client, events, connection) = mqtt_client::open(options);
    let log = program.log.clone();
    let connection = thread("bus", move || {
        if let Err(error) = connection.run_blocking() {
            log.line(&format!(
                "could not run the connection to the broker: {error}"
            ));
        }
    })?;

    std::thread::scope(|scope| {
        let topics = &topics;
        let small = |name: &str| Builder::new().name(name.to_owned()).stack_size(STACK);
        small("refresh")
            .spawn_scoped(scope, move || listen(events, topics, news))
            .map_err(|error| format!("could not start the thread refresh: {error}"))?;
        let publish = |topic: &str, payload: Vec<u8>| {
            if let Err(error) = client.state(topic, payload) {
                program
                    .log
                    .line(&format!("could not publish on {topic}: {error}"));
            }
        };
        let mut reporter = Reporter::new(program, &catalog, database, topics, news, &publish);
        let mut report = || -> Result<(), String> {
            reporter.catch_up()?;
            // Only now, so nobody takes an older report for a new one.
            publish(&topics.availability(), ONLINE.into());
            let since = reporter.survey()?;
            let (catalog, log, ending) = (&catalog, &program.log, &program.ending);
            small("changes")
                .spawn_scoped(scope, move || follow(catalog, since, news, log, ending))
                .map_err(|error| format!("could not start the thread changes: {error}"))?;
            loop {
                reporter.turn()?;
            }
        };
        let reported = report();
        end(program, &client, &topics.availability());
        let _ = connection.join();
        // The end of the program is no failure of it.
        if program.ending.came() {
            Ok(())
        } else {
            reported
        }
    })
}

fn thread(name: &str, work: impl FnOnce() + Send + 'static) -> Result<JoinHandle<()>, String> {
    Builder::new()
        .name(name.to_owned())
        .stack_size(STACK)
        .spawn(work)
        .map_err(|error| format!("could not start the thread {name}: {error}"))
}

/// Takes the refresh times of each library, until the connection ends. The topic is empty when the
/// Library is gone.
fn listen(mut events: Events, topics: &Topics, news: &News) {
    while let Some(event) = events.blocking_recv() {
        let Event::Message(message) = event else {
            continue;
        };
        let Some(library) = topics.refreshed(&message.topic) else {
            continue;
        };
        let times = (!message.payload.is_empty())
            .then(|| ReopenTimes::parse(&String::from_utf8_lossy(&message.payload)));
        news.tell(|changed| {
            changed.refresh.insert(library.to_owned(), times);
        });
    }
}

/// Says that no reporter runs, and waits until the broker has it.
fn end(program: &Program, client: &Client, availability: &str) {
    let said = client
        .try_record(availability, OFFLINE)
        .map_err(|error| error.to_string())
        .and_then(|_| {
            let runtime = tokio::runtime::Builder::new_current_thread()
                .enable_all()
                .build()
                .map_err(|error| error.to_string())?;
            runtime
                .block_on(client.close(GOODBYE))
                .map_err(|error| error.to_string())
        });
    if let Err(error) = said {
        program
            .log
            .line(&format!("ended before the broker had everything: {error}"));
    }
}
