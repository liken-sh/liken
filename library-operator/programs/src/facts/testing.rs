//! What a test of a fact runs on: a library in a temporary folder, a catalog with the fake agent, a
//! clock by hand, and providers that answer from a list.

use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime};

use sqlite_client::rusqlite::types::Value;
use sqlite_clienttest::Database;
use volume::names::Kind;

use super::columns;
use super::tallies::Tallies;
use super::{FactRun, Work};
use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::table::Statement;
use crate::cells;
use crate::clock::Clock;
use crate::ending::{EndNow, Ending};
use crate::environment::Environment;
use crate::http::{Request, Response};
use crate::log::{Lines, Log};
use crate::walk::{self, Folders};

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");

/// 2026-12-01, at noon.
const NOW: Duration = Duration::from_secs(1_796_126_400);

/// The most variables of a test.
const VARIABLES: usize = 32;

/// The status and the body of each answer, by the path, or by the path with its query.
type Answers = Arc<Mutex<BTreeMap<String, (u16, Vec<u8>)>>>;

pub(crate) struct Rig {
    pub database: Database,
    pub clock: Clock,
    pub ending: Ending,
    /// Dropped, it ends the program.
    pub end: Option<EndNow>,
    pub log: Log,
    catalog: Catalog,
    kind: Kind,
    directory: tempfile::TempDir,
    variables: Vec<(String, String)>,
    answers: Answers,
    requests: Arc<Mutex<Vec<String>>>,
    lines: Lines,
}

impl Rig {
    pub fn new(kind: Kind) -> Self {
        let (ending, end) = Ending::by_hand().unwrap();
        let (directory, database) = (tempfile::tempdir().unwrap(), Database::new(SCHEMA));
        let (log, lines) = Log::in_memory();
        fs::create_dir(directory.path().join("library")).unwrap();
        let marks = directory.path().join("marks.sqlite");
        let catalog = Catalog::open(database.dir(), Some(&marks), &ending).unwrap();
        Self {
            database,
            clock: Clock::by_hand(SystemTime::UNIX_EPOCH + NOW),
            ending,
            end: Some(end),
            log,
            catalog,
            kind,
            directory,
            variables: Vec::new(),
            answers: Answers::default(),
            requests: Arc::default(),
            lines,
        }
    }

    /// Sets a variable of the container.
    pub fn with(mut self, name: &str, value: &str) -> Self {
        self.variables.push((name.to_owned(), value.to_owned()));
        self
    }

    pub fn root(&self) -> PathBuf {
        self.directory.path().join("library")
    }

    /// A directory beside the library, such as the volume of the phases or a cache.
    pub fn beside(&self, name: &str) -> PathBuf {
        let path = self.directory.path().join(name);
        fs::create_dir_all(&path).unwrap();
        path
    }

    pub fn program(&self) -> Program {
        let root = self.root();
        let marks = self.directory.path().join("marks.sqlite");
        let mut variables = vec![
            ("LIBRARY_NAMESPACE", "house"),
            ("LIBRARY_NAME", "films"),
            ("LIBRARY_ROOT", root.to_str().unwrap()),
            ("LIBRARY_KIND", self.kind.name()),
            ("LIBRARY_WORKER", "enrich"),
            (
                "LIBRARY_CATALOG_DATABASE",
                self.database.dir().to_str().unwrap(),
            ),
            ("LIBRARY_WALK_MARKS", marks.to_str().unwrap()),
            ("JOB_NAME", "films-1"),
        ];
        variables.extend(
            self.variables
                .iter()
                .map(|(name, value)| (name.as_str(), value.as_str())),
        );
        variables.resize(VARIABLES, ("", ""));
        Program {
            environment: Environment::from(
                <[(&str, &str); VARIABLES]>::try_from(variables).unwrap(),
            ),
            log: self.log.clone(),
            ending: self.ending.clone(),
            clock: self.clock.clone(),
        }
    }

    /// The library, which has its root in a temporary folder and not in the mount of a container.
    pub fn folders(&self) -> Folders {
        let mut folders = Folders::of_the_container(&self.program().environment).unwrap();
        folders.root = self.root();
        folders
    }

    /// The work of one container, with the providers of this rig.
    pub fn work(&self) -> Arc<Work> {
        let program = self.program();
        let folders = self.folders();
        let tallies = Tallies::new(&program, &self.catalog, "enrich", "facts");
        let (answers, requests) = (self.answers.clone(), self.requests.clone());
        let transport = move |request: &Request| answer(&answers, &requests, request);
        let work = Work::new(&program, self.catalog.clone(), folders, "facts", tallies);
        Arc::new(work.sending_to(Arc::new(transport)))
    }

    /// Runs one pass of a fact.
    pub fn run(&self, runs: &[FactRun], name: &str) -> Result<(), String> {
        self.run_with(&self.work(), runs, name)
    }

    /// Runs one pass in a container that did some before.
    pub fn run_with(&self, work: &Arc<Work>, runs: &[FactRun], name: &str) -> Result<(), String> {
        (runs.iter().find(|run| run.fact.name() == name).unwrap().run)(work)
    }

    // --- The volume.

    /// Writes a file of the library, with the folders above it.
    pub fn write(&self, path: &str, content: &str) -> PathBuf {
        let path = self.root().join(path);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(&path, content).unwrap();
        path
    }

    pub fn read(&self, path: &str) -> String {
        fs::read_to_string(self.root().join(path)).unwrap()
    }

    pub fn has(&self, path: &str) -> bool {
        self.root().join(path).exists()
    }

    /// Reads every title and every person into the catalog, as the walk does.
    pub fn walk(&self) {
        let work = self.work();
        for folder in folders_in(&self.root()) {
            work.rescan(&folder);
        }
        for bucket in folders_in(&self.root().join(".contributors")) {
            for person in folders_in(&bucket) {
                let path = person
                    .strip_prefix(self.root())
                    .unwrap()
                    .to_str()
                    .unwrap()
                    .to_owned();
                let rows = work.folders.contributor(&person);
                let of_the_person = |table| {
                    Statement::new(
                        format!("DELETE FROM {table} WHERE path = ?"),
                        cells![path.clone()],
                    )
                };
                let gone =
                    ["contributors", "contributor_ids", "contributor_aliases"].map(of_the_person);
                let person = columns::new_person(&work.library, &rows).statements;
                work.catalog
                    .apply(&[gone.to_vec(), person].concat())
                    .unwrap();
                work.write_attempts(&rows.attempts).unwrap();
            }
        }
    }

    /// Reads the whole library, as the first container of a Job does, and deletes the rows of what
    /// is gone from it.
    pub fn walk_everything(&self) {
        let work = self.work();
        walk::full(&work.catalog, &work.folders, &self.ending, &self.log).unwrap();
    }

    /// Changes the catalog in one write, as another phase does.
    pub fn set(&self, sql: &str) {
        let change = Statement::new(sql.to_owned(), cells![]);
        self.catalog.apply(&[change]).unwrap();
    }

    // --- The providers.

    pub fn answer(&self, path: &str, body: &serde_json::Value) {
        self.answer_with(path, 200, body.to_string().as_bytes());
    }

    pub fn answer_with(&self, path: &str, status: u16, body: &[u8]) {
        self.answers
            .lock()
            .unwrap()
            .insert(path.to_owned(), (status, body.to_owned()));
    }

    /// The paths of the requests since the last call, with their queries.
    pub fn requests(&self) -> Vec<String> {
        std::mem::take(&mut *self.requests.lock().unwrap())
    }

    // --- What came of it.

    pub fn lines(&self) -> Vec<String> {
        self.lines.take()
    }

    /// The first column of a query, as text.
    pub fn column(&self, sql: &str) -> Vec<String> {
        let connection = self.database.connect();
        let mut statement = connection.prepare(sql).unwrap();
        let text = |value: Value| match value {
            Value::Text(text) => text,
            Value::Integer(number) => number.to_string(),
            Value::Real(number) => number.to_string(),
            Value::Null | Value::Blob(_) => String::new(),
        };
        let rows = statement.query_map([], |row| row.get(0).map(text)).unwrap();
        rows.collect::<Result<_, _>>().unwrap()
    }

    /// The result of the last attempt of a fact, by its item.
    pub fn results(&self, fact: &str) -> Vec<String> {
        self.column(&format!(
            "SELECT item || ' ' || result FROM attempts WHERE concern = '{fact}' ORDER BY item"
        ))
    }
}

fn answer(
    answers: &Answers,
    requests: &Mutex<Vec<String>>,
    request: &Request,
) -> Result<Response, String> {
    let after_the_scheme = request
        .address
        .split_once("://")
        .map_or("", |(_, rest)| rest);
    let path = after_the_scheme
        .find('/')
        .map_or("/", |at| &after_the_scheme[at..]);
    requests.lock().unwrap().push(path.to_owned());
    let held = answers.lock().unwrap();
    let held = held.get(path).or_else(|| held.get(path.split('?').next()?));
    let (status, body) = held
        .cloned()
        .unwrap_or((404, b"nobody gave this rig an answer".to_vec()));
    Ok(Response {
        status,
        headers: Vec::new(),
        body: Box::new(std::io::Cursor::new(body)),
    })
}

fn folders_in(path: &Path) -> Vec<PathBuf> {
    let entries = fs::read_dir(path)
        .into_iter()
        .flatten()
        .map(|entry| entry.unwrap().path());
    let hidden = |path: &Path| {
        path.file_name()
            .unwrap()
            .as_encoded_bytes()
            .starts_with(b".")
    };
    let mut folders: Vec<PathBuf> = entries
        .filter(|path| path.is_dir() && !hidden(path))
        .collect();
    folders.sort();
    folders
}
