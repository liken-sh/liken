use std::collections::BTreeMap;
use std::time::Duration;

use serde::Deserialize;
use sqlite_client::rusqlite::{Connection, params_from_iter};

use super::*;
use crate::catalog::days::at_seconds;

const SCHEMA: &str = include_str!("../../../../testdata/databases/catalog.sql");

#[derive(Deserialize)]
struct Recorded {
    sql: String,
    params: Vec<serde_json::Value>,
    tables: Vec<String>,
}

fn recorded() -> BTreeMap<String, Recorded> {
    serde_json::from_str(include_str!("../../../testdata/catalog/gaps.json")).unwrap()
}

/// The queries differ only in spaces, in the library that a subquery names, and in the order of two
/// conditions.
fn compared(sql: &str) -> String {
    let words = sql
        .replace("attempts.library", "library")
        .replace("files.library", "library")
        .replace(
            "role = 'primary' AND present = 1",
            "present = 1 AND role = 'primary'",
        );
    words.split_whitespace().collect()
}

#[test]
fn every_query_is_the_recorded_one() {
    let recorded = recorded();
    assert_eq!(recorded.len(), FACTS.len());
    for (fact, name) in FACTS {
        let held = &recorded[name];
        assert_eq!(compared(query(fact)), compared(&held.sql), "{name}");
        assert_eq!(tables(&[fact]), held.tables, "{name}");
    }
}

#[test]
fn every_query_gets_the_recorded_parameters() {
    let now = at_seconds(1_772_425_800);
    let hour = Duration::from_secs(3600);
    let reopened = Reopened {
        refresh: Some(now - hour),
        retry: Some(now + hour),
    };
    for (fact, name) in FACTS {
        let made: Vec<serde_json::Value> = params(fact, "films", now, reopened)
            .into_iter()
            .map(|value| match value {
                Value::Integer(number) => number.into(),
                Value::Text(text) => text.into(),
                other => panic!("{name} has the parameter {other:?}"),
            })
            .collect();
        assert_eq!(made, recorded()[name].params, "{name}");
    }
}

#[test]
fn every_query_runs_on_the_schema() {
    let catalog = Connection::open_in_memory().unwrap();
    catalog.execute_batch(SCHEMA).unwrap();
    for (fact, name) in FACTS {
        let mut statement = catalog
            .prepare(query(fact))
            .unwrap_or_else(|error| panic!("{name}: {error}"));
        let params = params(fact, "films", at_seconds(0), Reopened::default());
        assert!(
            statement
                .query(params_from_iter(params))
                .unwrap()
                .next()
                .unwrap()
                .is_none(),
            "{name}"
        );
    }
    for count in [WAITING, UNRESOLVED, FIGHTS] {
        assert_eq!(
            catalog
                .query_row(count, ["films"], |row| row.get::<_, i64>(0))
                .unwrap(),
            0
        );
    }
}

#[test]
fn several_facts_have_the_tables_of_each() {
    assert_eq!(
        tables(&[Fact::Arrival, Fact::Credits]),
        ["credits", "files", "movies", "series"]
    );
}

#[test]
fn the_times_of_a_library_are_read() {
    let times = ReopenTimes::parse(
        r#"{"refresh":{"poster":"1970-01-01T00:00:09Z"},"retry":{"credits":"1970-01-01T00:00:08Z"}}"#,
    );
    let poster = times.of(Fact::Poster);
    assert_eq!((poster.refresh.map(seconds), poster.retry), (Some(9), None));
    assert_eq!(times.of(Fact::Credits).retry.map(seconds), Some(8));
    for unread in ["", "{", r#"{"refresh":{"poster":"soon"}}"#] {
        assert_eq!(
            ReopenTimes::parse(unread),
            ReopenTimes::default(),
            "{unread}"
        );
    }
}
