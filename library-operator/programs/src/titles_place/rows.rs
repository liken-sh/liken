//! The readings and the placements of a library in the catalog.

use std::collections::BTreeMap;

use sqlite_client::Error;
use volume::Time;

use crate::catalog::Catalog;
use crate::catalog::files::{MARKS, MarkRow, VIDEO};
use crate::catalog::table::{Statement, Stored};
use crate::cells;
use crate::marks::{CREDITS_PLACEMENT, PLACEMENT_ORDINAL};

/// The source of a placement, and the confidence from which the model is sure of one.
const TITLES: &str = "titles";
const SURE: f64 = 0.6;

/// A video that the titles worker read, with the time of that.
pub struct Reading {
    pub path: String,
    pub at: Time,
}

/// What the model says about one video.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Answer {
    /// In milliseconds. None for a video without end titles.
    pub start: Option<i64>,
    pub confidence: f64,
}

/// The answers by the path of the video.
pub type Answers = BTreeMap<String, Answer>;

/// The start and the confidence of each placement in the catalog, by the path of the video.
pub type Placements = BTreeMap<String, (Option<i64>, Option<f64>)>;

pub struct Written {
    /// The videos with a placement now, and those of them that the model is sure of.
    pub placements: usize,
    pub sure: usize,
    pub changed: usize,
    pub deleted: usize,
}

/// The same videos that the report counts as readings.
pub fn readings(catalog: &Catalog, library: &str) -> Result<Vec<Reading>, Error> {
    let query = format!(
        "SELECT f.path, a.at FROM files AS f
         JOIN attempts AS a ON a.library = f.library AND a.item = f.path
           AND a.concern = 'titles' AND a.result = 'found'
         WHERE f.library = ?1 AND f.type = '{VIDEO}' AND f.role = 'primary' AND f.present = 1
         ORDER BY f.path"
    );
    catalog.rows(&query, [library], |row| {
        Ok(Reading {
            path: row.get(0)?,
            at: Time::from_unix(row.get(1)?),
        })
    })
}

pub fn placements(catalog: &Catalog, library: &str) -> Result<Placements, Error> {
    let query = format!(
        "SELECT path, start_ms, confidence FROM marks WHERE library = ?1
           AND ordinal = {PLACEMENT_ORDINAL} AND kind = '{CREDITS_PLACEMENT}' AND source = '{TITLES}'"
    );
    let rows = catalog.rows(&query, [library], |row| {
        Ok((row.get(0)?, (row.get(1)?, row.get(2)?)))
    })?;
    Ok(rows.into_iter().collect())
}

/// Writes the placements that changed, and deletes those of the videos that have no end titles or no
/// reading now. A mark without a start means the start of the file to every reader, so a video without
/// end titles has no row.
pub fn write(
    catalog: &Catalog,
    library: &str,
    answers: &Answers,
    mut held: Placements,
) -> Result<Written, Error> {
    let mut written = Written {
        placements: 0,
        sure: 0,
        changed: 0,
        deleted: 0,
    };
    let mut statements = Vec::new();
    for (path, answer) in answers {
        if answer.start.is_none() {
            continue;
        }
        written.placements += 1;
        written.sure += usize::from(answer.confidence >= SURE);
        if held.remove(path) == Some((answer.start, Some(answer.confidence))) {
            continue;
        }
        written.changed += 1;
        let row = MarkRow {
            path: path.clone(),
            ordinal: PLACEMENT_ORDINAL,
            kind: CREDITS_PLACEMENT.to_owned(),
            start: answer.start,
            end: None,
            source: TITLES.to_owned(),
            confidence: Some(answer.confidence),
        };
        statements.push(Statement::from(row.row(library)));
    }
    written.deleted = held.len();
    statements.extend(held.into_keys().map(|path| {
        Statement::new(
            MARKS.delete(2),
            cells![library.to_owned(), path, PLACEMENT_ORDINAL],
        )
    }));
    catalog.apply(&statements)?;
    Ok(written)
}
