//! The two things that a Job does on the bus: it reads its video, and it publishes a result.

use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::time::Duration;

use container::ending::Ending;
use container::log::Log;
use mqtt_client::{Client, Options};

use crate::item::{self, Item};
use crate::job::{Library, Pod};

/// How long a session may take. It is a connect, one exchange, and a disconnect, so a broker
/// that takes longer is one that the pod can't reach, and the Job runs the pod again.
const TIME: Duration = Duration::from_secs(60);

/// Reads the video at the pod's index, and nothing when the broker has none there: a broker that
/// restarted has no list any more.
pub fn video(pod: &Pod, log: &Log, ending: &Ending) -> Result<Option<Item>, String> {
    let client = mqtt_client::client_id("worker", &pod.library.namespace, &pod.writer());
    let topic = item::topic(pod);
    let payload = session(&pod.library, client, log, ending, TIME, async |client| {
        client
            .retained(&topic)
            .await
            .map_err(|error| error.to_string())
    })
    .map_err(|error| format!("reading the video from the bus: {error}"))?;
    payload
        .map(|payload| Item::read(&payload, pod.index))
        .transpose()
}

/// Publishes the result of a Job, which the broker keeps for an operator that starts later.
pub fn publish(
    library: &Library,
    role: &str,
    topic: &str,
    payload: Vec<u8>,
    log: &Log,
    ending: &Ending,
) -> Result<(), String> {
    let client = mqtt_client::client_id(role, &library.namespace, &library.job);
    session(library, client, log, ending, TIME, async |client| {
        let sent = client.record(topic, payload).await;
        sent.map_err(|error| error.to_string())?
            .await
            .map_err(|error| error.to_string())
    })
    .map_err(|error| format!("publishing the result on the bus: {error}"))
}

/// Connects, does one exchange, and disconnects.
fn session<T>(
    library: &Library,
    client: String,
    log: &Log,
    ending: &Ending,
    time: Duration,
    exchange: impl AsyncFnOnce(&Client) -> Result<T, String>,
) -> Result<T, String> {
    let log = log.clone();
    let options = Options::new(&library.broker, client)
        .map_err(|error| error.to_string())?
        .log(move |line| log.line(line));
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|error| error.to_string())?;
    let done = runtime.block_on(async {
        let (client, events, connection) = mqtt_client::open(options);
        drop(events);
        tokio::spawn(connection.run());
        let done = async {
            let answer = exchange(&client).await?;
            client
                .close(time)
                .await
                .map_err(|error| error.to_string())?;
            Ok(answer)
        };
        tokio::select! {
            answer = done => answer,
            () = tokio::time::sleep(time) => Err(format!(
                "the broker did not answer within {}", crate::job::length(time))),
            error = ended(ending) => Err(error),
        }
    });
    // This drops the connection, also one that never reached the broker. It waits for no name
    // lookup that is under way, as the drop of the runtime would.
    runtime.shutdown_background();
    done
}

/// Waits until the container is told to stop.
async fn ended(ending: &Ending) -> String {
    let told = async || -> std::io::Result<()> {
        // Nobody reads the socket, so a duplicate that doesn't block changes nothing for others.
        let socket = UnixStream::from(ending.as_fd().try_clone_to_owned()?);
        socket.set_nonblocking(true)?;
        tokio::net::UnixStream::from_std(socket)?.readable().await
    };
    match told().await {
        Ok(()) => "the container was told to stop".into(),
        Err(error) => error.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use container::environment::Environment;
    use mqtt_client::fake_broker::FakeBroker;
    use std::thread;

    fn pod(broker: &str) -> Pod {
        Pod::of(
            &Environment::from([
                ("LIBRARY_FACT", "trickplay"),
                ("LIBRARY_KIND", "movies"),
                ("LIBRARY_NAMESPACE", "house"),
                ("LIBRARY_NAME", "movies"),
                ("LIBRARY_WORK_LIST", "movies-walk-1"),
                ("LIBRARY_BUS_ADDRESS", broker),
                ("JOB_COMPLETION_INDEX", "3"),
                ("JOB_NAME", "movies-trickplay-1"),
            ]),
            "trickplay",
        )
        .unwrap()
    }

    const TOPIC: &str = "liken/library/libraries/house/movies/missing/trickplay/movies-walk-1/3";

    #[test]
    fn a_pod_reads_the_video_at_its_index() {
        let broker = FakeBroker::new();
        let pod = pod(&broker.address());
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let reads = thread::spawn(move || video(&pod, &Log::in_memory().0, &ending));

        let mut session = broker.accept();
        assert_eq!(
            session.client_id(),
            "worker/house/movies-trickplay-1-trickplay-3"
        );
        session.publish(
            TOPIC,
            r#"{"path":"One (2001)/One (2001).mkv","size":5}"#,
            true,
        );
        while session.sent().is_some() {}

        let item = reads.join().unwrap().unwrap().unwrap();
        assert_eq!(
            (item.path.as_str(), item.size),
            ("One (2001)/One (2001).mkv", 5)
        );
    }

    #[test]
    fn a_broker_without_the_list_has_no_video() {
        let broker = FakeBroker::new();
        let pod = pod(&broker.address());
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let reads = thread::spawn(move || video(&pod, &Log::in_memory().0, &ending));

        let mut session = broker.accept();
        while session.sent().is_some() {}

        assert_eq!(reads.join().unwrap(), Ok(None));
    }

    #[test]
    fn a_result_stays_with_the_broker() {
        let broker = FakeBroker::new();
        let library = pod(&broker.address()).library;
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let publishes = thread::spawn(move || {
            let log = Log::in_memory().0;
            publish(
                &library,
                "titles-fit",
                "a/topic",
                b"{}".to_vec(),
                &log,
                &ending,
            )
        });

        let mut session = broker.accept();
        assert_eq!(session.client_id(), "titles-fit/house/movies-trickplay-1");
        let message = session.next_message().unwrap();
        session.acknowledge(message.packet.unwrap());

        assert_eq!(
            (message.topic.as_str(), &message.payload[..]),
            ("a/topic", &b"{}"[..])
        );
        assert!(message.retained);
        publishes.join().unwrap().unwrap();
    }

    #[test]
    fn a_broker_that_says_nothing_ends_the_session_with_an_error() {
        let broker = FakeBroker::new();
        let library = pod(&broker.address()).library;
        let (ending, end_now) = Ending::by_hand().unwrap();
        let wait = |ending: &Ending, time| {
            let log = Log::in_memory().0;
            session(&library, "a".into(), &log, ending, time, async |client| {
                client
                    .retained("a/topic")
                    .await
                    .map_err(|error| error.to_string())
            })
        };

        let late = wait(&ending, Duration::from_millis(50)).unwrap_err();
        assert!(late.contains("did not answer"), "{late}");
        drop(end_now);
        let stopped = wait(&ending, TIME).unwrap_err();
        assert!(stopped.contains("told to stop"), "{stopped}");
    }

    #[test]
    fn an_address_that_is_none_is_an_error() {
        let (ending, _end_now) = Ending::by_hand().unwrap();

        let error = video(&pod("broker"), &Log::in_memory().0, &ending).unwrap_err();

        assert!(error.starts_with("reading the video"), "{error}");
    }
}
