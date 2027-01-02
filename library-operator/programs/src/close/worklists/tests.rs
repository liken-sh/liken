use mqtt_client::fake_broker::FakeBroker;

use super::super::tests::opened;
use super::*;

const ONE_VIDEO: &str = "\
    INSERT INTO movies (library, id, path) VALUES ('house/films', 'movie:tmdb:1', 'Film 1');\
    INSERT INTO files (library, path, type, role, size_bytes, duration_ms, video_codec, present) \
    VALUES ('house/films', 'Film 1/a.mkv', 'video', 'primary', 5, 6000, 'hevc', 1);\
    INSERT INTO file_items (library, path, item) VALUES ('house/films', 'Film 1/a.mkv', 'movie:tmdb:1');";

#[test]
fn a_length_is_a_number_above_zero() {
    for (entries, held) in [
        (&[][..], LONGEST),
        (&["trickplay=5"], 5),
        (&["trickplay=5", "titles=7", "trickplay=6"], 6),
        (&["trickplay=5", "trickplay=x"], 5),
        (&["trickplay=0"], LONGEST),
        (&["trickplay=-1"], LONGEST),
        (&["trickplay"], LONGEST),
        (&["trickplay=20000"], LONGEST),
    ] {
        let entries: Vec<String> = entries.iter().map(ToString::to_string).collect();
        assert_eq!(length(&entries, "trickplay"), held, "{entries:?}");
    }
}

/// Publishes one video to this address, and returns the error.
fn failure(address: &str, within: &str) -> String {
    let environment = [
        ("LIBRARY_BUS_ADDRESS", address),
        ("HANDOFF_TIMEOUT", within),
    ];
    let opened = opened(&environment, ONE_VIDEO);
    let close = Close::of_the_container(&opened.program).unwrap();
    close.publish("trickplay").unwrap_err()
}

#[test]
fn a_broker_that_does_not_take_the_list_fails_the_step() {
    let closed = std::net::TcpListener::bind("127.0.0.1:0")
        .unwrap()
        .local_addr()
        .unwrap();
    // The list is for the next Job then, so the program does not wait for the broker.
    let why = failure(&format!("mqtt://{closed}"), "1h");
    assert!(why.contains("cannot connect to the broker"), "{why}");
    assert!(failure("no address", "1h").contains("address"));
    // It takes the connection, and never answers.
    let silent = FakeBroker::new();
    assert_eq!(
        failure(&silent.address(), "100ms"),
        "the connection to the broker ended with 2 records that the broker did not acknowledge"
    );
}

#[test]
fn a_list_that_is_longer_than_the_client_holds_ends_in_time_too() {
    let silent = FakeBroker::new();
    let options = Options::new(&silent.address(), "close").unwrap();
    let videos: Vec<Video> = (0..1100)
        .map(|index| Video {
            path: format!("{index}.mkv"),
            size: 5,
            duration: 6000,
            arrived: 0,
        })
        .collect();
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .unwrap();
    let sent = runtime.block_on(send(options, "list", &videos, Duration::from_millis(100)));
    assert_eq!(
        sent.unwrap_err(),
        "the broker did not take the list in time"
    );
}

#[test]
fn the_end_of_the_program_ends_the_wait_for_the_broker() {
    let silent = FakeBroker::new();
    let address = silent.address();
    let opened = opened(&[("LIBRARY_BUS_ADDRESS", &address)], ONE_VIDEO);
    let (ending, end) = crate::ending::Ending::by_hand().unwrap();
    let program = crate::Program {
        ending,
        ..opened.program
    };
    let close = Close::of_the_container(&program).unwrap();
    let why = std::thread::scope(|threads| {
        let published = threads.spawn(|| close.publish("trickplay"));
        let _connection = silent.connection();
        drop(end);
        published.join().unwrap().unwrap_err()
    });
    assert_eq!(why, "the container was told to stop");
}
