use std::collections::BTreeMap;

use serde::Deserialize;
use sqlite_clienttest::Database;

use super::*;
use crate::catalog::DATABASE_VARIABLE;
use crate::clock::Clock;
use crate::ending::{EndNow, Ending};
use crate::environment::Environment;

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");
const ROWS: &str = include_str!("../../testdata/cleanup/rows.sql");

/// How many rows each library has in each table.
type Counts = BTreeMap<String, BTreeMap<String, i64>>;

#[derive(Deserialize)]
struct Recorded {
    before: Counts,
    after: Counts,
    log: Vec<String>,
}

fn recorded() -> Recorded {
    serde_json::from_str(include_str!("../../testdata/cleanup/rows.json")).unwrap()
}

fn database() -> Database {
    let database = Database::new(SCHEMA);
    database.connect().execute_batch(ROWS).unwrap();
    database
}

fn cleanup_in(database: &Database, name: &str) -> (Program, EndNow, crate::log::Lines) {
    let (ending, end) = Ending::by_hand().unwrap();
    let (log, lines) = Log::in_memory();
    let environment = Environment::from([
        (DATABASE_VARIABLE, database.dir().to_str().unwrap()),
        ("LIBRARY_NAMESPACE", "house"),
        ("LIBRARY_NAME", name),
    ]);
    let program = Program {
        environment,
        log,
        ending,
        clock: Clock::of_the_machine(),
    };
    (program, end, lines)
}

/// Every table whose rows belong to a library, with each row of it as a text.
fn rows(database: &Database) -> BTreeMap<String, Vec<(String, String)>> {
    let connection = database.connect();
    let texts = |sql: &str, table: &str| -> Vec<String> {
        let mut statement = connection.prepare(sql).unwrap();
        let rows = statement.query_map([table], |row| row.get(0)).unwrap();
        rows.collect::<Result<_, _>>().unwrap()
    };
    let tables = "SELECT name FROM sqlite_master AS held WHERE type = ?1 AND name NOT LIKE 'liken\\_%' ESCAPE '\\' \
         AND EXISTS (SELECT 1 FROM pragma_table_info(held.name) WHERE name = 'library')";
    let of = |table: String| {
        let columns = texts(
            "SELECT 'quote(' || name || ')' FROM pragma_table_info(?1)",
            &table,
        );
        let sql = format!(
            "SELECT library, {} FROM {table} WHERE ?1 != '' ORDER BY 1, 2",
            columns.join(" || ',' || ")
        );
        let mut statement = connection.prepare(&sql).unwrap();
        let rows = statement.query_map([&table], |row| Ok((row.get(0)?, row.get(1)?)));
        let rows = rows.unwrap().collect::<Result<_, _>>().unwrap();
        (table, rows)
    };
    texts(tables, "table").into_iter().map(of).collect()
}

fn counts(rows: &BTreeMap<String, Vec<(String, String)>>) -> Counts {
    let mut counts = Counts::new();
    for (table, rows) in rows {
        let of_the_table = counts.entry(table.clone()).or_default();
        for (library, _) in rows {
            *of_the_table.entry(library.clone()).or_default() += 1;
        }
    }
    counts
}

#[test]
fn a_cleanup_deletes_the_recorded_rows_and_no_other() {
    let (database, recorded) = (database(), recorded());
    let mut before = rows(&database);
    assert_eq!(counts(&before), recorded.before);

    let (program, _end, lines) = cleanup_in(&database, "films");
    (MODE.run)(&program).unwrap();
    let after = rows(&database);
    assert_eq!(counts(&after), recorded.after);
    for (table, rows) in &mut before {
        if !recorded.after[table].contains_key("house/films") {
            rows.retain(|(library, _)| library != "house/films");
        }
    }
    assert!(after == before, "a row of another library changed");
    let prefixed: Vec<String> = lines.take();
    assert_eq!(
        prefixed,
        [
            vec!["library.liken.sh: sweeping house/films out of the catalog".to_owned()],
            recorded.log
        ]
        .concat()
    );
}

#[test]
fn a_second_cleanup_deletes_nothing() {
    let database = database();
    let (program, _end, _) = cleanup_in(&database, "films");
    (MODE.run)(&program).unwrap();
    let once = rows(&database);
    let (program, _end, lines) = cleanup_in(&database, "films");
    (MODE.run)(&program).unwrap();
    assert!(rows(&database) == once);
    assert!(lines.take()[1].ends_with("swept house/films: 0 rows removed"));
}

#[test]
fn a_library_that_the_catalog_does_not_have_takes_no_row() {
    let database = database();
    let before = rows(&database);
    for name in ["Films ", "%", "film_", "films\0", "' OR 1=1 --"] {
        let (program, _end, _) = cleanup_in(&database, name);
        // A row of `house/%` is one that the recorded rows have.
        if name != "%" {
            (MODE.run)(&program).unwrap();
        }
    }
    assert!(rows(&database) == before);
}

#[test]
fn a_cleanup_that_can_not_delete_fails() {
    let database = database();
    database
        .connect()
        .execute_batch("DROP TABLE files;")
        .unwrap();
    let (program, _end, _) = cleanup_in(&database, "films");
    let error = (MODE.run)(&program).unwrap_err();
    assert!(
        error.starts_with("the cleanup job failed: could not sweep house/films"),
        "{error}"
    );
}
