//! The walk of a whole library: it writes a row for everything on the volume, and then deletes every
//! row that it did not write.

use std::time::{Duration, Instant, SystemTime};

use volume::names::CONTRIBUTORS;

use super::pool::read_all;
use super::sets::Sets;
use super::{Folders, Reopened, Rows};
use crate::catalog::Catalog;
use crate::catalog::marks;
use crate::ending::Ending;
use crate::log::Log;

/// How many items are written together.
const BATCH: usize = 512;
/// A walk that finds less than this part of the items is of a volume that is not all there, unless
/// the library has only a few.
const LEAST_PART: f64 = 0.5;
const FEW: i64 = 8;
/// How many of the titles without an identity are in the log.
const SAMPLE: usize = 10;

/// What the walk of a library found beside its rows.
#[derive(Debug, Default)]
pub struct Walked {
    /// How many rows left the catalog. None where they stay until the next walk.
    pub removed: Option<usize>,
    pub unidentified: usize,
    /// What the container after the walk removes from the volume.
    pub found: Rows,
}

/// The rows that wait for the next write, and what is known of the walk so far.
struct Walk<'a> {
    catalog: &'a Catalog,
    folders: &'a Folders,
    log: &'a Log,
    epoch: i64,
    waiting: Rows,
    sets: Sets,
    items: usize,
    names: Vec<String>,
    unidentified: usize,
    /// Everything that is no row.
    found: Rows,
}

impl Walk<'_> {
    /// Takes the rows of one folder, and writes those that wait once there are enough.
    fn take(&mut self, mut rows: Rows) -> Result<(), String> {
        for (folder, why) in rows.unread.drain(..) {
            self.log.line(&format!(
                "could not read {}: {why}",
                self.folders.opaque(&folder)
            ));
        }
        rows.reopened.log_folder(self.folders, self.log);
        self.sets.add(&rows.movies);
        self.items += rows.items();
        self.waiting.take_rows(&mut rows);
        self.found.read_error |= rows.read_error;
        self.found.not_text += rows.not_text;
        self.found.titles += rows.titles;
        self.unidentified += rows.unidentified.len();
        let more = SAMPLE.saturating_sub(self.names.len());
        self.names.extend(rows.unidentified.into_iter().take(more));
        self.found.reopened.add(rows.reopened);
        self.found.stale_partials.append(&mut rows.stale_partials);
        self.found.orphans.append(&mut rows.orphans);
        self.found.temporaries.append(&mut rows.temporaries);
        if self.waiting.items() + self.waiting.contributors.len() >= BATCH {
            self.write()
        } else {
            Ok(())
        }
    }

    fn write(&mut self) -> Result<(), String> {
        let rows = std::mem::take(&mut self.waiting);
        rows.write(self.catalog, &self.folders.library, self.epoch)
            .map_err(|error| failed("write a walk batch", &error))
    }
}

/// The message of a step of the walk that failed.
fn failed(step: &str, error: &str) -> String {
    format!("could not {step}: {error}")
}

/// Walks a library. An error leaves every row in the catalog that the walk did not find, and so does
/// a walk that could not read the whole volume, because a share that is not mounted looks empty.
pub fn full(
    catalog: &Catalog,
    folders: &Folders,
    ending: &Ending,
    log: &Log,
) -> Result<Walked, String> {
    let walked = walk(catalog, folders, ending, log);
    if let Err(error) = &walked
        && error != INCOMPLETE
    {
        log.line(&format!("full walk {error}"));
    }
    walked
}

const INCOMPLETE: &str = "the walk did not read the whole volume";

fn walk(
    catalog: &Catalog,
    folders: &Folders,
    ending: &Ending,
    log: &Log,
) -> Result<Walked, String> {
    let started = Instant::now();
    log.line(&format!("walking {}", folders.root.display()));
    let epoch = marks::time_of(SystemTime::now());
    catalog
        .marks()?
        .begin(epoch)
        .map_err(|error| failed("ensure the seen table", &error))?;
    let before = items_in(catalog, &folders.library)
        .map_err(|error| failed("count the catalog before the walk", &error))?;

    let mut walk = Walk {
        catalog,
        folders,
        log,
        epoch,
        waiting: Rows::default(),
        sets: Sets::default(),
        items: 0,
        names: Vec::new(),
        unidentified: 0,
        found: Rows::default(),
    };
    read_all(
        folders.root.clone(),
        ending,
        |folder| folders.read_tree(folder),
        |rows| walk.take(rows),
    )?;
    walk.take(folders.people_ledger())?;
    let people = folders.root.join(CONTRIBUTORS);
    read_all(
        people,
        ending,
        |folder| folders.read_people(folder),
        |rows| walk.take(rows),
    )?;
    walk.write()?;

    if walk.found.not_text > 0 {
        log.line(&format!(
            "left out {} files and folders, because their names are not UTF-8",
            walk.found.not_text
        ));
    }
    if let Some(why) = incomplete(walk.found.read_error, walk.items, before) {
        log.line(&format!("incomplete walk: {why}, keeping the last counts"));
        return Err(INCOMPLETE.to_owned());
    }
    walk.waiting.sets = walk.sets.rows();
    walk.write()?;

    walk.found.reopened.log(log);
    let removed = match catalog.prune(&folders.library, epoch) {
        Ok(removed) => Some(removed),
        Err(error) => {
            // The next walk deletes the rows.
            log.line(&format!("full walk could not prune the catalog: {error}"));
            None
        }
    };
    let Walk {
        names,
        unidentified,
        found,
        ..
    } = walk;
    log.line(&complete(
        catalog,
        folders,
        found.titles,
        unidentified,
        removed,
        started.elapsed(),
    ));
    if let Some(line) = without_identity(folders, &names, unidentified) {
        log.line(&line);
    }
    Ok(Walked {
        removed,
        unidentified,
        found,
    })
}

/// How many items of a library the catalog has.
fn items_in(catalog: &Catalog, library: &str) -> Result<i64, String> {
    let count = "SELECT (SELECT count(*) FROM movies WHERE library = ?1) + (SELECT count(*) FROM series WHERE library = ?1) \
         + (SELECT count(*) FROM episodes WHERE library = ?1) + (SELECT count(*) FROM franchises WHERE library = ?1)";
    catalog
        .count(count, &[library.to_owned().into()])
        .map_err(|error| error.to_string())
}

fn incomplete(read_error: bool, items: usize, before: i64) -> Option<String> {
    if read_error {
        return Some("could not read the whole volume".to_owned());
    }
    let is_too_few = before > FEW && (items as f64) < LEAST_PART * before as f64;
    is_too_few.then(|| format!("read {items} of {before} cataloged items"))
}

fn complete(
    catalog: &Catalog,
    folders: &Folders,
    read: usize,
    unidentified: usize,
    removed: Option<usize>,
    took: Duration,
) -> String {
    let count = "SELECT (SELECT count(*) FROM movies WHERE library = ?1) + (SELECT count(*) FROM series WHERE library = ?1) \
         + (SELECT count(*) FROM franchises WHERE library = ?1)";
    // Two folders can be one title.
    let titles = catalog
        .count(count, &[folders.library.clone().into()])
        .unwrap_or(i64::try_from(read).unwrap_or(i64::MAX));
    let removed = removed.map_or("prune deferred".to_owned(), |removed| {
        format!("{removed} removed")
    });
    format!(
        "walk complete: {titles} titles from {read} folders, {unidentified} unidentified, {removed}, in {}",
        to_the_millisecond(took)
    )
}

fn without_identity(folders: &Folders, names: &[String], count: usize) -> Option<String> {
    let named: Vec<String> = names
        .iter()
        .map(|name| folders.opaque(name.as_ref()))
        .collect();
    let more = match count - named.len() {
        0 => String::new(),
        more => format!(", and {more} more"),
    };
    (count > 0).then(|| format!("unidentified folders: {}{more}", named.join(", ")))
}

/// A time such as `1m2.345s`.
fn to_the_millisecond(time: Duration) -> String {
    let milliseconds = (time.as_micros() + 500) / 1000;
    if (1..1000).contains(&milliseconds) {
        return format!("{milliseconds}ms");
    }
    let (minutes, rest) = (milliseconds / 60_000, milliseconds % 60_000);
    let fraction = format!("{:03}", rest % 1000);
    let seconds = match fraction.trim_end_matches('0') {
        "" => format!("{}s", rest / 1000),
        fraction => format!("{}.{fraction}s", rest / 1000),
    };
    match (minutes / 60, minutes % 60) {
        (0, 0) => seconds,
        (0, minutes) => format!("{minutes}m{seconds}"),
        (hours, minutes) => format!("{hours}h{minutes}m{seconds}"),
    }
}

impl Reopened {
    /// Logs what one folder says of its files.
    fn log_folder(&self, folders: &Folders, log: &Log) {
        for file in &self.replaced {
            let path = folders.opaque(file.path.as_ref());
            log.line(&format!(
                "replaced file {path}: {} bytes in the probe record, {} on the volume",
                file.recorded, file.found
            ));
        }
        for (path, why) in &self.skipped_shows {
            log.line(&format!("{}: {why}", folders.opaque(path.as_ref())));
        }
    }

    /// Logs how much work is open again, if any is.
    fn log(&self, log: &Log) {
        let missing: usize = self.missing.values().sum();
        if self.replaced.is_empty() && missing + self.reshown + self.gone == 0 {
            return;
        }
        let by_fact: Vec<String> = self
            .missing
            .iter()
            .map(|(fact, count)| format!("{count} {fact}"))
            .collect();
        let by_fact = if by_fact.is_empty() {
            String::new()
        } else {
            format!(" ({})", by_fact.join(", "))
        };
        log.line(&format!(
            "reopened the facts of {} replaced files, {missing} missing outputs{by_fact}, and {} art files of another show, \
             and left out {} attempts of files that are gone",
            self.replaced.len(),
            self.reshown,
            self.gone
        ));
    }

    pub(super) fn log_all(&self, folders: &Folders, log: &Log) {
        self.log_folder(folders, log);
        self.log(log);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_time_reads_as_go_writes_it() {
        for (milliseconds, text) in [
            (0, "0s"),
            (7, "7ms"),
            (1000, "1s"),
            (1230, "1.23s"),
            (62_005, "1m2.005s"),
            (3_600_000, "1h0m0s"),
            (3_723_400, "1h2m3.4s"),
        ] {
            assert_eq!(
                to_the_millisecond(Duration::from_millis(milliseconds)),
                text
            );
        }
        assert_eq!(to_the_millisecond(Duration::from_micros(1500)), "2ms");
    }

    #[test]
    fn a_walk_that_finds_half_of_the_items_is_incomplete() {
        let cases = [
            (true, 100, 100, Some("could not read the whole volume")),
            (false, 0, 8, None),
            (false, 4, 9, Some("read 4 of 9 cataloged items")),
            (false, 5, 10, None),
            (false, 0, 0, None),
        ];
        for (read_error, items, before, why) in cases {
            assert_eq!(incomplete(read_error, items, before).as_deref(), why);
        }
    }
}
