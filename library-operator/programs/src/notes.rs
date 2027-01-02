//! What the container of the walk tells the last container of the Job, in files of the phases volume.
//!
//! The walk has the library's volume read-only, so the last container removes what the walk found to
//! remove. It also tells the webhooks which videos changed, which it finds from the videos that were
//! there before the walk.

use std::collections::BTreeMap;
use std::io::{self, Write};
use std::path::{Path, PathBuf};

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value as Json};
use sqlite_client::Error;
use sqlite_client::rusqlite::Connection;
use sqlite_client::rusqlite::types::ValueRef;
use volume::{Orphan, OrphanKind};

use crate::catalog::Catalog;
use crate::log::Log;
use crate::phases::Board;
use crate::walk::listing::relative;

pub const VIDEOS: &str = "videos-before.json";
pub const ROWS: &str = "rows-before.json";
pub const SCOPE: &str = "walk-scope";
pub const PARTIALS: &str = "stale-partials.json";
pub const ORPHANS: &str = "orphaned-outputs.json";

/// What the note [`SCOPE`] says: whether the walk read the whole library, or the folders that the Job
/// was asked to read.
pub const FULL: &str = "full";
pub const FOLDERS: &str = "folders";

/// A rescan notes the rows of its videos up to this size, because a folder can have thousands. The
/// webhook then says less of the others.
const MOST_ROWS: usize = 4 << 20;

/// A video as the catalog has it, by its path.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
pub struct Video {
    pub size: i64,
    pub modified: i64,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub items: Vec<String>,
}

/// The rows of a file, of its streams, and of its marks.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
pub struct FileRows {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub change: String,
    pub row: Map<String, Json>,
    /// None where the note of the rescan had no room for them.
    pub streams: Option<Vec<Map<String, Json>>>,
    pub marks: Option<Vec<Map<String, Json>>>,
}

/// An output of a video that is gone, as [`Orphan`] has it.
#[derive(Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct Output {
    pub title: String,
    pub entry: String,
    pub kind: String,
}

impl Output {
    /// None for a kind that this version does not know.
    pub fn orphan(self) -> Option<Orphan> {
        let kind = OrphanKind::named(&self.kind)?;
        Some(Orphan {
            title: self.title,
            entry: self.entry,
            kind,
        })
    }
}

/// What the videos that are gone left behind, and the old temporary files.
#[derive(Debug, Default, Deserialize, Serialize)]
pub struct Left {
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub outputs: Vec<Output>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub temporaries: Vec<String>,
}

/// Every video of a library.
pub fn videos(catalog: &Catalog, library: &str) -> Result<BTreeMap<String, Video>, Error> {
    let sql = "SELECT f.path, f.size_bytes, f.modified, i.item FROM files f \
         LEFT JOIN file_items i ON i.library = f.library AND i.path = f.path \
         WHERE f.library = ?1 AND f.type = 'video' ORDER BY f.path, i.item";
    catalog.read(|connection| {
        let mut statement = connection.prepare_cached(sql)?;
        let mut rows = statement.query([library])?;
        let mut videos = BTreeMap::<String, Video>::new();
        while let Some(row) = rows.next()? {
            let video = videos.entry(row.get(0)?).or_default();
            (video.size, video.modified) = (row.get(1)?, row.get(2)?);
            video.items.extend(
                row.get::<_, Option<String>>(3)?
                    .filter(|item| !item.is_empty()),
            );
        }
        Ok(videos)
    })
}

/// The rows of a query with a library and the key of something in it, as JSON, with the columns that hold JSON as what they hold. A text there that
/// is no JSON stays a text.
pub fn rows(
    connection: &Connection,
    sql: &str,
    key: [&str; 2],
) -> Result<Vec<Map<String, Json>>, Error> {
    const HOLD_JSON: [&str; 4] = ["body", "arts", "universes", "dialogue"];
    let mut statement = connection.prepare_cached(sql)?;
    let columns: Vec<String> = statement.column_names().map(str::to_owned).collect();
    let rows = statement.query_map(key, |row| {
        let cell = |(at, name): (usize, &String)| {
            let value = match row.get_ref(at)? {
                ValueRef::Null => Json::Null,
                ValueRef::Integer(number) => number.into(),
                ValueRef::Real(number) => number.into(),
                ValueRef::Text(text) | ValueRef::Blob(text) => {
                    let held = HOLD_JSON
                        .contains(&name.as_str())
                        .then(|| serde_json::from_slice(text).ok())
                        .flatten();
                    held.unwrap_or_else(|| String::from_utf8_lossy(text).into_owned().into())
                }
            };
            Ok((name.clone(), value))
        };
        columns
            .iter()
            .enumerate()
            .map(cell)
            .collect::<Result<Map<_, _>, _>>()
    })?;
    Ok(rows.collect::<Result<_, _>>()?)
}

/// The rows of one file.
pub fn rows_of_a_file(
    connection: &Connection,
    library: &str,
    path: &str,
) -> Result<Option<FileRows>, Error> {
    let of = |sql: &str| rows(connection, sql, [library, path]);
    let Some(row) = of("SELECT * FROM files WHERE library = ?1 AND path = ?2")?.pop() else {
        return Ok(None);
    };
    Ok(Some(FileRows {
        change: String::new(),
        row,
        streams: Some(of(
            "SELECT * FROM streams WHERE library = ?1 AND path = ?2 ORDER BY ordinal",
        )?),
        marks: Some(of(
            "SELECT * FROM marks WHERE library = ?1 AND path = ?2 ORDER BY ordinal",
        )?),
    }))
}

/// Reads a note, and returns nothing when the walk wrote none.
pub fn read<T: DeserializeOwned>(board: &Board, name: &str) -> Result<Option<T>, String> {
    let Some(note) = board.read_note(name)? else {
        return Ok(None);
    };
    serde_json::from_slice(&note)
        .map(Some)
        .map_err(|error| format!("reading the note {name}: {error}"))
}

/// Notes each video as it is before the walk, and the rows of those in the folders of a rescan, which
/// are relative to the root.
pub fn write_videos(
    board: &Board,
    catalog: &Catalog,
    library: &str,
    folders: &[String],
) -> Result<(), String> {
    let videos = videos(catalog, library).map_err(|error| error.to_string())?;
    // The note of the videos goes last, because it is the sign that the walk noted all of it.
    if !folders.is_empty() {
        let inside = folders
            .iter()
            .flat_map(|folder| videos.keys().filter(move |path| is_inside(folder, path)));
        board.write_note(ROWS, |note| write_rows(note, catalog, library, inside))?;
    }
    board.write_note(VIDEOS, |note| Ok(serde_json::to_writer(note, &videos)?))
}

fn is_inside(folder: &str, path: &str) -> bool {
    path.strip_prefix(folder)
        .is_some_and(|rest| rest.is_empty() || rest.starts_with('/'))
}

fn write_rows<'a>(
    note: &mut dyn Write,
    catalog: &Catalog,
    library: &str,
    paths: impl Iterator<Item = &'a String>,
) -> io::Result<()> {
    let mut left = MOST_ROWS - "{}".len();
    let mut separator = "";
    note.write_all(b"{")?;
    for path in paths {
        let read = catalog
            .read(|connection| rows_of_a_file(connection, library, path))
            .map_err(io::Error::other)?;
        let Some(file) = read else {
            continue;
        };
        let entry = format!(
            "{separator}{}:{}",
            Json::from(path.as_str()),
            serde_json::to_string(&file)?
        );
        let Some(after) = left.checked_sub(entry.len()) else {
            break;
        };
        note.write_all(entry.as_bytes())?;
        (left, separator) = (after, ",");
    }
    note.write_all(b"}")
}

pub fn write_scope(board: &Board, is_whole: bool, log: &Log) {
    let scope = if is_whole { FULL } else { FOLDERS };
    if let Err(error) = board.write_note(SCOPE, |note| note.write_all(scope.as_bytes())) {
        log.line(&format!("could not note the scope of the walk: {error}"));
    }
}

fn all_relative(root: &Path, paths: &[PathBuf]) -> Vec<String> {
    paths.iter().map(|path| relative(root, path)).collect()
}

/// Notes the temporary files in `.liken/` of writers that stopped.
pub fn write_partials(board: &Board, root: &Path, partials: &[PathBuf], log: &Log) {
    if partials.is_empty() {
        return;
    }
    let paths = all_relative(root, partials);
    if let Err(error) = board.write_note(PARTIALS, |note| Ok(serde_json::to_writer(note, &paths)?))
    {
        log.line(&format!(
            "could not hand the {} stale partial files to the close container: {error}",
            paths.len()
        ));
    }
}

/// Notes what the videos that are gone left behind, and the old temporary files beside the media.
pub fn write_orphans(
    board: &Board,
    root: &Path,
    orphans: &[Orphan],
    temporaries: &[PathBuf],
    log: &Log,
) {
    if orphans.is_empty() && temporaries.is_empty() {
        return;
    }
    let output = |Orphan { title, entry, kind }: &Orphan| Output {
        title: title.clone(),
        entry: entry.clone(),
        kind: kind.name().to_owned(),
    };
    let left = Left {
        outputs: orphans.iter().map(output).collect(),
        temporaries: all_relative(root, temporaries),
    };
    if let Err(error) = board.write_note(ORPHANS, |note| Ok(serde_json::to_writer(note, &left)?)) {
        log.line(&format!(
            "could not hand the outputs of gone videos to the close container: {error}"
        ));
    }
}

#[cfg(test)]
mod tests;
