//! The rows of the progress store, in the copy of this node.

use sqlite_client::rusqlite::{self, OptionalExtension, params_from_iter, types::Value};
use sqlite_client::{Cursor, Error, Row, Store, Until, Written};

use crate::catalog::table::Statement;
use crate::cells;

/// Each table, and its primary key.
pub const TABLES: [(&str, &[&str]); 6] = [
    ("plays", &["play"]),
    ("play_people", &["play", "person"]),
    ("play_aliases", &["play", "provider"]),
    ("recommendations", &["recommendation"]),
    ("recommendation_aliases", &["recommendation", "provider"]),
    (
        "recommendation_people",
        &["recommendation", "recommender", "recipient"],
    ),
];

/// The watch history of a namespace, and its recommendations.
#[derive(Clone)]
pub struct History {
    pub store: Store,
}

impl History {
    /// Runs the statements in one transaction, and says how many rows they changed. A statement
    /// that finds no row to change is no failure.
    pub fn apply(&self, statements: &[Statement]) -> Result<(usize, Written), Error> {
        self.store.write(|connection| {
            let mut changed = 0;
            for statement in statements {
                changed += statement.run(connection)?;
            }
            Ok(changed)
        })
    }

    /// The first row of a read, and the state of the copy that the read saw.
    pub fn first<T>(
        &self,
        sql: &str,
        params: Vec<Value>,
        of: impl FnOnce(&rusqlite::Row<'_>) -> rusqlite::Result<T>,
    ) -> Result<(Option<T>, Cursor), Error> {
        self.store.read(|connection| {
            Ok(connection
                .prepare_cached(sql)?
                .query_row(params_from_iter(params), of)
                .optional()?)
        })
    }

    /// Returns once other nodes have the rows of a write, and runs the statements again where the
    /// rows may not stay as they are. Statements that come here can run any number of times.
    pub fn until_durable(
        &self,
        written: &Written,
        again: &[Statement],
        own: &dyn Fn(&Row) -> bool,
        until: &Until,
    ) -> Result<(), Error> {
        let again = |named: &[Row]| {
            let mut all = self.deleted_again(named)?;
            all.extend_from_slice(again);
            Ok(self.apply(&all)?.1)
        };
        self.store.until_durable(written, own, again, until)
    }

    /// Takes a person out of every play and every recommendation, and returns once other nodes have
    /// the deletions, so none of them can bring the person back.
    ///
    /// The plays stay, because they are the history of the Player and of the others who watched. The
    /// row of a press stays too. It is why a press that arrives again brings nobody back.
    pub fn forget(&self, person: &str, until: &Until) -> Result<(), Error> {
        let deletes = [
            Statement::new(
                "DELETE FROM play_people WHERE person = ?",
                cells![person.to_owned()],
            ),
            Statement::new(
                "DELETE FROM recommendation_people WHERE recommender = ? OR recipient = ?",
                cells![person.to_owned(), person.to_owned()],
            ),
        ];
        let (_, written) = self.apply(&deletes)?;
        let own = |row: &Row| {
            matches!(row.table.as_str(), "play_people" | "recommendation_people")
                && row.key.iter().skip(1).any(|part| part == person)
        };
        self.until_durable(&written, &deletes, &own, until)
    }

    /// Deletes once more each of these rows that this copy does not have. A delete of no row is no
    /// edit, so the same transaction inserts the row first.
    pub fn deleted_again(&self, named: &[Row]) -> Result<Vec<Statement>, Error> {
        let mut statements = Vec::new();
        for row in named {
            let key = TABLES
                .iter()
                .find(|(table, key)| *table == row.table && key.len() == row.key.len())
                .map(|(_, key)| *key)
                .ok_or_else(|| {
                    Error::other(format!(
                        "the agent named a row of {} with a key of {} values",
                        row.table,
                        row.key.len()
                    ))
                })?;
            let values: Vec<Value> = row.key.iter().cloned().map(Value::from).collect();
            let of_the_row = format!("FROM {} WHERE {} = ?", row.table, key.join(" = ? AND "));
            let held = format!("SELECT 1 {of_the_row} LIMIT 1");
            if self.first(&held, values.clone(), |_| Ok(()))?.0.is_some() {
                continue;
            }
            let places = vec!["?"; key.len()].join(", ");
            statements.extend([
                Statement::new(
                    format!(
                        "INSERT INTO {} ({}) VALUES ({places})",
                        row.table,
                        key.join(", ")
                    ),
                    values.clone(),
                ),
                Statement::new(format!("DELETE {of_the_row}"), values),
            ]);
        }
        Ok(statements)
    }
}
