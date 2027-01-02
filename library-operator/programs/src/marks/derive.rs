//! Keeps the estimates in the table of the marks. They come from rows that the catalog has anyway, so
//! nothing on the volume holds them, and a new catalog gets the same ones.
//!
//! It runs at the end of every Job of a library, because the Job is what changes the clues. It reads
//! the whole library, because an episode takes clues from the others, and writes what changed.

use std::cmp::Reverse;
use std::collections::{BTreeMap, HashMap};

use sqlite_client::Error;
use sqlite_client::rusqlite::Connection;

use super::estimate::{Video, estimates};
use super::{CREDITS, INTRO, PLACEMENT_ORDINAL, PREVIEW};
use crate::catalog::Catalog;
use crate::catalog::files::{MARKS, MarkRow, SUBTITLE, VIDEO};
use crate::catalog::table::{Statement, Stored};
use crate::cells;
use crate::subtitles::Span;
use crate::subtitles::quiet::Dialogue;

/// The languages in which the household reads subtitles, the first one most.
pub const LANGUAGES_VARIABLE: &str = "LIBRARY_SUBTITLE_LANGUAGES";

/// The role of the main video, and that of a subtitle file with every line.
const PRIMARY: &str = "primary";
const FULL: &str = "full";

/// Writes the estimates of a library that changed, and deletes those without a clue.
pub fn derive(catalog: &Catalog, library: &str, languages: &[String]) -> Result<(), String> {
    write(catalog, library, languages).map_err(|error| format!("deriving the marks: {error}"))
}

/// The rows that the table has, by their path and ordinal.
type Held = BTreeMap<(String, i64), MarkRow>;

fn write(catalog: &Catalog, library: &str, languages: &[String]) -> Result<(), Error> {
    let (videos, mut held) = catalog.read(|connection| {
        let (mut marks, held) = marks(catalog, connection, library)?;
        let mut dialogues = dialogues(catalog, connection, library, languages)?;
        let mut videos = videos(catalog, connection, library)?;
        for video in &mut videos {
            video.marks = marks.remove(&video.path).unwrap_or_default();
            video.dialogue = dialogues.remove(&video.path);
        }
        Ok((videos, held))
    })?;
    let mut statements = Vec::new();
    for row in estimates(&videos) {
        let before = held.remove(&(row.path.clone(), row.ordinal));
        if !before.is_some_and(|before| is_same(&before, &row)) {
            statements.push(Statement::from(row.row(library)));
        }
    }
    let gone = held.into_keys().map(|(path, ordinal)| {
        Statement::new(MARKS.delete(2), cells![library.to_owned(), path, ordinal])
    });
    statements.extend(gone);
    catalog.apply(&statements).map(drop)
}

fn is_same(one: &MarkRow, other: &MarkRow) -> bool {
    (&one.kind, &one.source, one.start, one.end)
        == (&other.kind, &other.source, other.start, other.end)
}

/// The main video of each movie and each episode that has a length. Two episodes can be in one file.
fn videos(catalog: &Catalog, connection: &Connection, library: &str) -> Result<Vec<Video>, Error> {
    let query = format!(
        "SELECT files.path, files.duration_ms, files.credits_chapter_ms,
           files.intro_chapter_start_ms, files.intro_chapter_end_ms,
           IFNULL(MIN(episodes.series), ''), IFNULL(MIN(episodes.season), 0), files.faceless_tail_ms,
           COUNT(drawn.item) > 0
         FROM files
         JOIN file_items ON file_items.library = files.library AND file_items.path = files.path
         LEFT JOIN movies ON movies.library = file_items.library AND movies.id = file_items.item
         LEFT JOIN episodes ON episodes.library = file_items.library AND episodes.id = file_items.item
         LEFT JOIN genres AS drawn ON drawn.library = movies.library AND drawn.item = movies.id
           AND lower(drawn.genre) = 'animation'
         WHERE files.library = ? AND files.type = '{VIDEO}' AND files.role = '{PRIMARY}'
           AND files.duration_ms > 0 AND (movies.id IS NOT NULL OR episodes.id IS NOT NULL)
         GROUP BY files.path ORDER BY files.path"
    );
    catalog.rows_in(connection, &query, [library], |row| {
        Ok(Video {
            path: row.get(0)?,
            duration: row.get(1)?,
            credits_chapter: row.get(2)?,
            intro_chapter: Span {
                start: row.get(3)?,
                end: row.get(4)?,
            },
            series: row.get(5)?,
            season: row.get(6)?,
            faceless: row.get(7)?,
            is_animation: row.get(8)?,
            marks: Vec::new(),
            dialogue: None,
        })
    })
}

/// The marks that are clues, by the path of their file, and the estimates that the table has now. The
/// place from the titles model is a clue, though its ordinal is below 0 as well.
fn marks(
    catalog: &Catalog,
    connection: &Connection,
    library: &str,
) -> Result<(HashMap<String, Vec<MarkRow>>, Held), Error> {
    let query = format!(
        "SELECT path, ordinal, kind, start_ms, end_ms, source, confidence FROM marks
         WHERE library = ? AND (ordinal < 0 OR kind IN ('{CREDITS}', '{PREVIEW}', '{INTRO}'))
         ORDER BY path, ordinal"
    );
    let all = catalog.rows_in(connection, &query, [library], |row| {
        Ok(MarkRow {
            path: row.get(0)?,
            ordinal: row.get(1)?,
            kind: row.get(2)?,
            start: row.get(3)?,
            end: row.get(4)?,
            source: row.get(5)?,
            confidence: row.get(6)?,
        })
    })?;
    let (mut clues, mut held) = (HashMap::<String, Vec<MarkRow>>::new(), Held::new());
    for row in all {
        if row.ordinal < 0 && row.ordinal != PLACEMENT_ORDINAL {
            held.insert((row.path.clone(), row.ordinal), row);
        } else {
            clues.entry(row.path.clone()).or_default().push(row);
        }
    }
    Ok((clues, held))
}

/// The dialogue of one subtitle file for each video that shares a title with it. The file in the
/// first language of the household is the one, then a file in any language. One with every line is
/// before a forced one and one for the hearing impaired, which has sounds as well.
///
/// The catalog has no statistics for SQLite's planner, which would read every link of the library for
/// each subtitle file. So the query names the order of the joins and the index.
fn dialogues(
    catalog: &Catalog,
    connection: &Connection,
    library: &str,
    languages: &[String],
) -> Result<HashMap<String, Dialogue>, Error> {
    let query = format!(
        "SELECT DISTINCT video.path, subtitle.path, subtitle.language, subtitle.role, subtitle.dialogue
         FROM files AS subtitle
         CROSS JOIN file_items AS spoken ON spoken.library = subtitle.library AND spoken.path = subtitle.path
         CROSS JOIN file_items AS shown INDEXED BY file_items_library_item
           ON shown.library = spoken.library AND shown.item = spoken.item
         CROSS JOIN files AS video ON video.library = shown.library AND video.path = shown.path
           AND video.type = '{VIDEO}' AND video.role = '{PRIMARY}'
         WHERE subtitle.library = ? AND subtitle.type = '{SUBTITLE}' AND subtitle.dialogue != ''"
    );
    let all = catalog.rows_in(connection, &query, [library], |row| {
        let (language, role): (String, String) = (row.get(2)?, row.get(3)?);
        let rank = languages
            .iter()
            .position(|one| *one == language)
            .unwrap_or(languages.len());
        let order = (rank, Reverse(role == FULL), row.get::<_, String>(1)?);
        Ok((row.get::<_, String>(0)?, (order, row.get::<_, String>(4)?)))
    })?;
    let mut first = HashMap::new();
    for (video, file) in all {
        match first.get(&video) {
            Some(held) if *held <= file => {}
            _ => drop(first.insert(video, file)),
        }
    }
    let read = |(video, (_, column)): (String, (_, String))| {
        Some((video, Dialogue::from_column(&column)?))
    };
    Ok(first.into_iter().filter_map(read).collect())
}

#[cfg(test)]
mod tests;
