//! Deletes the rows that a walk did not find, and every row of a library that is gone.

use sqlite_client::rusqlite::types::{Assign, ValueRef};
use sqlite_client::rusqlite::{ToSql, params_from_iter};

use super::Catalog;
use super::files::{DIALOGUE, FILE_ITEMS, FILES, MARKS, STREAMS};
use super::franchises::{FRANCHISE_MEMBERS, FRANCHISE_RUNS, FRANCHISES};
use super::items::{ALIASES, EPISODES, MOVIES, SERIES, SETS};
use super::people::{
    CONTRIBUTOR_ALIASES, CONTRIBUTOR_IDS, CONTRIBUTOR_MERGES, CONTRIBUTORS, CREDITS,
};
use super::runs::TALLIES;
use super::table::Table;
use super::titles::{ATTEMPTS, GENRES, THEMES, TRAILERS};

/// The most rows that one read takes and one transaction deletes.
const BATCH: usize = 500;

/// Every table of what the volume holds, in the order in which a walk takes rows out of it: the names
/// of an item go before the item.
static OF_THE_VOLUME: [&Table; 20] = [
    &ALIASES,
    &MOVIES,
    &SETS,
    &SERIES,
    &EPISODES,
    &FRANCHISES,
    &FILE_ITEMS,
    &FILES,
    &ATTEMPTS,
    &CREDITS,
    &TRAILERS,
    &CONTRIBUTOR_ALIASES,
    &CONTRIBUTOR_IDS,
    &CONTRIBUTOR_MERGES,
    &GENRES,
    &THEMES,
    &CONTRIBUTORS,
    &FRANCHISE_MEMBERS,
    &FRANCHISE_RUNS,
    &DIALOGUE,
];

/// The tables with rows of one title, in their order, and the tables whose items say which rows are
/// of the title. None for a table that has the path itself.
static OF_A_FOLDER: [(&Table, &[&str]); 12] = [
    (&ALIASES, &["movies", "series", "episodes"]),
    (&ATTEMPTS, &["movies", "series", "episodes"]),
    (&GENRES, &["movies", "series"]),
    (&THEMES, &["movies", "series", "episodes"]),
    (&CREDITS, &["movies", "series"]),
    (&TRAILERS, &["movies", "series"]),
    (&DIALOGUE, &[]),
    (&MOVIES, &[]),
    (&SERIES, &[]),
    (&EPISODES, &[]),
    (&FILE_ITEMS, &[]),
    (&FILES, &[]),
];

/// Every table of a library, in the order in which its rows go when it is gone.
static OF_A_LIBRARY: [&Table; 23] = [
    &ALIASES,
    &CREDITS,
    &TRAILERS,
    &MOVIES,
    &SETS,
    &SERIES,
    &EPISODES,
    &FILE_ITEMS,
    &STREAMS,
    &MARKS,
    &DIALOGUE,
    &FILES,
    &ATTEMPTS,
    &GENRES,
    &THEMES,
    &CONTRIBUTOR_ALIASES,
    &CONTRIBUTOR_IDS,
    &CONTRIBUTOR_MERGES,
    &CONTRIBUTORS,
    &FRANCHISE_MEMBERS,
    &FRANCHISE_RUNS,
    &FRANCHISES,
    &TALLIES,
];

/// A column of a key as the table has it. A text need not be UTF-8: the path of a file is what its
/// volume says.
enum Cell {
    Text(Vec<u8>),
    Integer(i64),
}

impl ToSql for Cell {
    fn to_sql(&self, assign: Assign) -> sqlite_client::rusqlite::Result<()> {
        match self {
            Self::Text(text) => ValueRef::Text(text),
            Self::Integer(number) => ValueRef::Integer(*number),
        }
        .to_sql(assign)
    }
}

impl From<ValueRef<'_>> for Cell {
    fn from(cell: ValueRef) -> Self {
        match cell {
            ValueRef::Integer(number) => Self::Integer(number),
            ValueRef::Text(text) | ValueRef::Blob(text) => Self::Text(text.to_owned()),
            // No column of a key is one of these.
            ValueRef::Null | ValueRef::Real(_) => Self::Text(Vec::new()),
        }
    }
}

fn text(text: &str) -> Cell {
    Cell::Text(text.as_bytes().to_owned())
}

/// The condition of a row that no walk from this time on marked. Its parameter is the time.
fn is_unmarked(table: &Table) -> String {
    // The names of the two columns are in some of the tables too, so they have others here.
    format!(
        "NOT EXISTS (SELECT 1 FROM (SELECT id AS marked, epoch AS marked_at FROM seen) \
         WHERE marked = '{}' || {} AND marked_at >= ?)",
        table.mark.unwrap_or_default(),
        table.joined_key()
    )
}

/// The condition of a path that is a folder or below it, as a range of the index. `0` is the
/// character after `/`.
fn is_below(column: &str) -> String {
    format!("({column} = ? OR ({column} >= ? AND {column} < ?))")
}

fn below(folder: &str) -> [Cell; 3] {
    [
        text(folder),
        text(&format!("{folder}/")),
        text(&format!("{folder}0")),
    ]
}

impl Catalog {
    /// Deletes every row of the library that no walk from this time on marked, and returns how many
    /// there were.
    pub fn prune(&self, library: &str, epoch: i64) -> Result<usize, String> {
        let marks = self
            .count(
                "SELECT count(*) FROM seen WHERE epoch >= ?1",
                &[epoch.into()],
            )
            .map_err(|error| error.to_string())?;
        if marks == 0 {
            // Each row would go.
            return Err(format!("the walk marked no keys with epoch {epoch}"));
        }
        let mut removed = 0;
        for table in OF_THE_VOLUME {
            removed += self.sweep(table, library, &is_unmarked(table), &[Cell::Integer(epoch)])?;
        }
        self.marks()?.end(epoch)?;
        Ok(removed)
    }

    /// The same for the rows of one folder, where a path is relative to the root of the library.
    pub fn prune_folder(&self, library: &str, folder: &str, epoch: i64) -> Result<usize, String> {
        let mut removed = 0;
        for (table, items) in OF_A_FOLDER {
            let mut params = vec![Cell::Integer(epoch)];
            let mut conditions = Vec::new();
            if items.is_empty() {
                conditions.push(is_below("path"));
                params.extend(below(folder));
            }
            if std::ptr::eq(table, &ATTEMPTS) {
                // The item of a fact about files is a path.
                conditions.push(is_below("item"));
                params.extend(below(folder));
            }
            if !items.is_empty() {
                let of = |items: &&str| {
                    format!(
                        "SELECT id FROM {items} WHERE library = ? AND {}",
                        is_below("path")
                    )
                };
                conditions.push(format!(
                    "item IN ({})",
                    items.iter().map(of).collect::<Vec<_>>().join(" UNION ")
                ));
                for _ in items {
                    params.push(text(library));
                    params.extend(below(folder));
                }
            }
            let condition = format!("{} AND ({})", is_unmarked(table), conditions.join(" OR "));
            removed += self.sweep(table, library, &condition, &params)?;
        }
        Ok(removed)
    }

    /// Deletes every row of a library.
    pub fn sweep_library(&self, library: &str) -> Result<usize, String> {
        OF_A_LIBRARY.into_iter().try_fold(0, |removed, table| {
            Ok(removed + self.sweep(table, library, "1", &[])?)
        })
    }

    /// Deletes the rows that a condition is true of, in batches, so the other programs can write
    /// between two of them.
    fn sweep(
        &self,
        table: &Table,
        library: &str,
        condition: &str,
        params: &[Cell],
    ) -> Result<usize, String> {
        let find = format!(
            "SELECT {} FROM {} WHERE library = ? AND {condition} LIMIT {BATCH}",
            table.key.join(", "),
            table.name
        );
        let mut removed = 0;
        loop {
            let library = text(library);
            let found: Vec<Vec<Cell>> = self
                .read(|connection| {
                    let mut statement = connection.prepare_cached(&find)?;
                    let params = params_from_iter(std::iter::once(&library).chain(params));
                    let rows = statement.query_map(params, |row| {
                        (0..table.key.len())
                            .map(|column| row.get_ref(column).map(Cell::from))
                            .collect()
                    })?;
                    Ok(rows.collect::<Result<_, _>>()?)
                })
                .map_err(|error| error.to_string())?;
            if found.is_empty() {
                return Ok(removed);
            }
            let (deleted, _) = self
                .transact(|connection| {
                    let mut deleted = 0;
                    for key in &found {
                        let whole = || params_from_iter(std::iter::once(&library).chain(key));
                        if std::ptr::eq(table, &FILES) {
                            // No mark is for what is known of a file, so it goes with the file.
                            for of_a_file in [&STREAMS, &MARKS, &DIALOGUE] {
                                connection
                                    .prepare_cached(&of_a_file.delete(1))?
                                    .execute(whole())?;
                            }
                        }
                        deleted += connection
                            .prepare_cached(&table.delete(key.len()))?
                            .execute(whole())?;
                    }
                    if std::ptr::eq(table, &CONTRIBUTOR_IDS) {
                        for key in &found {
                            let whole = std::iter::once(&library).chain(key);
                            connection
                                .prepare_cached(MOVE_ALIASES)?
                                .execute(params_from_iter(whole))?;
                        }
                    }
                    Ok(deleted)
                })
                .map_err(|error| error.to_string())?;
            if deleted == 0 {
                // The next read would find the same rows.
                return Err(format!(
                    "the sweep deleted none of the {} keys it read",
                    found.len()
                ));
            }
            removed += found.len();
            if found.len() < BATCH {
                return Ok(removed);
            }
        }
    }
}

/// An alias of a person whose id went leads to the person who still has the id, if there is one.
const MOVE_ALIASES: &str = "UPDATE contributor_aliases SET path = (SELECT path FROM contributor_ids AS held \
     WHERE held.library = contributor_aliases.library AND held.scheme = contributor_aliases.scheme \
     AND held.id = contributor_aliases.id ORDER BY length(path), path LIMIT 1) \
     WHERE library = ? AND path = ? AND scheme = ? AND EXISTS (SELECT 1 FROM contributor_ids AS held \
     WHERE held.library = contributor_aliases.library AND held.scheme = contributor_aliases.scheme \
     AND held.id = contributor_aliases.id)";
