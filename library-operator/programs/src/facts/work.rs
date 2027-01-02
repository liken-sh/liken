//! What a fact works with: one library, its catalog, its volume, and the providers.

use std::any::{Any, TypeId};
use std::collections::{BTreeMap, HashMap};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, OnceLock, PoisonError};
use std::time::Duration;

use sqlite_client::rusqlite::types::Value;
use sqlite_client::rusqlite::{self, Row, params_from_iter};
use volume::ledger::Attempt;
use volume::names::Kind;
use volume::{Time, Volume};

use super::tallies::Tallies;
use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::fact::{Fact, result};
use crate::catalog::gaps::{self, ReopenTimes, Reopened};
use crate::cells;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::environment::Environment;
use crate::http::Agent;
use crate::log::Log;
use crate::opaque::opaque_path;
use crate::providers::{Access, Account, Block, accounts};
use crate::walk::{self, Folders};

/// The sources of the Library that are ready, in its order.
const SOURCES_VARIABLE: &str = "LIBRARY_SOURCES";
const LANGUAGES_VARIABLE: &str = "LIBRARY_LANGUAGES";
const DIALOGUE_LANGUAGES_VARIABLE: &str = "LIBRARY_DIALOGUE_LANGUAGES";
const REFRESH_VARIABLE: &str = "LIBRARY_REFRESH";

/// The path of the folder's own title in a ledger.
pub const SELF: &str = volume::names::SELF;

/// The key of a library in every row: `namespace/name`.
pub(super) fn library_of(environment: &Environment) -> String {
    format!(
        "{}/{}",
        environment.text("LIBRARY_NAMESPACE"),
        environment.text("LIBRARY_NAME")
    )
}

/// One container's work on one library. Its parts are shared, so a thread takes a clone of the
/// `Arc` that it is in.
pub struct Work {
    pub library: String,
    pub kind: Kind,
    /// The folder of the library on the volume.
    pub root: PathBuf,
    pub job: String,
    /// The name of the container, which is that of the phase.
    pub container: String,
    pub environment: Environment,
    pub log: Log,
    pub ending: Ending,
    pub clock: Clock,
    pub catalog: Catalog,
    pub volume: Volume,
    /// The languages that the household prefers, the first one most.
    pub languages: Vec<String>,
    /// The languages that the fact `dialogue` looks for.
    pub dialogue_languages: Vec<String>,
    pub access: Access,
    pub(super) folders: Folders,
    pub(super) tallies: Tallies,
    reopened: ReopenTimes,
    /// The folders that this Job is about, relative to the root, and none for the whole library.
    scopes: Vec<String>,
    /// When the phase starts no more work, as `Clock::running` counts.
    stop_starting: OnceLock<Duration>,
    kept: Mutex<HashMap<TypeId, Kept>>,
}

/// What the facts of a container share, made by the first one that asks.
type Kept = Arc<OnceLock<Arc<dyn Any + Send + Sync>>>;

/// A movie or a series, as its row says.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Title {
    pub id: String,
    /// Its folder, relative to the root.
    pub path: String,
    pub name: String,
    /// 0 where none is known.
    pub year: i64,
    /// The length, and 0 where none is known.
    pub seconds: i64,
}

impl Work {
    pub(super) fn new(
        program: &Program,
        catalog: Catalog,
        folders: Folders,
        container: &str,
        tallies: Tallies,
    ) -> Self {
        let environment = program.environment.clone();
        let job = environment.text("JOB_NAME").to_owned();
        let counts = tallies.clone();
        Self {
            library: folders.library.clone(),
            kind: folders.kind,
            root: folders.root.clone(),
            container: container.to_owned(),
            log: program.log.with_root(&folders.root.to_string_lossy()),
            ending: program.ending.clone(),
            clock: program.clock.clone(),
            catalog,
            volume: volume_of(&environment, &job, container),
            languages: environment.names(LANGUAGES_VARIABLE),
            dialogue_languages: environment.names(DIALOGUE_LANGUAGES_VARIABLE),
            access: Access {
                transport: Arc::new(Agent::new()),
                clock: program.clock.clone(),
                ending: program.ending.clone(),
                counted: Arc::new(move |counted| counts.request(counted)),
            },
            reopened: ReopenTimes::parse(environment.text(REFRESH_VARIABLE)),
            scopes: scopes_of(&folders, &walk::asked_folders(&environment), &program.log),
            stop_starting: OnceLock::new(),
            kept: Mutex::default(),
            folders,
            tallies,
            job,
            environment,
        }
    }

    /// A test has its own providers.
    #[cfg(test)]
    pub(super) fn sending_to(mut self, transport: Arc<dyn crate::http::Transport>) -> Self {
        self.access.transport = transport;
        self
    }

    // --- The gap, and the titles in it.

    /// The ids or the paths that a fact has to work on, in the order of its query.
    pub fn gap(&self, fact: Fact) -> Result<Vec<String>, String> {
        let own = match fact {
            Fact::RatingImdb => Some(super::imdb::gap_scope(&self.environment, self.clock.now())),
            _ => None,
        };
        self.gap_with(fact, own)
    }

    /// The gap with other values for the last parameters of its query, which are a fact's own.
    pub fn gap_with(&self, fact: Fact, own: Option<Vec<Value>>) -> Result<Vec<String>, String> {
        self.rows(fact, own, |row| row.get(0))
    }

    /// The rows of the gap of a fact whose query selects more than one column.
    pub(super) fn rows<T>(
        &self,
        fact: Fact,
        own: Option<Vec<Value>>,
        read: impl Fn(&Row<'_>) -> rusqlite::Result<T>,
    ) -> Result<Vec<T>, String> {
        let mut params = gaps::params(fact, &self.library, self.clock.now(), self.reopened(fact));
        if let Some(own) = own {
            params.truncate(params.len() - own.len());
            params.extend(own);
        }
        let found = self
            .catalog
            .rows(gaps::query(fact), params_from_iter(&params), read);
        found.map_err(|error| {
            format!(
                "reading the {} gap of {}: {error}",
                fact.name(),
                self.library
            )
        })
    }

    /// The times of `spec.refresh` and `spec.retry` of a fact.
    pub fn reopened(&self, fact: Fact) -> Reopened {
        self.reopened.of(fact)
    }

    /// The first column of each row of a query.
    pub fn texts(&self, sql: &str, params: Vec<Value>) -> Result<Vec<String>, String> {
        self.catalog
            .column(sql, &params)
            .map_err(|error| error.to_string())
    }

    /// Whether this Job is about a path of the library. A Job that a webhook asked for is about the
    /// folders that the webhook named.
    pub fn in_scope(&self, path: &str) -> bool {
        let under = |scope: &String| {
            path.strip_prefix(scope.as_str())
                .is_some_and(|rest| rest.is_empty() || rest.starts_with('/'))
        };
        self.scopes.is_empty() || self.scopes.iter().any(under)
    }

    pub(super) fn stop_starting_after(&self, time: Duration) {
        let _ = self.stop_starting.set(self.clock.running() + time);
    }

    /// Whether the phase may start one more title or file. At its time limit it finishes the one
    /// that it has.
    pub fn may_start(&self) -> bool {
        self.time_to_start() != Some(Duration::ZERO)
    }

    /// The time that is left until the limit, and nothing for a phase without one.
    pub fn time_to_start(&self) -> Option<Duration> {
        self.stop_starting
            .get()
            .map(|limit| limit.saturating_sub(self.clock.running()))
    }

    /// The title with an id. It is none for one that left the catalog since the gap was read, for one
    /// whose path did not reach this copy yet, because the fact would write its files at the root, and
    /// for one whose path is not UTF-8.
    pub fn title(&self, id: &str) -> Result<Option<Title>, String> {
        let table = if id.starts_with("movie:") {
            "movies"
        } else {
            "series"
        };
        let query = format!(
            "SELECT path, title, released, duration FROM {table} WHERE library = ? AND id = ?"
        );
        let found = self
            .catalog
            .first(&query, [self.library.as_str(), id], |row| {
                Ok(Title {
                    id: id.to_owned(),
                    path: row.get(0)?,
                    name: row.get(1)?,
                    year: nfo::leading_year(&row.get::<_, String>(2)?),
                    seconds: row.get(3)?,
                })
            });
        Ok(found
            .map_err(|error| error.to_string())?
            .filter(|title| !title.path.is_empty()))
    }

    /// The ids of the providers that a title had in its `.nfo` file when it was last read.
    pub fn title_ids(&self, id: &str) -> Result<BTreeMap<String, String>, String> {
        let names = self.texts(
            "SELECT alias FROM aliases WHERE library = ? AND item = ?",
            cells![self.library.clone(), id.to_owned()],
        )?;
        let id_of = |name: &String| {
            let (_, rest) = name.split_once(':')?;
            let (provider, id) = rest.split_once(':')?;
            (provider != "path").then(|| (provider.to_owned(), id.to_owned()))
        };
        Ok(names.iter().filter_map(id_of).collect())
    }

    /// A path of the catalog on the volume.
    pub fn folder(&self, path: &str) -> PathBuf {
        self.root.join(path)
    }

    /// The folder of the title or the series that a path is in, or the path itself where there is
    /// none.
    pub fn title_folder(&self, path: &Path) -> PathBuf {
        volume::title_folder_of(&self.root, self.kind, path).unwrap_or_else(|| path.to_owned())
    }

    /// The `.nfo` file of a title, and the name of its root element.
    pub fn nfo_file(&self, folder: &Path) -> (PathBuf, &'static str) {
        match self.kind {
            Kind::Series => (folder.join("tvshow.nfo"), nfo::ROOT_SERIES),
            Kind::Movies | Kind::Franchises => (folder.join("movie.nfo"), nfo::ROOT_MOVIE),
        }
    }

    pub fn now(&self) -> Time {
        Time::from(self.clock.now())
    }

    // --- The outcome.

    /// Notes one attempt at the entry of a folder's ledger, and writes its row. Every outcome is
    /// noted, so a title without an answer isn't asked about in every run.
    pub fn attempt(&self, folder: &Path, fact: Fact, entry: &str, result: &str) {
        self.count(fact, result);
        let at = self.now();
        let noted = self.volume.update_ledger(folder, fact.name(), |ledger| {
            ledger.note_attempt(Attempt {
                path: entry.to_owned(),
                at,
                result: result.to_owned(),
                ..Attempt::default()
            });
        });
        if let Err(error) = noted {
            let entry = self.named(folder.join(entry));
            self.say(&format!(
                "could not record the {} attempt at {entry}: {error}",
                fact.name()
            ));
        }
        self.write_rows(fact, folder, result == result::FOUND);
    }

    /// Counts one attempt for the metrics.
    pub fn count(&self, fact: Fact, result: &str) {
        self.count_all(fact, result, 1);
    }

    pub fn count_all(&self, fact: Fact, result: &str, count: usize) {
        self.tallies.attempts(fact.name(), result, count);
    }

    /// Adds to a metric of a fact's own. The labels are `name=value`, in the order of the names, with
    /// commas between them.
    pub fn count_in(&self, metric: &'static str, labels: String, value: f64) {
        self.tallies.add(metric, labels, value);
    }

    /// Edits an `.nfo` file under its lock, because three phases edit the file of one title. The
    /// edit gets a document with a title where there is no file yet, or one without an element.
    /// It returns none to leave the file alone.
    pub fn edit_nfo(
        &self,
        path: &Path,
        root: &str,
        title: &str,
        mut edit: impl FnMut(&[u8]) -> Result<Option<Vec<u8>>, volume::Error>,
    ) -> Result<(), volume::Error> {
        let _lock = self.volume.lock_nfo(path)?;
        self.volume.update(path, |held| {
            match held.filter(|held| nfo::has_root_element(held)) {
                Some(document) => edit(document),
                None => edit(&nfo::minimal(root, title)),
            }
        })?;
        Ok(())
    }

    // --- The log.

    /// Writes a line to the log. Its paths and its addresses become opaque.
    pub fn say(&self, line: &str) {
        self.log.line(line);
    }

    /// A path of the library as a line may have it.
    pub fn named(&self, path: impl AsRef<Path>) -> String {
        opaque_path(
            &self.root.to_string_lossy(),
            &path.as_ref().to_string_lossy(),
        )
    }

    // --- The providers, and what the facts of a container share.

    pub fn sources(&self) -> Vec<String> {
        self.environment.names(SOURCES_VARIABLE)
    }

    /// The accounts of these blocks that the sources name, in the order of the sources.
    pub fn accounts(&self, sources: &[String], blocks: &[&'static Block]) -> Vec<Account> {
        accounts(&self.environment, sources, blocks)
    }

    /// The account of a provider that a fact can't do without, whatever the sources name.
    pub fn account(&self, fact: Fact, block: &'static Block) -> Result<Account, String> {
        let found = self.accounts(&[block.name.to_owned()], &[block]).pop();
        found.ok_or_else(|| {
            let variable = format!("{}_TOKEN", block.name.to_uppercase());
            format!(
                "{variable} is empty, and the {} fact cannot ask a provider without it",
                fact.name()
            )
        })
    }

    /// The one value of a type that lives as long as the container. The first caller makes it, such
    /// as a client whose provider said that its allowance of the day is used up.
    pub fn kept<T: Any + Send + Sync>(&self, make: impl FnOnce() -> T) -> Arc<T> {
        let place = self
            .kept
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .entry(TypeId::of::<T>())
            .or_default()
            .clone();
        let value = place.get_or_init(|| Arc::new(make())).clone();
        value
            .downcast()
            .unwrap_or_else(|_| unreachable!("a value is kept under its own type"))
    }
}

/// The containers of one Job write beside the same titles at the same time, so the names of their
/// temporary files have the container too.
fn volume_of(environment: &Environment, job: &str, container: &str) -> Volume {
    let writer = if job.is_empty() || container.is_empty() {
        job.to_owned()
    } else {
        format!("{job}-{container}")
    };
    let locks = environment.text(crate::phases::PHASES_VARIABLE);
    if locks.is_empty() {
        Volume::new(&writer)
    } else {
        Volume::new(&writer).with_locks(Path::new(locks))
    }
}

/// The title folders that a Job is about. A webhook can name a video, and the pictures and the
/// `.nfo` file are in the folder of the title.
///
/// A folder that the volume doesn't have makes the Job about the whole library: a folder that moved
/// still has gaps somewhere. So does one that no title folder holds, such as the root.
fn scopes_of(folders: &Folders, asked: &[String], log: &Log) -> Vec<String> {
    let mut scopes = Vec::new();
    for path in asked {
        let Some(absolute) = walk::on_the_volume(&folders.root, path) else {
            let named = opaque_path(&folders.root.to_string_lossy(), path);
            log.line(&format!(
                "could not map {named} onto the volume, working over the whole library"
            ));
            return Vec::new();
        };
        let title = volume::title_folder_of(&folders.root, folders.kind, &absolute);
        let Some(title) = title
            .as_deref()
            .and_then(|title| title.strip_prefix(&folders.root).ok())
        else {
            return Vec::new();
        };
        scopes.push(title.to_string_lossy().into_owned());
    }
    scopes
}

#[cfg(test)]
mod tests;
