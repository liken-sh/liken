//! The recorder on a broker, with the store and the agent of a test.

use std::path::Path;
use std::sync::Mutex;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread::JoinHandle;
use std::time::{Duration, SystemTime};

use mqtt_client::fake_broker::{FakeBroker, Sent, Session};
use sqlite_client::{Options, Stop, Store};
use sqlite_clienttest::Database;

use super::replay::DATABASE;
use crate::Program;
use crate::clock::Clock;
use crate::ending::{EndNow, Ended, Ending};
use crate::environment::Environment;
use crate::log::{Lines, Log};

const AVAILABILITY: &str = "liken/library/progress/house/availability";
const STORE: &str = "liken/library/progress/house/store";
const TOTALS: &str = "liken/library/progress/house/totals";
const MARK: &str = "liken/library/plays/house/mark-den-1/mark";
// The press was 31 years before the clock of the test, so the mark is cleared at once.
const A_MARK: &str = r#"{"mark":"watched","player":"den","people":["ada"],"at":5,"duration":60}"#;

/// A recorder that runs until `end`.
struct Running {
    end: EndNow,
    lines: Lines,
    thread: JoinHandle<Result<(), String>>,
}

impl Running {
    fn start(broker: &FakeBroker, directory: &Path, waits_for_import: bool) -> Self {
        let (ending, end) = Ending::by_hand().unwrap();
        let (log, lines) = Log::in_memory();
        let directory = directory.to_str().unwrap().to_owned();
        let program = Program {
            environment: Environment::from([
                ("LIBRARY_PROGRESS_DATABASE", directory.as_str()),
                ("LIBRARY_PROGRESS_DATABASE_NAME", "house-progress"),
                (
                    "LIBRARY_PROGRESS_WAITS_FOR_IMPORT",
                    if waits_for_import { "true" } else { "" },
                ),
                ("LIBRARY_NAMESPACE", "house"),
                ("LIBRARY_CATALOG_NAME", "films"),
                ("LIBRARY_BUS_ADDRESS", broker.address().as_str()),
            ]),
            log,
            ending,
            clock: Clock::by_hand(SystemTime::UNIX_EPOCH + Duration::from_secs(946_684_800)),
        };
        let thread = std::thread::spawn(move || (super::MODE.run)(&program));
        Self { end, lines, thread }
    }

    /// Ends the recorder with its session open, and returns its log.
    fn end(self, mut session: Session) -> String {
        drop(self.end);
        while session.next_message().is_some() {}
        self.thread.join().unwrap().unwrap();
        self.lines.take().join("\n")
    }
}

/// The next message on a topic. Other messages come in any order between them.
fn next_on(session: &mut Session, topic: &str) -> String {
    loop {
        let message = session.next_message().expect("the recorder is connected");
        assert!(message.retained, "{}", message.topic);
        if message.topic == topic {
            return String::from_utf8(message.payload).unwrap();
        }
    }
}

fn rows(database: &Database, query: &str) -> Vec<String> {
    let connection = database.connect();
    let mut read = connection.prepare(query).unwrap();
    let rows = read.query_map([], |row| row.get(0)).unwrap();
    rows.collect::<Result<_, _>>().unwrap()
}

const PEOPLE: &str = "SELECT play || ' ' || person FROM play_people";

#[test]
fn a_recorder_says_that_it_is_there_and_answers_until_its_end() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    let recorder = Running::start(&broker, database.dir(), false);
    let mut session = broker.accept();
    assert_eq!(session.client_id(), "progress/house/films");
    assert_eq!(
        session.will(),
        Some((AVAILABILITY.into(), b"offline".to_vec()))
    );
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");

    let last = r#"{"phase":"Finished","item":1,"position":"1:00:00","duration":"1:30:00"}"#;
    session.publish("liken/library/plays/house/play-1/final", last, true);

    let recorded = next_on(&mut session, "liken/library/plays/house/play-1/recorded");
    // The pauses between the counts of the rows move the clock.
    let (says, at) = recorded.split_once(r#","at":"2000-01-01T00:0"#).unwrap();
    assert_eq!(
        says,
        r#"{"duration":"1:30:00","item":1,"position":"1:00:00","ended":true"#
    );
    assert!(at.ends_with("Z\"}"), "{recorded}");
    database.agent().changed();
    assert_eq!(
        next_on(&mut session, TOTALS),
        r#"{"tables":{"play_aliases":0,"play_people":0,"plays":1,"recommendation_aliases":0,"recommendation_people":0,"recommendations":0}}"#
    );

    drop(recorder.end);
    assert_eq!(next_on(&mut session, AVAILABILITY), "offline");
    assert_eq!(session.sent(), Some(Sent::Disconnect));
    recorder.thread.join().unwrap().unwrap();
}

#[test]
fn a_broker_that_lost_its_messages_gets_them_again() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    let recorder = Running::start(&broker, database.dir(), false);
    let mut session = broker.accept();
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");
    session.publish(MARK, A_MARK, true);
    assert_eq!(next_on(&mut session, MARK), "");
    database.agent().changed();
    let totals = next_on(&mut session, TOTALS);

    drop(session);
    let mut session = broker.accept();

    let mut again = Vec::new();
    while again.len() < 3 {
        let message = session.next_message().unwrap();
        again.push((message.topic, String::from_utf8(message.payload).unwrap()));
    }
    again.sort();
    let report = r#"{"database":"house-progress","waitsForImport":false}"#;
    assert_eq!(
        again,
        [
            (AVAILABILITY.into(), "online".into()),
            (STORE.to_owned(), report.to_owned()),
            (TOTALS.into(), totals),
        ]
    );
    recorder.end(session);
}

#[test]
fn a_mark_is_cleared_when_the_broker_goes_away_in_the_wait() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    let recorder = Running::start(&broker, database.dir(), false);
    let mut session = broker.accept();
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");
    database.agent().hold();
    session.publish(MARK, A_MARK, true);
    database.agent().until_open(1);

    drop(session);
    database.agent().release();

    let mut session = broker.accept();
    assert_eq!(next_on(&mut session, MARK), "");
    assert_eq!(rows(&database, PEOPLE), ["mark-den-1 ada"]);
    recorder.end(session);
}

// A day after this press is later than any time that the program can hold. The mark is retained, so a
// recorder that ended on it would end again at each start.
#[test]
fn a_mark_from_the_last_second_of_all_time_is_recorded_and_cleared() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    let recorder = Running::start(&broker, database.dir(), false);
    let mut session = broker.accept();
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");

    let last = A_MARK.replace(r#""at":5"#, &format!(r#""at":{}"#, i64::MAX));
    session.publish(MARK, last, true);

    assert_eq!(next_on(&mut session, MARK), "");
    assert_eq!(rows(&database, PEOPLE), ["mark-den-1 ada"]);
    recorder.end(session);
}

#[test]
fn a_mark_stays_on_the_bus_when_the_recorder_ends_in_the_wait() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    let recorder = Running::start(&broker, database.dir(), false);
    let mut session = broker.accept();
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");
    database.agent().hold();
    session.publish(MARK, A_MARK, true);
    database.agent().until_open(1);

    drop(recorder.end);

    let mut last = Vec::new();
    while let Some(message) = session.next_message() {
        last.push(message.topic);
    }
    assert!(!last.contains(&MARK.to_owned()), "{last:?}");
    recorder.thread.join().unwrap().unwrap();
    assert!(
        recorder
            .lines
            .take()
            .join("\n")
            .contains("kept the mark mark-den-1")
    );

    // The next recorder gets the mark again. Somebody was forgotten in the meantime.
    database.agent().release();
    database
        .connect()
        .execute("DELETE FROM play_people", [])
        .unwrap();
    let recorder = Running::start(&broker, database.dir(), false);
    let mut session = broker.accept();
    session.publish(MARK, A_MARK, true);
    assert_eq!(next_on(&mut session, MARK), "");
    assert!(rows(&database, PEOPLE).is_empty());
    recorder.end(session);
}

#[test]
fn a_recorder_listens_to_nothing_before_the_import() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    let recorder = Running::start(&broker, database.dir(), true);
    let mut session = broker.accept();
    let Some(Sent::Publish(first)) = session.sent() else {
        panic!("the recorder sends its report, and no subscription");
    };
    assert_eq!(
        (first.topic.as_str(), first.payload.as_slice()),
        (
            STORE,
            br#"{"database":"house-progress","waitsForImport":true}"#.as_slice()
        )
    );

    let import = "INSERT INTO plays (play) VALUES ('metropolis')";
    database.connect().execute(import, []).unwrap();
    database.agent().changed();

    assert_eq!(
        next_on(&mut session, STORE),
        r#"{"database":"house-progress","waitsForImport":false}"#
    );
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");
    assert!(
        recorder
            .end(session)
            .contains("recording nothing until the Database house-progress")
    );
}

#[test]
fn a_recorder_waits_for_its_store() {
    let (broker, database) = (FakeBroker::new(), Database::new(DATABASE));
    database.agent().hold();
    let recorder = Running::start(&broker, database.dir(), false);
    database.agent().until_open(1);
    let mut session = broker.accept();
    database.agent().release();
    assert_eq!(next_on(&mut session, AVAILABILITY), "online");
    recorder.end(session);

    // A recorder with no store says why, and ends when it is told to.
    let recorder = Running::start(&broker, &database.dir().join("nowhere"), false);
    let mut session = broker.accept();
    drop(recorder.end);
    assert_eq!(next_on(&mut session, AVAILABILITY), "offline");
    recorder.thread.join().unwrap().unwrap();
    let said = recorder.lines.take().join("\n");
    assert!(
        said.contains("waiting for the Database house-progress: "),
        "{said}"
    );
}

#[test]
fn a_recorder_needs_its_database() {
    let (ending, _end) = Ending::by_hand().unwrap();
    let program = Program {
        environment: Environment::from([("LIBRARY_NAMESPACE", "house")]),
        log: Log::in_memory().0,
        ending,
        clock: Clock::of_the_machine(),
    };
    let error = (super::MODE.run)(&program).unwrap_err();
    assert!(error.contains("LIBRARY_PROGRESS_DATABASE"), "{error}");
}

/// A store whose reads of one table fail, until the third line of the log about it. A play arrives
/// while they fail, and nothing says so again after that.
fn failing(database: &Database, table: &str) -> (Store, Log) {
    let others = database.connect();
    let hide = format!("ALTER TABLE {table} RENAME TO hidden");
    let (show, tries) = (
        format!("ALTER TABLE hidden RENAME TO {table}"),
        AtomicUsize::new(0),
    );
    others.execute_batch(&hide).unwrap();
    let others = Mutex::new(others);
    let log = Log::to(move |line| {
        assert!(line.contains("could not "), "{line}");
        if tries.fetch_add(1, Ordering::Relaxed) == 2 {
            let others = others.lock().unwrap();
            others.execute_batch(&show).unwrap();
            others
                .execute_batch("INSERT INTO plays (play) VALUES ('metropolis')")
                .unwrap();
        }
    });
    let store = Store::open("the progress store", database.dir(), Options::default()).unwrap();
    (store, log)
}

const PAUSES: [Duration; 3] = [Duration::from_secs(10); 3];

#[test]
fn a_count_of_rows_that_fails_is_tried_again_after_a_pause() {
    for table in ["plays", "liken_sync_plays"] {
        let database = Database::new(DATABASE);
        let (store, log) = failing(&database, table);
        let (ending, end) = Ending::by_hand().unwrap();
        let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
        let (end, stop) = (Mutex::new(Some(end)), Stop::new().unwrap());
        let publish = |payload: Vec<u8>| {
            assert!(String::from_utf8(payload).unwrap().contains(r#""plays":1"#));
            end.lock().unwrap().take();
            stop.stop();
        };

        let followed = super::totals::follow(&store, &log, &clock, &ending, &stop, publish);

        assert_eq!(followed, Err(Ended), "{table}");
        assert_eq!(clock.waited(), PAUSES, "{table}");
    }
}

#[test]
fn a_wait_for_the_import_that_cannot_read_is_tried_again_after_a_pause() {
    for table in ["plays", "liken_sync_plays"] {
        let database = Database::new(DATABASE);
        let (store, log) = failing(&database, table);
        let (ending, _end) = Ending::by_hand().unwrap();
        let program = Program {
            environment: Environment::from([
                ("LIBRARY_PROGRESS_DATABASE", "/store"),
                ("LIBRARY_NAMESPACE", "house"),
            ]),
            log,
            ending,
            clock: Clock::by_hand(SystemTime::UNIX_EPOCH),
        };
        let settings = super::Settings::of(&program).unwrap();
        let waiting = || panic!("the Database has a play");

        let waited = super::start::wait_for_import(
            &program,
            &settings,
            &store,
            &Stop::new().unwrap(),
            waiting,
        );

        assert_eq!(waited, Ok(()), "{table}");
        assert_eq!(program.clock.waited(), PAUSES, "{table}");
    }
}
