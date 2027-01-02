use std::cell::RefCell;
use std::collections::BTreeMap;
use std::time::Duration;

use mqtt_client::fake_broker::{FakeBroker, Session};
use serde::Deserialize;
use serde_json::{Value, json};
use sqlite_clienttest::Database;
use volume::Time;

use super::bus;
use super::news::News;
use super::read::{self, About};
use super::reporter::{Reporter, Topics};
use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::gaps::ReopenTimes;
use crate::clock::Clock;
use crate::ending::{EndNow, Ending};
use crate::environment::Environment;
use crate::log::{Lines, Log};

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");

/// A catalog, and the program that reports it.
struct Opened {
    database: Database,
    catalog: Catalog,
    program: Program,
    lines: Lines,
}

/// The environment gets the directory of the catalog.
fn opened(environment: impl FnOnce(&str) -> Environment, clock: Clock) -> (Opened, EndNow) {
    let database = Database::new(SCHEMA);
    let (ending, end) = Ending::by_hand().unwrap();
    let (log, lines) = Log::in_memory();
    let catalog = Catalog::open(database.dir(), None, &ending).unwrap();
    let environment = environment(database.dir().to_str().unwrap());
    let program = Program {
        environment,
        log,
        ending,
        clock,
    };
    let opened = Opened {
        database,
        catalog,
        program,
        lines,
    };
    (opened, end)
}

impl Opened {
    /// Another program writes the catalog, and the agent tells it.
    fn run(&self, sql: &str) {
        self.database.connect().execute_batch(sql).unwrap();
        self.database.agent().changed();
    }
}

fn by_hand() -> Clock {
    Clock::by_hand(Time::from_unix(1_772_366_400).system())
}

/// The files that Go wrote, with the steps that it took.
mod recorded {
    use super::*;

    #[derive(Deserialize)]
    struct Step {
        at: String,
        sql: String,
        refresh: BTreeMap<String, Value>,
    }

    #[derive(Deserialize)]
    struct Answer {
        totals: Value,
        reports: BTreeMap<String, Value>,
    }

    fn file(name: &str) -> String {
        std::fs::read_to_string(format!("testdata/report/{name}")).unwrap()
    }

    #[test]
    fn every_report_is_the_recorded_one() {
        let steps: Vec<Step> = serde_json::from_str(&file("steps.json")).unwrap();
        let answers: Vec<Answer> = serde_json::from_str(&file("reports.json")).unwrap();
        assert_eq!(steps.len(), answers.len());
        let (opened, _end) = opened(|_| Environment::from([]), by_hand());
        let mut before = BTreeMap::new();
        for (step, answer) in steps.iter().zip(&answers) {
            opened.run(&file(&step.sql));
            let totals = read::totals(&opened.catalog).unwrap();
            assert_eq!(json!({ "tables": totals }), answer.totals, "{}", step.at);

            for (library, recorded) in &answer.reports {
                let reopened = step
                    .refresh
                    .get(library)
                    .map_or(String::new(), Value::to_string);
                let about = About {
                    database: "catalog",
                    library,
                    now: Time::parse(&step.at).unwrap().system(),
                    reopened: &ReopenTimes::parse(&reopened),
                    before: before.get(library),
                };
                let report = read::report(&opened.catalog, &about).unwrap();

                // The operator gets the same numbers in the same form, and an absent field stays one.
                let made: Value =
                    serde_json::from_slice(&serde_json::to_vec(&report).unwrap()).unwrap();
                assert_eq!(&made, recorded, "{library} at {}", step.at);
                before.insert(library.clone(), report);
            }
        }
    }

    #[test]
    fn every_library_with_a_row_is_found() {
        let (opened, _end) = opened(|_| Environment::from([]), by_hand());
        opened.run(&file("first.sql"));

        let libraries = read::libraries(&opened.catalog).unwrap();

        assert_eq!(
            libraries,
            ["films", "house/epics", "house/films", "house/shows"]
        );
    }
}

/// The reporter without a broker. Each message is a topic and a payload.
mod turns {
    use super::*;

    const MOVIE: &str =
        "INSERT INTO movies (library, id) VALUES ('house/films', 'movie:tmdb:1001');";
    const STATUS: &str = "liken/library/libraries/house/films/status";
    const TOTALS: &str = "liken/library/catalogs/house/totals";

    struct Bench {
        opened: Opened,
        _end: EndNow,
        news: News,
        topics: Topics,
        sent: RefCell<Vec<(String, Value)>>,
    }

    fn bench() -> Bench {
        let (opened, end) = opened(|_| Environment::from([]), by_hand());
        Bench {
            opened,
            _end: end,
            news: News::new().unwrap(),
            topics: Topics {
                base: "liken/library".into(),
                namespace: "house".into(),
            },
            sent: RefCell::default(),
        }
    }

    impl Bench {
        fn report(&self, work: impl FnOnce(&mut Reporter)) {
            let publish = |topic: &str, payload: Vec<u8>| {
                let payload = serde_json::from_slice(&payload).unwrap();
                self.sent.borrow_mut().push((topic.to_owned(), payload));
            };
            let (program, catalog) = (&self.opened.program, &self.opened.catalog);
            work(&mut Reporter::new(
                program,
                catalog,
                "catalog",
                &self.topics,
                &self.news,
                &publish,
            ));
        }

        fn topics(&self) -> Vec<String> {
            self.sent
                .take()
                .into_iter()
                .map(|(topic, _)| topic)
                .collect()
        }
    }

    #[test]
    fn a_survey_reports_every_library_and_then_counts_the_rows() {
        let bench = bench();
        bench.opened.run(MOVIE);

        bench.report(|reporter| {
            reporter.survey().unwrap();
        });

        assert_eq!(bench.topics(), [STATUS, TOTALS]);
    }

    #[test]
    fn an_empty_catalog_says_nothing_of_its_rows() {
        let bench = bench();

        bench.report(|reporter| {
            reporter.survey().unwrap();
        });

        assert_eq!(bench.topics(), [""; 0]);
    }

    #[test]
    fn a_library_without_a_row_has_a_report_once_the_operator_publishes_its_times() {
        let bench = bench();
        bench.news.tell(|changed| {
            let times = Some(ReopenTimes::default());
            changed.refresh.insert("house/films".into(), times);
        });

        bench.report(|reporter| {
            reporter.survey().unwrap();
        });

        let sent = bench.sent.take();
        assert_eq!(sent.len(), 1, "{sent:?}");
        assert_eq!(
            (sent[0].0.as_str(), &sent[0].1["titles"]),
            (STATUS, &json!(0))
        );
    }

    #[test]
    fn a_change_of_the_rows_is_reported_after_the_rest_and_counted_later() {
        let bench = bench();
        bench.opened.run(MOVIE);
        bench.report(|reporter| {
            reporter.survey().unwrap();
            bench.sent.take();
            bench
                .opened
                .run("INSERT INTO movies (library, id) VALUES ('house/films', 'movie:tmdb:1002');");
            bench.news.tell(|changed| changed.rows = true);

            bench.opened.program.clock.pass(Duration::from_secs(5));
            reporter.turn().unwrap();

            let sent = bench.sent.take();
            assert_eq!(
                (sent[0].0.as_str(), &sent[0].1["titles"]),
                (STATUS, &json!(2))
            );
            assert_eq!(sent[0].1["lastChange"], "2026-03-01T12:00:05Z");

            bench.opened.program.clock.pass(Duration::from_secs(10));
            reporter.turn().unwrap();

            let sent = bench.sent.take();
            assert_eq!(
                (sent[0].0.as_str(), &sent[0].1["tables"]["movies"]),
                (TOTALS, &json!(2))
            );
        });
    }

    #[test]
    fn a_run_reports_its_own_library_without_a_rest() {
        let bench = bench();
        bench.opened.run(MOVIE);
        bench
            .opened
            .run("INSERT INTO movies (library, id) VALUES ('house/shows', 'movie:tmdb:1002');");
        bench.report(|reporter| {
            reporter.survey().unwrap();
            bench.sent.take();
            for change in [
                "INSERT INTO runs (library, worker, job, started) VALUES ('house/films', 'scan', 'films-1', 100);",
                "UPDATE runs SET finished = 200;",
                "DELETE FROM runs;",
            ] {
                bench.opened.run(change);
                bench.news.tell(|changed| changed.runs = true);

                reporter.turn().unwrap();

                assert_eq!(bench.topics(), [STATUS], "{change}");
            }
        });
    }

    #[test]
    fn a_report_of_a_run_that_ended_waits_for_the_rows_of_the_run() {
        let bench = bench();
        bench.opened.run(MOVIE);
        bench.report(|reporter| {
            reporter.catch_up().unwrap();
            bench.opened.database.agent().hold();
            bench.opened.run(
                "INSERT INTO runs (library, worker, job, started, finished) VALUES ('house/films', 'scan', 'films-1', 100, 200);",
            );
            std::thread::scope(|scope| {
                scope.spawn(|| {
                    // The rows come after the run, and then the copy is complete.
                    while bench.opened.database.agent().open() == 0 {
                        std::thread::yield_now();
                    }
                    bench.opened.run("INSERT INTO movies (library, id) VALUES ('house/films', 'movie:tmdb:1002');");
                    bench.opened.database.agent().release();
                });
                reporter.survey().unwrap();
            });

            let sent = bench.sent.take();
            assert_eq!((sent[0].0.as_str(), &sent[0].1["titles"]), (STATUS, &json!(2)));
        });
    }

    #[test]
    fn a_catalog_that_cannot_be_read_publishes_nothing() {
        let bench = bench();
        bench.opened.run(MOVIE);
        bench.report(|reporter| {
            reporter.survey().unwrap();
            bench.sent.take();
            bench.opened.run("ALTER TABLE attempts RENAME TO gone;");
            bench.news.tell(|changed| changed.rows = true);
            bench.opened.program.clock.pass(Duration::from_secs(5));

            reporter.turn().unwrap();
            bench.opened.program.clock.pass(Duration::from_secs(10));
            reporter.turn().unwrap();

            assert_eq!(bench.topics(), [""; 0]);
            let lines = bench.opened.lines.take();
            assert_eq!(lines.len(), 2, "{lines:?}");
            assert!(
                lines[0].contains("could not read house/films: "),
                "{lines:?}"
            );
            assert!(
                lines[1].contains("could not count the rows of the catalog: "),
                "{lines:?}"
            );
        });
    }

    #[test]
    fn a_topic_of_refresh_times_names_a_library_of_the_namespace() {
        let topics = bench().topics;
        for (topic, library) in [
            (
                "liken/library/libraries/house/films/refresh",
                Some("house/films"),
            ),
            ("liken/library/libraries/garage/films/refresh", None),
            ("liken/library/libraries/house/films/status", None),
            ("liken/library/libraries/house//refresh", None),
            ("liken/library/libraries/house/a/b/refresh", None),
            ("other/libraries/house/films/refresh", None),
        ] {
            assert_eq!(topics.refreshed(topic), library, "{topic}");
        }
    }
}

/// The whole program, with a broker.
mod on_the_bus {
    use super::*;

    /// The next message of a topic that `is_it` takes.
    fn message(session: &mut Session, topic: &str, is_it: impl Fn(&str) -> bool) -> String {
        loop {
            let message = session.next_message().expect("the connection ended");
            let payload = String::from_utf8(message.payload).unwrap();
            if message.topic.ends_with(topic) && is_it(&payload) {
                assert!(message.retained, "{topic}");
                return payload;
            }
        }
    }

    #[test]
    fn the_reporter_follows_the_catalog_and_the_operator_until_its_end() {
        let broker = FakeBroker::new();
        let address = broker.address();
        let environment = |directory: &str| {
            Environment::from([
                ("LIBRARY_NAMESPACE", "house"),
                ("LIBRARY_CATALOG_NAME", "catalog"),
                ("LIBRARY_BUS_ADDRESS", address.as_str()),
                ("LIBRARY_CATALOG_DATABASE", directory),
                ("LIBRARY_CATALOG_DATABASE_NAME", "catalog"),
            ])
        };
        let (opened, end) = opened(environment, Clock::of_the_machine());
        let news = News::new().unwrap();
        opened.run("INSERT INTO movies (library, id) VALUES ('house/films', 'movie:tmdb:1001');");
        // The reporter waits for its copy until it has the refresh times, so its first reports have
        // the library that only they name. A later report would wait for the end of a rest.
        opened.database.agent().hold();
        std::thread::scope(|scope| {
            let ran = scope.spawn(|| bus::report(&opened.program, &news));
            let mut session = broker.accept();
            session.publish("liken/library/libraries/house/shows/refresh", "{}", true);
            assert_eq!(session.client_id(), "report/house/catalog");
            let availability = "liken/library/catalogs/house/availability";
            let will = (availability.to_owned(), b"offline".to_vec());
            assert_eq!(session.will(), Some(will));
            news.wait(&opened.program.ending, Some(Duration::from_secs(60)))
                .unwrap();
            opened.database.agent().release();
            message(&mut session, "/availability", |payload| payload == "online");
            message(&mut session, "/films/status", |payload| {
                payload.contains(r#""titles":1,"#)
            });
            message(&mut session, "/shows/status", |payload| {
                payload.contains(r#""titles":0,"#)
            });
            message(&mut session, "/totals", |payload| {
                payload.contains(r#""movies":1,"#)
            });

            opened.run("INSERT INTO runs (library, worker, job, started) VALUES ('house/films', 'scan', 'films-1', 100);");
            message(&mut session, "/films/status", |payload| {
                payload.contains(r#""walking":true"#)
            });

            drop(end);
            message(&mut session, "/availability", |payload| {
                payload == "offline"
            });
            assert!(session.next_message().is_none(), "the connection goes on");
            assert_eq!(ran.join().unwrap(), Ok(()));
        });
        let lines = opened.lines.take();
        let first = "reporting the catalog of house from the Database catalog";
        assert!(lines[0].contains(first), "{lines:?}");
    }
}
