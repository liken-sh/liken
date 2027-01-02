// These tests stop tokio's clock where the client waits for a broker that
// does not answer. The clock then jumps to the next deadline, so a test
// measures a limit exactly and does not wait for it.

use std::net::TcpListener;
use std::thread;

use super::*;
use crate::fake_broker::FakeBroker;

/// How many whole seconds one attempt or one session lasts.
async fn lasts(connection: &mut Connection) -> u64 {
    let began = Instant::now();
    let end = connection.session().await;
    assert!(matches!(end, End::Failed { .. }), "the client was closed");
    began.elapsed().as_secs()
}

fn to(address: &str) -> (Client, Events, Connection) {
    open(Options::new(address, "idle/den/tv").expect("reading the address"))
}

/// The kernel accepts a connection to this port, and nothing answers on it.
#[tokio::test(start_paused = true)]
async fn each_attempt_gets_more_time_up_to_ten_seconds() {
    let silent = TcpListener::bind("127.0.0.1:0").expect("binding a port");
    let at = silent.local_addr().expect("reading the port");
    let (_client, _events, mut connection) = to(&format!("mqtt://{at}"));

    let mut limits = Vec::new();
    for _ in 0..4 {
        limits.push(lasts(&mut connection).await);
    }

    assert_eq!(limits, [3, 5, 10, 10]);
}

#[tokio::test(start_paused = true)]
async fn the_only_attempt_of_a_program_has_ten_seconds() {
    let silent = TcpListener::bind("127.0.0.1:0").expect("binding a port");
    let at = silent.local_addr().expect("reading the port");
    let options = Options::new(&format!("mqtt://{at}"), "close/den/films")
        .expect("reading the address")
        .gives_up();
    let (_client, _events, mut connection) = open(options);

    assert_eq!(lasts(&mut connection).await, 10);
}

#[tokio::test]
async fn the_first_attempt_after_a_session_has_the_shortest_limit_again() {
    let broker = FakeBroker::new();
    let (_client, _events, mut connection) = to(&broker.address());
    let outages = thread::spawn(move || {
        drop(broker.connection());
        drop(broker.connection());
        drop(broker.accept());
        broker
    });
    for _ in 0..3 {
        lasts(&mut connection).await;
    }
    let _silent = outages.join().expect("the broker's thread");

    tokio::time::pause();

    assert_eq!(lasts(&mut connection).await, 3);
}

/// `rumqttc` has one limit for an attempt and for a write, and a broker that
/// is slow to read must not lose a session after 3 seconds.
#[tokio::test]
async fn a_write_has_ten_seconds_in_a_session_that_the_first_attempt_opened() {
    let broker = FakeBroker::new();
    let (client, mut events, mut connection) = to(&broker.address());
    let accepting = thread::spawn(move || broker.accept());

    let writes = async {
        assert_eq!(events.recv().await, Some(Event::Connected));
        tokio::time::pause();
        let began = Instant::now();
        // The sockets hold a part of this, and the client waits with the rest.
        for _ in 0..32 {
            client
                .event("den/status", vec![0; 1024 * 1024 - 64])
                .expect("sending an event");
        }
        began
    };
    let (_, began) = tokio::join!(connection.session(), writes);

    assert!(
        began.elapsed() >= Duration::from_secs(10),
        "the client ended the session after {:?}",
        began.elapsed()
    );
    drop(accepting.join());
}

#[test]
fn a_name_lookup_that_hangs_does_not_hold_the_end() {
    let (answer, lookup) = std::sync::mpsc::channel::<()>();
    let (end, ends) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let work = async {
            let (starts, started) = tokio::sync::oneshot::channel();
            // tokio looks up a name on a thread of this kind too.
            tokio::task::spawn_blocking(move || {
                let _ = starts.send(());
                lookup.recv()
            });
            started.await.unwrap();
        };
        end.send(block_on(work)).unwrap();
    });

    let ended = ends.recv_timeout(Duration::from_secs(5));
    drop(answer);
    assert!(ended.is_ok());
}
