//! The fact `color`: whether a film is in black and white.
//!
//! It reads the sheets of small pictures that the worker for the scrubber made, and counts the
//! pictures without a color. The catalog has both counts for each video, and the scan makes the
//! theme of a film in black and white out of them.

mod jpeg;
mod sheets;
mod tint;

#[cfg(test)]
mod runs;

use std::os::unix::fs::MetadataExt;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use volume::Time;
use volume::ledger::{Attempt, Color};

use self::sheets::{Unmeasured, measure};
use super::{FactRun, SELF, Title, Work};
use crate::catalog::fact::{Fact, result};
use crate::catalog::titles::AttemptRow;
use crate::opaque::opaque_text;

pub const RUNS: &[FactRun] = &[FactRun {
    fact: Fact::Color,
    run,
}];

/// How long the fact works before it reads its gap again. The gap has the newest film first, so a
/// new film doesn't wait for all the others.
const PASS: Duration = Duration::from_secs(30);

/// The version of the measurement. A higher one measures every film again.
const MEASUREMENT: i64 = 1;

/// A main video of a film and the directory of its sheets, relative to the root.
struct Video {
    path: String,
    tiles: String,
}

fn run(work: &Arc<Work>) -> Result<(), String> {
    let ids = work.gap(Fact::Color)?;
    let until = work.clock.running() + PASS;
    let mut measured = 0;
    for id in &ids {
        if work.ending.came() || work.clock.running() >= until || !work.may_start() {
            break;
        }
        let Some(film) = work.title(id)?.filter(|film| work.in_scope(&film.path)) else {
            continue;
        };
        measured += usize::from(measure_film(work, &film)?);
    }
    if measured > 0 {
        work.say(&format!("measured the color of {measured} films"));
    }
    Ok(work.ending.check()?)
}

fn videos_of(work: &Work, item: &str) -> Result<Vec<Video>, String> {
    let query = "SELECT path, trickplay FROM files WHERE library = ?1 AND type = 'video' AND role = 'primary' \
                 AND present = 1 AND trickplay != '' AND path IN \
                 (SELECT path FROM file_items WHERE file_items.library = ?1 AND item = ?2) ORDER BY path";
    let videos = work.catalog.read(|connection| {
        let mut statement = connection.prepare_cached(query)?;
        let videos = statement.query_map([work.library.as_str(), item], |row| {
            Ok(Video {
                path: row.get(0)?,
                tiles: row.get(1)?,
            })
        })?;
        Ok(videos.collect::<Result<_, _>>()?)
    });
    videos.map_err(|error| error.to_string())
}

/// Measures each video of a film, writes the ledger once, and returns whether the volume took it.
/// An error is a catalog that didn't answer or the end of the program. Neither is an attempt.
fn measure_film(work: &Work, film: &Title) -> Result<bool, String> {
    let videos = videos_of(work, &film.id)?;
    let folder = work.folder(&film.path);
    let at = work.now();
    // Each walk opens the gap again for a film whose folder takes no ledger. So this asks the folder
    // before it reads the sheets, which have megabytes.
    if let Err(refused) = work.volume.check_ledger(&folder, Fact::Color.name()) {
        return note_refused(work, film, at, &refused).map(|()| false);
    }
    let mut colors = Vec::new();
    let mut attempt = Attempt {
        path: SELF.to_owned(),
        at,
        result: result::FOUND.to_owned(),
        ..Attempt::default()
    };
    for video in &videos {
        match measure_video(work, &folder, video) {
            Ok(color) => colors.push(color),
            Err(Unmeasured::Ended(ended)) => return Err(ended.into()),
            Err(error) => {
                let error = error.to_string();
                work.say(&format!(
                    "could not measure the color of {}: {error}",
                    work.named(&video.path)
                ));
                attempt.result = result::ERROR.to_owned();
                attempt.reason = opaque_text(&error, &[&work.root.to_string_lossy()]);
            }
        }
    }
    work.count(Fact::Color, &attempt.result);
    let written = work
        .volume
        .update_ledger(&folder, Fact::Color.name(), |ledger| {
            ledger.colors.clone_from(&colors);
            ledger.note_attempt(attempt.clone());
        });
    if let Err(refused) = written {
        return note_refused(work, film, at, &refused).map(|()| false);
    }
    work.write_rows(Fact::Color, &folder, true);
    Ok(true)
}

fn measure_video(work: &Work, folder: &Path, video: &Video) -> Result<Color, Unmeasured> {
    let directory = work.folder(&video.tiles);
    // The time comes before the sheets, so sheets that are replaced meanwhile are measured again.
    let tiles = directory.metadata().map_err(Unmeasured::Directory)?.mtime();
    let measured = measure(&directory, &work.ending)?;
    let path = work.folder(&video.path);
    Ok(Color {
        path: path
            .strip_prefix(folder)
            .unwrap_or(&path)
            .to_string_lossy()
            .into_owned(),
        tiles,
        measurement: MEASUREMENT,
        pictures: measured.pictures,
        colorless: measured.colorless,
        at: work.now(),
    })
}

/// Writes the attempt into the catalog alone, so the film leaves the front of the gap for a day. The
/// next walk takes the row away, because the volume doesn't have the attempt.
fn note_refused(
    work: &Work,
    film: &Title,
    at: Time,
    refused: &volume::Error,
) -> Result<(), String> {
    work.say(&format!(
        "could not write the color ledger of {}: {refused}",
        work.named(&film.path)
    ));
    work.write_attempts(&[AttemptRow {
        item: film.id.clone(),
        fact: Fact::Color.name().to_owned(),
        at: at.unix(),
        result: result::ERROR.to_owned(),
        ..AttemptRow::default()
    }])
}
