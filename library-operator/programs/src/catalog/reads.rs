//! The reads of the catalog's rows. A row can have text that is not UTF-8, because an earlier
//! release wrote the names of files as the volume has them, and a read leaves such a row out. Otherwise one
//! file name would fail every query that comes across it, and with it the work on all other files.

use std::sync::atomic::Ordering;

use sqlite_client::Error;
use sqlite_client::rusqlite::types::{FromSql, Value};
use sqlite_client::rusqlite::{self, Connection, Params, Row, params_from_iter};

use super::Catalog;
use crate::log::Log;

impl Catalog {
    /// The rows of a query, without those that have text that is not UTF-8.
    pub fn rows<T>(
        &self,
        sql: &str,
        params: impl Params,
        row: impl FnMut(&Row<'_>) -> rusqlite::Result<T>,
    ) -> Result<Vec<T>, Error> {
        self.read(|connection| self.rows_in(connection, sql, params, row))
    }

    /// The same inside a [`Catalog::read`] or a [`Catalog::transact`], for queries that must see the
    /// same rows.
    pub fn rows_in<T>(
        &self,
        connection: &Connection,
        sql: &str,
        params: impl Params,
        row: impl FnMut(&Row<'_>) -> rusqlite::Result<T>,
    ) -> Result<Vec<T>, Error> {
        let mut statement = connection.prepare_cached(sql)?;
        let rows = statement.query_map(params, row)?;
        let readable = rows.filter(|row| {
            let is_readable = !matches!(row, Err(rusqlite::Error::Utf8Error(..)));
            if !is_readable {
                self.left_out.fetch_add(1, Ordering::Relaxed);
            }
            is_readable
        });
        Ok(readable.collect::<rusqlite::Result<_>>()?)
    }

    /// The first row of a query that can be read. This is for a query that finds few rows, because it
    /// reads them all.
    pub fn first<T>(
        &self,
        sql: &str,
        params: impl Params,
        row: impl FnMut(&Row<'_>) -> rusqlite::Result<T>,
    ) -> Result<Option<T>, Error> {
        Ok(self.rows(sql, params, row)?.into_iter().next())
    }

    /// The first column of every row.
    pub fn column<T: FromSql>(&self, sql: &str, params: &[Value]) -> Result<Vec<T>, Error> {
        self.rows(sql, params_from_iter(params), |row| row.get(0))
    }

    /// The one number of a count.
    pub fn count(&self, sql: &str, params: &[Value]) -> Result<i64, Error> {
        self.read(|connection| {
            Ok(connection
                .prepare_cached(sql)?
                .query_row(params_from_iter(params), |row| row.get(0))?)
        })
    }

    /// How many rows the reads left out. A row counts once for each query that came across it.
    pub fn left_out(&self) -> usize {
        self.left_out.load(Ordering::Relaxed)
    }

    /// Logs how many rows the reads left out, if they did. A program does this once, at its end.
    pub fn log_left_out(&self, log: &Log) {
        match self.left_out() {
            0 => {}
            rows => log.line(&format!(
                "left out {rows} rows of the catalog, because they have names that are not UTF-8. \
                 The next scan of the library deletes them"
            )),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::super::tests::opened;
    use super::*;

    /// A name in Latin-1, as SQL.
    const LATIN: &str = "CAST(x'436166E9' AS TEXT)";

    /// The paths of two readable files around one that is not.
    fn with_a_bad_name(catalog: &Catalog) {
        let (_, written) = catalog
            .transact(|connection| {
                for path in ["'A'", LATIN, "'Z'"] {
                    connection.execute(
                        &format!(
                            "INSERT INTO files (library, path) VALUES ('house/films', {path})"
                        ),
                        [],
                    )?;
                }
                Ok(())
            })
            .unwrap();
        assert!(written.changed());
    }

    const PATHS: &str = "SELECT path FROM files WHERE library = ?1 ORDER BY path";

    #[test]
    fn a_row_with_a_name_that_is_not_text_is_left_out_and_counted() {
        let opened = opened();
        let catalog = &opened.catalog;
        with_a_bad_name(catalog);
        let path = |row: &Row<'_>| row.get::<_, String>(0);
        let (log, lines) = Log::in_memory();

        catalog.log_left_out(&log);
        assert_eq!(lines.take(), Vec::<String>::new());

        assert_eq!(
            catalog.rows(PATHS, ["house/films"], path).unwrap(),
            ["A", "Z"]
        );
        let column: Vec<String> = catalog
            .column(PATHS, &["house/films".to_owned().into()])
            .unwrap();
        assert_eq!(column, ["A", "Z"]);
        let backwards = format!("{PATHS} DESC LIMIT 2 OFFSET 1");
        let first = catalog.clone().first(&backwards, ["house/films"], path);
        assert_eq!(first.unwrap().as_deref(), Some("A"));

        assert_eq!(catalog.left_out(), 3);
        catalog.log_left_out(&log);
        assert!(
            lines
                .take()
                .join("")
                .contains("left out 3 rows of the catalog")
        );
    }

    #[test]
    fn another_error_of_a_row_fails_the_read() {
        let opened = opened();
        with_a_bad_name(&opened.catalog);
        let number = |row: &Row<'_>| row.get::<_, i64>(0);
        let read = opened.catalog.rows(PATHS, ["house/films"], number);
        assert!(read.is_err());
    }

    #[test]
    fn a_sweep_deletes_only_the_row_that_the_walk_did_not_mark() {
        let opened = opened();
        let catalog = &opened.catalog;
        with_a_bad_name(catalog);
        let count = || catalog.count("SELECT count(*) FROM files", &[]).unwrap();
        let marks =
            ["A", "Z"].map(|path| format!("{}{path}", super::super::files::FILES.mark.unwrap()));
        catalog.marks().unwrap().mark(&marks, 5).unwrap();

        assert_eq!(catalog.prune_folder("house/films", "A", 5).unwrap(), 0);
        assert_eq!(count(), 3);

        assert_eq!(catalog.prune("house/films", 5).unwrap(), 1);
        assert_eq!(
            catalog
                .column::<String>(PATHS, &["house/films".to_owned().into()])
                .unwrap(),
            ["A", "Z"]
        );
        assert_eq!((count(), catalog.left_out()), (2, 0));
    }
}
