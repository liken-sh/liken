//! The fact `trailerfile`: one trailer of a title as a file beside it.

use std::path::Path;
use std::sync::Arc;

use sqlite_client::rusqlite::params;
use volume::ledger::{Attempt, TrailerFile};

use super::answers::{Provider, providers_of};
use super::{list, pool, pull};
use crate::catalog::fact::{Fact, result};
use crate::catalog::titles::TrailerRow;
use crate::facts::{SELF, Title, Work};
use crate::opaque::opaque_id;
use crate::providers::{archive, peertube};

/// Two files at once use the network well, and the volume has only the temporary files of two.
const TITLES_AT_ONCE: usize = 2;

/// The height of a film that the catalog doesn't know yet.
const HEIGHT_OF_A_FILM: i64 = 1080;

pub fn run(work: &Arc<Work>) -> Result<(), String> {
    run_with(work, &pull::TOOLS)
}

pub(super) fn run_with(work: &Work, tools: &pull::Tools) -> Result<(), String> {
    let sites = providers_of(work, &[&archive::BLOCK, &peertube::BLOCK]);
    if sites.is_empty() {
        return Err(format!(
            "no site this fact can fetch from reached this container, and the trailerfile fact cannot pull without \
             one; LIBRARY_SOURCES is {:?}",
            work.environment.text("LIBRARY_SOURCES")
        ));
    }
    let counts = pool::each_title(work, Fact::TrailerFile, TITLES_AT_ONCE, |title| {
        let rows = trailers_of(work, &title.id)?;
        let height = height_of_the_film(work, &title.path)?;
        Ok(one(work, tools, &sites, title, &rows, height))
    })?;
    work.say(&format!(
        "pulled the trailer of {} of the {} titles the gap held",
        counts.found, counts.titles
    ));
    Ok(())
}

fn trailers_of(work: &Work, item: &str) -> Result<Vec<TrailerRow>, String> {
    let query = "SELECT provider, key, site, url, name, kind, published, resolution, score FROM trailers \
                 WHERE library = ? AND item = ?";
    let rows = work.catalog.read(|connection| {
        let mut statement = connection.prepare_cached(query)?;
        let rows = statement.query_map(params![work.library, item], |row| {
            Ok(TrailerRow {
                provider: row.get(0)?,
                key: row.get(1)?,
                site: row.get(2)?,
                url: row.get(3)?,
                name: row.get(4)?,
                kind: row.get(5)?,
                published: row.get(6)?,
                resolution: row.get(7)?,
                score: row.get(8)?,
                ..TrailerRow::default()
            })
        })?;
        Ok(rows.collect::<Result<_, _>>()?)
    });
    rows.map_err(|error| format!("reading the trailers of {}: {error}", opaque_id(item)))
}

/// The lines of the highest film in a folder. The range of paths needs no escape for a name with
/// signs that LIKE reads.
fn height_of_the_film(work: &Work, path: &str) -> Result<i64, String> {
    let query = "SELECT max(height) FROM files WHERE library = ? AND present = 1 AND role = 'primary' \
                 AND (path = ? OR (path >= ? AND path < ?))";
    let highest: Result<Option<i64>, _> = work.catalog.read(|connection| {
        let range = params![work.library, path, format!("{path}/"), format!("{path}0")];
        Ok(connection
            .prepare_cached(query)?
            .query_row(range, |row| row.get(0))?)
    });
    let highest = highest.map_err(|error| {
        format!(
            "reading the film of {}: {error}",
            work.named(work.folder(path))
        )
    })?;
    Ok(highest
        .filter(|height| *height > 0)
        .unwrap_or(HEIGHT_OF_A_FILM))
}

/// Pulls the trailer of one title, and returns whether the title has the file now.
fn one(
    work: &Work,
    tools: &pull::Tools,
    sites: &[Provider],
    title: &Title,
    rows: &[TrailerRow],
    height: i64,
) -> bool {
    let folder = work.folder(&title.path);
    let id = opaque_id(&title.id);
    let site_of = |site: &str| sites.iter().find(|held| held.name() == site);
    let chosen = list::chosen(rows, |site| site_of(site).is_some());
    let Some((row, site)) = chosen.and_then(|row| Some((row, site_of(&row.site)?))) else {
        work.say(&format!(
            "no trailer of {id} plays from a site this fact can fetch"
        ));
        record(work, &folder, "", None, result::NOTHING);
        return false;
    };
    let files = match site.files(&row.key) {
        Ok(files) => files,
        Err(failed) => {
            work.say(&format!(
                "could not read the files of {}: {failed}",
                row.url
            ));
            record(work, &folder, &row.site, None, result::ERROR);
            return false;
        }
    };
    let Some(file) = list::chosen_file(&files, height) else {
        work.say(&format!(
            "{} holds no video file of the trailer of {id}",
            row.site
        ));
        record(work, &folder, &row.site, None, result::NOTHING);
        return false;
    };
    work.say(&format!(
        "taking the {} of {id} from {}: {}p, of the {} files it holds, under a feature of {height}p",
        row.kind,
        row.site,
        file.height,
        files.len()
    ));
    let (pulled, result) = pull::pull(work, tools, site, title, row, file);
    record(work, &folder, &row.site, pulled, result);
    result == result::FOUND
}

/// Writes the file's entry and the attempt at once, so nobody reads the one without the other.
fn record(work: &Work, folder: &Path, site: &str, pulled: Option<TrailerFile>, result: &str) {
    work.count_in(
        "trailer_fetches",
        format!("result={result},site={site}"),
        1.0,
    );
    let at = work.now();
    let written = work
        .volume
        .update_ledger(folder, Fact::TrailerFile.name(), |ledger| {
            if pulled.is_some() {
                ledger.trailer_file.clone_from(&pulled);
            }
            ledger.note_attempt(Attempt {
                path: SELF.to_owned(),
                at,
                result: result.to_owned(),
                ..Attempt::default()
            });
        });
    if let Err(error) = written {
        work.say(&format!(
            "could not record the trailerfile attempt at {}: {error}",
            work.named(folder)
        ));
    }
    work.write_rows(Fact::TrailerFile, folder, result == result::FOUND);
}
