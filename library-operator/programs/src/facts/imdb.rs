//! What the phase `nfo` reads from the datasets of IMDb: the ratings, the credits, and the
//! alternate titles.
//!
//! The phase knows its whole gap before it asks anybody. So it reads each file once, from start to
//! end, and keeps the rows of the gap. The reads begin with the container, each fact's in a thread
//! of its own, and the other facts run beside them. The credits read much more than the ratings.

mod alternates;
mod credits;
mod ratings;

use std::collections::HashMap;
use std::os::fd::AsFd;
use std::sync::{Arc, Mutex, MutexGuard, OnceLock, PoisonError};
use std::time::{Duration, SystemTime};

use sqlite_client::rusqlite::types::Value;
use volume::Time;

use super::nfo::answer::Answer;
use super::nfo::line::{Answerer, Asked, Unanswered};
use super::{FactRun, Work};
use crate::catalog::days;
use crate::catalog::fact::Fact;
use crate::catalog::gaps::rating_imdb_params;
use crate::ending::{EndNow, Ending};
use crate::environment::Environment;
use crate::providers::Block;
use crate::providers::imdb::{BLOCK, Datasets};
use credits::Credits;
pub use ratings::RatedEpisode;
use ratings::Ratings;

/// When IMDb last changed `title.ratings`, as the status of its provider says. The operator sets it
/// only where that provider answers the rating for this Library. It is empty before the status has
/// a time.
const RATINGS_MODIFIED_VARIABLE: &str = "IMDB_RATINGS_MODIFIED";
const ENDPOINT_VARIABLE: &str = "IMDB_ENDPOINT";
const CACHE_VARIABLE: &str = "IMDB_CACHE";

pub const RUNS: &[FactRun] = &[FactRun {
    fact: Fact::AlternateTitles,
    run: alternates::run,
}];

/// The last two parameters of the gap of `rating.imdb`.
///
/// The first is the time of the newest file: a rating that an older file gave, and a rating that
/// another program wrote, are a gap again. The second says that the gap has the episodes, which
/// only the datasets rate. Where no dataset answers the rating, the gap has neither.
pub fn gap_scope(environment: &Environment, now: SystemTime) -> Vec<Value> {
    let Some(modified) = environment.given(RATINGS_MODIFIED_VARIABLE) else {
        return rating_imdb_params(0, false);
    };
    let modified = days::time_of(modified).unwrap_or(now);
    rating_imdb_params(days::seconds(modified), true)
}

/// What one fact has from the datasets.
trait Rows: Default + Send + 'static {
    const FACT: Fact;
    /// What the run does without the rows.
    const LEAVES: &'static str;

    /// What to read for these titles of the gap.
    fn wanted(work: &Work, ids: &[String]) -> Result<Self, String>;
    fn is_empty(&self) -> bool;
    fn covers(&self, id: &str) -> bool;
    fn read(&mut self, work: &Arc<Work>, datasets: &Datasets) -> Result<(), String>;
    fn add(&mut self, other: Self);
}

/// The rows that the container read so far.
struct Reads<R> {
    datasets: Datasets,
    /// Ends when the first read does.
    first: Ending,
    held: Mutex<Held<R>>,
}

#[derive(Default)]
struct Held<R> {
    rows: R,
    /// Whether a read failed. The datasets then answer nothing more in this container.
    failed: bool,
}

impl<R: Rows> Reads<R> {
    /// Reads the gap, and then the files in a thread. A gap without a title sends no request.
    fn start(work: &Arc<Work>) -> Result<Arc<Self>, String> {
        let (first, done) = Ending::by_hand().map_err(|error| error.to_string())?;
        let reads = Arc::new(Self {
            datasets: datasets(work),
            first,
            held: Mutex::new(Held {
                rows: R::default(),
                failed: false,
            }),
        });
        match work.gap(R::FACT).and_then(|ids| R::wanted(work, &ids)) {
            Ok(rows) if rows.is_empty() => (),
            Ok(rows) => {
                let (reads, work) = (reads.clone(), work.clone());
                std::thread::spawn(move || reads.read_first(&work, rows, done));
            }
            // The pass reads the same gap, and says what is wrong with it.
            Err(_) => reads.locked().failed = true,
        }
        Ok(reads)
    }

    fn read_first(&self, work: &Arc<Work>, rows: R, done: EndNow) {
        self.read_more(work, rows);
        drop(done);
    }

    fn read_more(&self, work: &Arc<Work>, mut rows: R) {
        let read = rows.read(work, &self.datasets);
        let mut held = self.locked();
        match read {
            Ok(()) => held.rows.add(rows),
            Err(error) => {
                held.failed = true;
                drop(held);
                say_unread::<R>(work, &error);
            }
        }
    }

    fn locked(&self) -> MutexGuard<'_, Held<R>> {
        self.held.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// The rows once the first read ended, and none where one failed or the container has to stop.
    fn rows(&self, work: &Work) -> Option<MutexGuard<'_, Held<R>>> {
        work.ending.wait_for(&[self.first.as_fd()], None).ok()?;
        Some(self.locked()).filter(|held| !held.failed)
    }

    /// Reads the files again for the titles of a pass that no read covers yet, such as one that got
    /// its id during this Job.
    fn cover(&self, work: &Arc<Work>, ids: &[String]) {
        let missing: Vec<String> = match self.rows(work) {
            Some(held) => ids
                .iter()
                .filter(|id| !held.rows.covers(id))
                .cloned()
                .collect(),
            None => return,
        };
        if missing.is_empty() {
            return;
        }
        match R::wanted(work, &missing) {
            Ok(rows) => self.read_more(work, rows),
            Err(error) => {
                self.locked().failed = true;
                say_unread::<R>(work, &error);
            }
        }
    }
}

fn say_unread<R: Rows>(work: &Work, error: &str) {
    work.say(&format!(
        "could not read the IMDb datasets, so this run leaves the {}: {error}",
        R::LEAVES
    ));
}

/// The reads of a container. A fact whose sources do not have this provider has none.
#[derive(Default)]
struct OfTheContainer {
    ratings: OnceLock<Arc<Reads<Ratings>>>,
    credits: OnceLock<Arc<Reads<Credits>>>,
}

fn of(work: &Work) -> Arc<OfTheContainer> {
    work.kept(OfTheContainer::default)
}

fn datasets(work: &Work) -> Datasets {
    let text = |name: &str| work.environment.text(name);
    Datasets::new(
        &work.access,
        text(ENDPOINT_VARIABLE),
        text(CACHE_VARIABLE),
        work.volume.clone(),
        work.log.clone(),
    )
}

/// Starts the reads of the facts that the container runs, where the Library has this provider.
pub fn start_reads(work: &Arc<Work>, facts: &[Fact]) {
    if !work.sources().iter().any(|source| source == BLOCK.name) {
        return;
    }
    let of = of(work);
    if facts.contains(&Fact::Credits) {
        begin(work, &of.credits);
    }
    if facts.contains(&Fact::RatingImdb) {
        begin(work, &of.ratings);
    }
}

fn begin<R: Rows>(work: &Arc<Work>, place: &OnceLock<Arc<Reads<R>>>) {
    match Reads::start(work) {
        Ok(reads) => drop(place.set(reads)),
        Err(error) => say_unread::<R>(work, &error),
    }
}

/// Reads what a pass needs beside the first read.
pub fn cover(work: &Arc<Work>, fact: Fact, ids: &[String]) {
    let of = of(work);
    match fact {
        Fact::RatingImdb => of
            .ratings
            .get()
            .into_iter()
            .for_each(|reads| reads.cover(work, ids)),
        Fact::Credits => of
            .credits
            .get()
            .into_iter()
            .for_each(|reads| reads.cover(work, ids)),
        _ => (),
    }
}

/// An episode of the gap with its rating, and none where the datasets could not be read.
pub fn episode(work: &Work, id: &str) -> Option<RatedEpisode> {
    of(work).ratings.get()?.rows(work)?.rows.episode(id)
}

/// When the file was made that an attempt is about: where the datasets answered, and where they
/// were read and nobody answered.
pub fn time_of(work: &Work, fact: Fact, names: &[&'static str]) -> Time {
    let of = of(work);
    match of.ratings.get() {
        Some(reads)
            if fact == Fact::RatingImdb
                && (names.is_empty() || names == [BLOCK.name])
                && reads.first.came() =>
        {
            reads.locked().rows.modified()
        }
        _ => Time::default(),
    }
}

/// The answers from the rows that were kept. They wait for the first read.
pub struct Answers(Arc<Work>);

impl Answers {
    pub fn new(work: &Arc<Work>) -> Self {
        Self(work.clone())
    }
}

impl Answerer for Answers {
    fn block(&self) -> &'static Block {
        &BLOCK
    }

    fn answer(&self, fact: Fact, title: &Asked) -> Result<Option<Answer>, Unanswered> {
        let (of, imdb) = (of(&self.0), title.id(BLOCK.name));
        let mut answer = Answer::default();
        match fact {
            Fact::RatingImdb => {
                let Some(reads) = of.ratings.get() else {
                    return Ok(None);
                };
                answer.rating = reads
                    .rows(&self.0)
                    .ok_or(Unanswered::Spent)?
                    .rows
                    .rating(imdb);
                Ok(answer.rating.is_some().then_some(answer))
            }
            Fact::Credits => {
                let Some(reads) = of.credits.get() else {
                    return Ok(None);
                };
                let credits = reads
                    .rows(&self.0)
                    .ok_or(Unanswered::Spent)?
                    .rows
                    .of_a_title(imdb);
                Ok(credits.map(|credits| Answer { credits, ..answer }))
            }
            _ => Ok(None),
        }
    }
}

/// The id at IMDb of each item of the library that has one.
fn ids_at_imdb(work: &Work) -> Result<HashMap<String, String>, String> {
    let read = work.catalog.read(|connection| {
        let mut statement = connection.prepare_cached(
            "SELECT item, alias FROM aliases WHERE library = ? AND alias LIKE '%:imdb:%'",
        )?;
        let mut rows = statement.query([&work.library])?;
        let mut ids = HashMap::new();
        while let Some(row) = rows.next()? {
            let alias: String = row.get(1)?;
            let id = alias.rsplit(':').next().unwrap_or_default();
            ids.insert(row.get(0)?, id.to_owned());
        }
        Ok(ids)
    });
    read.map_err(|error| format!("reading the IMDb ids of {}: {error}", work.library))
}

/// The time since a moment of the clock, to the millisecond.
fn took(work: &Work, began: Duration) -> String {
    let took = work.clock.running().saturating_sub(began) + Duration::from_micros(500);
    format!(
        "{:?}",
        Duration::from_millis(u64::try_from(took.as_millis()).unwrap_or(u64::MAX))
    )
}

/// The time as a ledger has it, which leaves out the zero time.
fn time_or_none(at: Option<SystemTime>) -> Time {
    at.map_or_else(Time::default, Time::from)
}

/// Gives a container reads that have ended, with one episode, or with nothing for an empty id. The
/// texts are its title, its file, and its id at IMDb.
#[cfg(test)]
pub fn with_an_episode(
    work: &Arc<Work>,
    modified: SystemTime,
    id: &str,
    texts: (&str, &str, &str),
    rating: Option<super::nfo::answer::Rating>,
) {
    let (first, _) = Ending::by_hand().unwrap();
    let rows = Ratings::of_an_episode(modified, id, texts, rating);
    let reads = Reads {
        datasets: datasets(work),
        first,
        held: Mutex::new(Held {
            rows,
            failed: false,
        }),
    };
    assert!(of(work).ratings.set(Arc::new(reads)).is_ok());
}

#[cfg(test)]
mod tests;
