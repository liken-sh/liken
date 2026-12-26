// The reads that turn a choice into a play list. The main file of a
// title is its `files` row reached through `file_items`, typed `video`
// and in the `primary` role, and its trickplay path comes with it.
// Every read is parameterised, like every other read of this source.

use rusqlite::Connection;

use super::{collect, item, place, streams, subtitles};
use crate::catalog::{Mark, PlayItem, Presentation, art};

// The join from an item to one of its video files. A title with a
// second encoding holds more than one file in a role, so MIN(path) picks
// one, and the bare trickplay column comes from that same row, which
// is SQLite's rule for a bare column beside a single min or max.
//
// The hint and the CROSS JOINs hold the order of the loops: the item, its
// files through the item index, and each file's row by its key. The Database has no statistics, and SQLite
// then walks every file of the library first.
//
// The role is a literal in this file and never a caller's word, so no
// string from outside reaches the query text.
fn video(role: &'static str) -> String {
    format!(
        "CROSS JOIN file_items INDEXED BY file_items_library_item ON file_items.library = item.library \
         AND file_items.item = item.id \
         CROSS JOIN files ON files.library = file_items.library AND files.path = file_items.path \
         AND files.type = 'video' AND files.role = '{role}'"
    )
}

// The marks of one file that a player acts on, in ordinal order. A null
// end reads as no end.
//
// For the credits and the intro, the operator computes one answer for each
// file from every clue it holds, and writes it as a row with an ordinal
// below zero. The item carries that answer and no provider's candidate of
// those two kinds, so every player acts on the same second and ranks
// nothing. A file with no answer carries no credits, and the player falls
// back to its rule of time. The spans of the other kinds travel as the
// providers gave them, with the scene after the credits that the operator
// derived. The titles model's placement is a clue for the operator's answer
// and stays in the catalog.
fn marks(connection: &Connection, library: &str, path: &str) -> rusqlite::Result<Vec<Mark>> {
    collect(
        connection,
        "SELECT kind, start_ms, end_ms, source FROM marks \
         WHERE library = ? AND path = ? AND kind != 'credits-placement' \
           AND (ordinal < 0 OR kind NOT IN ('credits', 'intro')) \
         ORDER BY ordinal",
        &[&library, &path],
        |row| {
            Ok(Mark {
                kind: row.get(0)?,
                start: row.get(1)?,
                end: row.get(2)?,
                source: row.get(3)?,
            })
        },
    )
}

// Whether the appearances fact found faces in one file. A found attempt
// means the fact's match ran on the file and wrote its spans file beside
// it, in the file's own .liken/appearances/.
fn appearing(connection: &Connection, library: &str, path: &str) -> rusqlite::Result<bool> {
    let found = collect(
        connection,
        "SELECT 1 FROM attempts \
         WHERE library = ? AND item = ? AND concern = 'appearances' AND result = 'found'",
        &[&library, &path],
        |_| Ok(()),
    )?;
    Ok(!found.is_empty())
}

// The spans file of one video, which the appearances fact names for the
// file and writes in .liken/appearances/ beside it.
fn spans_file(path: &str) -> String {
    let (folder, name) = path.rsplit_once('/').unwrap_or(("", path));
    let file = format!(".liken/appearances/{name}.spans.json");
    match folder {
        "" => file,
        _ => format!("{folder}/{file}"),
    }
}

// The logo file of one title, the same file its page draws at its head,
// or empty where the title holds none. The player's header draws it in
// place of the title.
fn logo(connection: &Connection, library: &str, id: &str) -> rusqlite::Result<String> {
    let files = item::art(connection, library, id)?;
    Ok(files
        .into_iter()
        .find_map(|(role, path)| (role == "logo").then_some(path))
        .unwrap_or_default())
}

// Every item of a play list with the logo of one title: a film's own,
// a trailer's title's, and an episode's series'.
fn logoed(
    connection: &Connection,
    library: &str,
    id: &str,
    mut items: Vec<PlayItem>,
) -> rusqlite::Result<Vec<PlayItem>> {
    if items.is_empty() {
        return Ok(items);
    }
    let logo = logo(connection, library, id)?;
    for item in &mut items {
        item.presentation.logo = logo.clone();
    }
    Ok(items)
}

// A play list with the marks of each item's main file, so the display can
// skip an intro and place the credits, with the spans of a file the
// appearances fact found faces in, so the display can show who is on
// screen when the film pauses, with the file's subtitle tracks and their
// event counts, so the display can choose a track by its role, with the
// format of each audio stream, so the display can name each audio track, and
// with the active area of each video stream, so the display can put a cue of
// two lines in the black rows of a frame.
fn marked(
    connection: &Connection,
    library: &str,
    mut items: Vec<PlayItem>,
) -> rusqlite::Result<Vec<PlayItem>> {
    for item in &mut items {
        if appearing(connection, library, &item.path)? {
            item.presentation.appearances = spans_file(&item.path);
            item.presentation.contributors = ".contributors".into();
        }
        item.presentation.marks = marks(connection, library, &item.path)?;
        item.presentation.subtitles = subtitles::subtitles(connection, library, &item.path)?;
        item.presentation.audio = streams::audio(connection, library, &item.path)?;
        item.presentation.video = streams::video(connection, library, &item.path)?;
    }
    Ok(items)
}

fn movie_sql() -> String {
    format!(
        "SELECT item.title, item.released, item.art, MIN(files.path), files.trickplay, \
                item.slug \
         FROM movies item {} \
         WHERE item.library = ? AND item.id = ? GROUP BY item.id",
        video("primary")
    )
}

/// One movie's play list: the one item it resolves to, or nothing when
/// the movie holds no main file.
pub fn movie(connection: &Connection, library: &str, id: &str) -> rusqlite::Result<Vec<PlayItem>> {
    let items = collect(connection, &movie_sql(), &[&library, &id], |row| {
        let released: String = row.get(1)?;
        Ok(PlayItem {
            path: row.get(3)?,
            slug: row.get(5)?,
            start: Some(0),
            presentation: Presentation {
                kind: "video".into(),
                hint: "movie".into(),
                title: row.get(0)?,
                year: year(&released),
                art: row.get(2)?,
                trickplay: row.get(4)?,
                ..Presentation::default()
            },
        })
    })?;
    let items = logoed(connection, library, id, items)?;
    marked(connection, library, items)
}

// The table is a literal of `trailer`, never a word from outside.
fn trailer_sql(table: &str) -> String {
    format!(
        "SELECT item.title, item.released, item.art, MIN(files.path), item.slug \
         FROM {table} item {} \
         WHERE item.library = ? AND item.id = ? GROUP BY item.id",
        video("trailer")
    )
}

/// One title's trailer: the trailer file's path, the title's own
/// presentation, and no trickplay, because a trailer has none. The
/// film's display then shows the title the person was looking at.
pub fn trailer(
    connection: &Connection,
    library: &str,
    id: &str,
) -> rusqlite::Result<Vec<PlayItem>> {
    // An item's id starts with its kind, so the prefix says which table
    // holds the row. The table name and the hint are literals of this
    // file and never a slice of the id, so the id reaches the SQL only as
    // a bound parameter.
    let (table, hint) = match id.starts_with("series:") {
        true => ("series", "series"),
        false => ("movies", "movie"),
    };
    let items = collect(connection, &trailer_sql(table), &[&library, &id], |row| {
        let released: String = row.get(1)?;
        Ok(PlayItem {
            path: row.get(3)?,
            slug: row.get(4)?,
            start: Some(0),
            presentation: Presentation {
                kind: "video".into(),
                hint: hint.into(),
                role: "trailer".into(),
                title: row.get(0)?,
                year: year(&released),
                art: row.get(2)?,
                ..Presentation::default()
            },
        })
    })?;
    logoed(connection, library, id, items)
}

fn episodes_sql() -> String {
    format!(
        "SELECT item.episode, item.title, item.released, item.art, IFNULL(parent.title, ''), \
                MIN(files.path), files.trickplay, item.slug, \
                IFNULL(parent.art, ''), IFNULL(parent.arts, '[]') \
         FROM episodes item INDEXED BY episodes_library_series_season_episode {} \
         LEFT JOIN series parent ON parent.library = item.library AND parent.id = item.series \
         WHERE item.library = ? AND item.series = ? AND item.season = ? AND item.episode = ? \
         GROUP BY item.id",
        video("primary")
    )
}

/// The chosen episode alone. What follows it is the `Play`'s own next
/// block, so the list holds one work, and a list of several files is left
/// for an album. The item starts at the episode's part of its file, so a
/// play of the second episode of a double starts at the file's midpoint.
/// An episode with no main file resolves to nothing. The series row
/// carries the art an episode with no still of its own is presented
/// with.
pub fn episodes(
    connection: &Connection,
    library: &str,
    series: &str,
    season: i64,
    chosen: i64,
) -> rusqlite::Result<Vec<PlayItem>> {
    let items = collect(
        connection,
        &episodes_sql(),
        &[&library, &series, &season, &chosen],
        |row| {
            let released: String = row.get(2)?;
            let mut presentation = Presentation {
                kind: "video".into(),
                hint: "series".into(),
                series: row.get(4)?,
                season,
                episode: row.get(0)?,
                episode_title: row.get(1)?,
                art: art::still(
                    &item::text(row, 3)?,
                    &item::text(row, 8)?,
                    &item::strings(&item::text(row, 9)?),
                ),
                trickplay: row.get(6)?,
                ..Presentation::default()
            };
            dated(&mut presentation, released);
            Ok(PlayItem {
                path: row.get(5)?,
                slug: row.get(7)?,
                start: Some(0),
                presentation,
            })
        },
    )?;
    let start = place::place(connection, library, series, (season, chosen))?.start();
    let items = items
        .into_iter()
        .map(|item| PlayItem { start, ..item })
        .collect();
    let items = logoed(connection, library, series, items)?;
    marked(connection, library, items)
}

// An episode carries the release the catalog holds: a full ISO date
// where the provider gave one, and the year alone otherwise. The film's
// display shows the date when it has one.
fn dated(presentation: &mut Presentation, released: String) {
    if is_date(&released) {
        presentation.date = released;
        return;
    }
    presentation.year = year(&released);
}

// The year, the first four digits of the released column. A column that
// holds neither a year nor a date answers zero, which the request leaves
// out.
fn year(released: &str) -> i64 {
    released
        .get(..4)
        .and_then(|digits| digits.parse().ok())
        .unwrap_or(0)
}

// Whether the released column holds a whole date, yyyy-mm-dd, and not a
// year alone.
fn is_date(released: &str) -> bool {
    let mut parts = released.split('-');
    matches!(
        (parts.next(), parts.next(), parts.next(), parts.next()),
        (Some(year), Some(month), Some(day), None)
            if year.len() == 4 && month.len() == 2 && day.len() == 2
    )
}

/// The plan SQLite takes for each read of a play list, one line per step,
/// which the plan test reads.
#[cfg(test)]
pub fn plans(connection: &Connection) -> rusqlite::Result<Vec<Vec<String>>> {
    [
        movie_sql(),
        trailer_sql("movies"),
        trailer_sql("series"),
        episodes_sql(),
    ]
    .iter()
    .map(|sql| {
        let mut statement = connection.prepare(&format!("EXPLAIN QUERY PLAN {sql}"))?;
        // The parameters stay unbound, because the plan does not read them.
        let steps = statement.raw_query().mapped(|row| row.get(3));
        steps.collect()
    })
    .collect()
}
