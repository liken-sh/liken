//! The datasets of IMDb. IMDb has no API: it publishes gzipped files with one row in each line,
//! and replaces each file every day. They are for personal and non-commercial use, so no image has
//! them, and a container downloads the files that its facts need.

mod cache;
mod rows;

use std::io::{self, BufReader, Read};
use std::path::PathBuf;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, SystemTime};

use flate2::bufread::MultiGzDecoder;
use volume::Volume;

use super::access::{Access, Block, NeedsKey};
use super::dates::time_of_a_header;
use crate::catalog::fact::Fact;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::http::{Request, Response, Transport};
use crate::log::Log;

pub use rows::Row;

pub const BLOCK: Block = Block {
    name: "imdb",
    base: "https://datasets.imdbws.com",
    // Between two files.
    pace: Duration::from_secs(1),
    key: NeedsKey::No,
    endpoint: false,
    facts: &[Fact::RatingImdb, Fact::Credits, Fact::AlternateTitles],
    // The datasets have about nine people of a title.
    fallback: &[Fact::Credits],
};

/// The files that the facts read.
pub const TITLE_RATINGS: &str = "title.ratings";
pub const TITLE_EPISODE: &str = "title.episode";
pub const TITLE_PRINCIPALS: &str = "title.principals";
pub const TITLE_AKAS: &str = "title.akas";
pub const NAME_BASICS: &str = "name.basics";

/// How long IMDb has for the headers of an answer. The body has no limit, because the largest file
/// has about 800 MB, and that takes minutes on a slow connection.
const ANSWER_TIME: Duration = Duration::from_secs(60);

/// How much of a file is read at once.
const CHUNK: usize = 128 * 1024;

/// Reads the files one after the other. It keeps no file in memory: each row goes to the caller, who
/// keeps what its gap needs.
pub struct Datasets {
    base: String,
    /// The directory on the node where the files stay between two Jobs.
    cache: Option<PathBuf>,
    transport: Arc<dyn Transport>,
    clock: Clock,
    ending: Ending,
    /// Lands the files in the cache.
    volume: Volume,
    log: Log,
    /// When the last request went out, as `Clock::running` counts.
    last: Mutex<Option<Duration>>,
}

impl Datasets {
    /// The base is empty for the address of IMDb, and the cache for a cluster without one.
    pub fn new(access: &Access, base: &str, cache: &str, volume: Volume, log: Log) -> Self {
        let base = if base.is_empty() { BLOCK.base } else { base };
        Self {
            base: base.strip_suffix('/').unwrap_or(base).to_owned(),
            cache: (!cache.is_empty()).then(|| cache.into()),
            transport: access.transport.clone(),
            clock: access.clock.clone(),
            ending: access.ending.clone(),
            volume,
            log,
            last: Mutex::default(),
        }
    }

    /// Gives every row of a file to the caller, and returns when IMDb last changed the file. When it
    /// fails, the caller has to drop the rows that it got.
    ///
    /// A cache that can't be used is a line in the log, and the rows then come from IMDb.
    pub fn read(
        &self,
        file: &str,
        keep: &mut dyn FnMut(Row<'_>),
    ) -> Result<Option<SystemTime>, String> {
        let read = match &self.cache {
            Some(cache) => {
                match cache::Place::locked(&cache.join(file), &self.clock, &self.ending) {
                    Ok(place) => self.read_through(&place, file, keep),
                    Err(error) => {
                        self.ending.check()?;
                        self.log.line(&format!("could not use the cache of {file}, so this run reads it from IMDb: {error}"));
                        self.stream(file, keep)
                    }
                }
            }
            None => self.stream(file, keep),
        };
        read.map_err(|error| format!("reading {file}: {error}"))
    }

    fn stream(
        &self,
        file: &str,
        keep: &mut dyn FnMut(Row<'_>),
    ) -> Result<Option<SystemTime>, String> {
        let answer = self.get(file, None)?;
        if answer.status != 200 {
            return Err(refused(file, &answer));
        }
        let changed = changed(&answer);
        self.rows_of(answer.body, keep)?;
        Ok(changed)
    }

    /// Asks for a file, and with the tag of a copy only for another one.
    fn get(&self, file: &str, tag: Option<&str>) -> Result<Response, String> {
        let last = *self.last.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(last) = last {
            let next = (last + BLOCK.pace).saturating_sub(self.clock.running());
            if !next.is_zero() {
                self.clock.wait(&self.ending, next)?;
            }
        }
        *self.last.lock().unwrap_or_else(PoisonError::into_inner) = Some(self.clock.running());
        let mut request = Request::get(format!("{}/{file}.tsv.gz", self.base), ANSWER_TIME);
        request.long_body = true;
        if let Some(tag) = tag {
            request.headers.push(("if-none-match", tag.to_owned()));
        }
        self.transport.send(&request)
    }

    /// Unpacks a file. The checksum and the length at its end are right when there is no error, so
    /// the file was complete.
    fn rows_of(&self, file: impl Read, keep: &mut dyn FnMut(Row<'_>)) -> Result<(), String> {
        let file = BufReader::with_capacity(CHUNK, UntilTheEnd(file, &self.ending));
        unpacked(file, keep).map_err(|error| error.to_string())
    }
}

fn unpacked(file: impl io::BufRead, keep: &mut dyn FnMut(Row<'_>)) -> io::Result<()> {
    rows::read(MultiGzDecoder::new(file), keep)
}

fn refused(file: &str, answer: &Response) -> String {
    format!("IMDb answered {} for {file}", answer.status)
}

fn changed(answer: &Response) -> Option<SystemTime> {
    answer.header("last-modified").and_then(time_of_a_header)
}

/// A file whose next read fails once the container has to stop.
struct UntilTheEnd<'a, R>(R, &'a Ending);

impl<R: Read> Read for UntilTheEnd<'_, R> {
    fn read(&mut self, into: &mut [u8]) -> io::Result<usize> {
        self.1
            .check()
            .map_err(|ended| io::Error::other(ended.to_string()))?;
        self.0.read(into)
    }
}

/// Gives the rows of a text, which has no heading, to a test of a fact.
#[cfg(test)]
pub fn rows_of_a_text(text: &str, keep: &mut dyn FnMut(Row<'_>)) {
    rows::read(format!("\n{text}").as_bytes(), keep).unwrap();
}

#[cfg(test)]
mod tests;
