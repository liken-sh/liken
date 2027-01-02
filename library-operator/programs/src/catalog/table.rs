//! The tables of the catalog as their keys and columns, and the statements that follow from them.
//! Every key starts with the library.

use std::borrow::Cow;
use std::sync::OnceLock;

use sqlite_client::rusqlite::types::Value;
use sqlite_client::rusqlite::{self, Connection, params_from_iter};

/// Joins the columns of a key into one text. No path, id, or scheme holds it. SQL writes it as
/// `char(31)`.
pub const SEPARATOR: &str = "\u{1f}";

/// One SQL statement and its parameters. Each value is a parameter, so a title with a quote is
/// data and not SQL.
#[derive(Clone, Debug, PartialEq)]
pub struct Statement {
    pub sql: Cow<'static, str>,
    pub params: Vec<Value>,
}

impl Statement {
    pub fn new(sql: impl Into<Cow<'static, str>>, params: Vec<Value>) -> Self {
        Self {
            sql: sql.into(),
            params,
        }
    }

    /// Runs it, and says how many rows it changed.
    pub fn run(&self, connection: &Connection) -> rusqlite::Result<usize> {
        connection
            .prepare_cached(&self.sql)?
            .execute(params_from_iter(&self.params))
    }
}

/// The parameters of a statement, each from any type that a cell can hold.
#[macro_export]
macro_rules! cells {
    ($($value:expr),* $(,)?) => {
        vec![$(::sqlite_client::rusqlite::types::Value::from($value)),*]
    };
}

/// One table.
#[derive(Debug)]
pub struct Table {
    pub name: &'static str,
    /// The columns of the key after the library, in their order.
    pub key: &'static [&'static str],
    pub columns: &'static [&'static str],
    /// The word that leads the marks of its rows (see the prune). Tables that hold the same kind of
    /// key share one. A table that no walk sweeps has none.
    pub mark: Option<&'static str>,
    /// What a write does with a row that is there, where it isn't "the columns that differ".
    held: Option<&'static str>,
    upsert: OnceLock<String>,
    others: OnceLock<String>,
}

impl Table {
    pub const fn new(
        name: &'static str,
        key: &'static [&'static str],
        columns: &'static [&'static str],
        mark: Option<&'static str>,
    ) -> Self {
        Self {
            name,
            key,
            columns,
            mark,
            held: None,
            upsert: OnceLock::new(),
            others: OnceLock::new(),
        }
    }

    pub const fn with_update(mut self, update: &'static str) -> Self {
        self.held = Some(update);
        self
    }

    /// The write of one row, which changes nothing where the row is there with the same values. A
    /// walk writes every row that it read, and nearly all of them are in the catalog already. A
    /// write of the same values would still go to every machine that has a copy.
    pub fn upsert(&'static self) -> &'static str {
        self.upsert.get_or_init(|| {
            let held = match self.held {
                Some(update) => update.to_owned(),
                None if self.columns.is_empty() => "NOTHING".to_owned(),
                None => self.update_of_what_differs(),
            };
            format!("{} DO {held}", self.insert())
        })
    }

    /// The write of a row only where the table has none with its key.
    pub fn insert_new(&self) -> String {
        format!("{} DO NOTHING", self.insert())
    }

    fn insert(&self) -> String {
        let (key, all) = (
            self.whole_key(),
            [self.whole_key(), self.columns.to_vec()].concat(),
        );
        format!(
            "INSERT INTO {} ({}) VALUES ({}) ON CONFLICT ({})",
            self.name,
            all.join(", "),
            vec!["?"; all.len()].join(", "),
            key.join(", "),
        )
    }

    fn update_of_what_differs(&self) -> String {
        let named = |before: &str| -> String {
            let names: Vec<String> = self
                .columns
                .iter()
                .map(|column| format!("{before}.{column}"))
                .collect();
            names.join(", ")
        };
        let sets: Vec<String> = self
            .columns
            .iter()
            .map(|column| format!("{column} = excluded.{column}"))
            .collect();
        format!(
            "UPDATE SET {} WHERE ({}) IS NOT ({})",
            sets.join(", "),
            named(self.name),
            named("excluded"),
        )
    }

    fn whole_key(&self) -> Vec<&'static str> {
        [&["library"], self.key].concat()
    }

    /// The columns of the key after the library, joined into one text, as SQL.
    pub fn joined_key(&self) -> String {
        joined(self.key)
    }

    /// Deletes one row by its whole key, or every row under the first columns of it. The
    /// parameters are the library and that many columns.
    pub fn delete(&self, columns: usize) -> String {
        let key = self.whole_key()[..=columns].join(" = ? AND ");
        format!("DELETE FROM {} WHERE {key} = ?", self.name)
    }

    /// Deletes the rows under the first column of the key whose other columns are not in a list. Its
    /// parameters are the library, the first column, and the list as JSON.
    fn delete_others(&'static self) -> &'static str {
        self.others.get_or_init(|| {
            format!(
                "DELETE FROM {} WHERE library = ? AND {} = ? AND {} NOT IN (SELECT value FROM json_each(?))",
                self.name,
                self.key[0],
                joined(&self.key[1..]),
            )
        })
    }

    /// The rows of one title or file as one set: what the set no longer has goes, and the rest is
    /// written in place. A row that is deleted and written again is a new edit for every copy.
    pub fn replace(&'static self, library: &str, first: &str, rows: Vec<Row>) -> Vec<Statement> {
        let held: Vec<serde_json::Value> = rows.iter().map(|row| row.rest_of_the_key()).collect();
        let others = Statement::new(
            self.delete_others(),
            cells![
                library.to_owned(),
                first.to_owned(),
                serde_json::Value::from(held).to_string()
            ],
        );
        std::iter::once(others)
            .chain(rows.into_iter().map(Statement::from))
            .collect()
    }
}

fn joined(columns: &[&str]) -> String {
    columns.join(" || char(31) || ")
}

/// One row, as it goes into its table.
#[derive(Clone, Debug, PartialEq)]
pub struct Row {
    table: &'static Table,
    // The library, the key, and the columns, in the order of the table.
    cells: Vec<Value>,
}

impl PartialEq for Table {
    fn eq(&self, other: &Self) -> bool {
        self.name == other.name
    }
}

impl Row {
    pub fn new(table: &'static Table, cells: Vec<Value>) -> Self {
        debug_assert_eq!(
            cells.len(),
            1 + table.key.len() + table.columns.len(),
            "{}",
            table.name
        );
        Self { table, cells }
    }

    pub fn table(&self) -> &'static Table {
        self.table
    }

    #[cfg(test)]
    pub(crate) fn with_column(&self, column: usize, value: Value) -> Self {
        let mut other = self.clone();
        other.cells[1 + self.table.key.len() + column] = value;
        other
    }

    /// The name under which a walk marks the row as one that the volume holds.
    pub fn mark(&self) -> Option<String> {
        let key: Vec<String> = self.key().iter().map(text_of).collect();
        Some(format!("{}{}", self.table.mark?, key.join(SEPARATOR)))
    }

    fn key(&self) -> &[Value] {
        &self.cells[1..=self.table.key.len()]
    }

    fn rest_of_the_key(&self) -> serde_json::Value {
        match &self.key()[1..] {
            [Value::Integer(number)] => (*number).into(),
            several => several
                .iter()
                .map(text_of)
                .collect::<Vec<_>>()
                .join(SEPARATOR)
                .into(),
        }
    }
}

/// A cell of a key as SQL joins it.
fn text_of(cell: &Value) -> String {
    match cell {
        Value::Text(text) => text.clone(),
        Value::Integer(number) => number.to_string(),
        Value::Real(number) => number.to_string(),
        Value::Null | Value::Blob(_) => String::new(),
    }
}

impl From<Row> for Statement {
    fn from(row: Row) -> Self {
        Self::new(row.table.upsert(), row.cells)
    }
}

/// Something that the catalog keeps as one row of one table.
pub trait Stored {
    fn row(&self, library: &str) -> Row;
}

/// The rows of a list.
pub fn rows_of<S: Stored>(library: &str, list: &[S]) -> Vec<Row> {
    list.iter().map(|stored| stored.row(library)).collect()
}
