//! The fact `marks`: where the intro, the recap, the credits, and the preview of each video are, as
//! the providers have them. The ledger gets every span of every provider. `marks::estimate` makes one
//! answer of them.

use std::collections::BTreeMap;
use std::fs;
use std::path::Path;
use std::sync::Arc;

use nfo::Show;
use sqlite_client::rusqlite::Row;
use volume::ledger::{Attempt, Mark};
use volume::names::liken_folder_for;
use volume::{Ledger, Names};

use super::{FactRun, Work};
use crate::catalog::fact::{Fact, result};
use crate::marks::question::Question;
use crate::providers::introdb::{self, IntroDb};
use crate::providers::theintrodb::{self, TheIntroDb};
use crate::providers::{Access, Account, Failed};
use crate::walk::names::season_of_a_folder;

pub const RUNS: &[FactRun] = &[FactRun {
    fact: Fact::Marks,
    run,
}];

/// The name of the ledger.
const NAME: &str = "marks";

/// The files of a season have one ledger, so they are asked about one after the other.
fn run(work: &Arc<Work>) -> Result<(), String> {
    let mut providers = Providers::of(work)?;
    let paths = work.gap(Fact::Marks)?;
    let (mut reached, mut found) = (0, 0);
    for path in &paths {
        work.ending.check()?;
        if providers.are_spent() {
            let left = paths.len() - reached;
            work.say(&format!(
                "every provider of the marks fact has spent its allowance for the day, and {left} files wait for a later run"
            ));
            break;
        }
        reached += 1;
        if !work.in_scope(path) {
            continue;
        }
        // A file can leave while the Job runs.
        let Some(file) = file_at(work, path)? else {
            continue;
        };
        found += usize::from(ask(work, &mut providers, path, file));
    }
    work.say(&format!(
        "found the marks of {found} of the {} files the gap held",
        paths.len()
    ));
    Ok(())
}

/// A file of the gap, as the catalog has it.
struct File {
    question: Question,
    episodes: usize,
}

fn file_at(work: &Work, path: &str) -> Result<Option<File>, String> {
    let query = "SELECT files.duration_ms, IFNULL(movies.id, ''), IFNULL(episodes.series, ''),
           IFNULL(episodes.season, 0), IFNULL(episodes.episode, 0)
         FROM files
         JOIN file_items ON file_items.library = files.library AND file_items.path = files.path
         LEFT JOIN movies ON movies.library = file_items.library AND movies.id = file_items.item
         LEFT JOIN episodes ON episodes.library = file_items.library AND episodes.id = file_items.item
         WHERE files.library = ? AND files.path = ? AND (movies.id IS NOT NULL OR episodes.id IS NOT NULL)
         ORDER BY episodes.season, episodes.episode";
    let of_a_row = |row: &Row<'_>| {
        let (movie, series): (String, String) = (row.get(1)?, row.get(2)?);
        let question = Question {
            is_movie: !movie.is_empty(),
            season: row.get(3)?,
            episode: row.get(4)?,
            duration: row.get(0)?,
            ..Question::default()
        };
        Ok((movie + &series, question))
    };
    let found = work.catalog.read(|connection| {
        let mut statement = connection.prepare_cached(query)?;
        let rows = statement.query_map([work.library.as_str(), path], of_a_row)?;
        Ok(rows.collect::<Result<Vec<_>, _>>()?)
    });
    let found = found.map_err(|error| error.to_string())?;
    let episodes = found.len();
    let Some((title, question)) = found.into_iter().next() else {
        return Ok(None);
    };
    Ok(Some(File {
        question: Question {
            ids: work.title_ids(&title)?,
            ..question
        },
        episodes,
    }))
}

/// Asks about one file and notes the answer. It says whether there is a mark.
///
/// The marks of an episode are times in a file with that episode alone. So nobody is asked about a
/// file with two, and its attempt found nothing.
fn ask(work: &Work, providers: &mut Providers, path: &str, file: File) -> bool {
    let absolute = work.folder(path);
    let (folder, entry) = liken_folder_for(work.kind, &absolute);
    let named = work.named(path);
    let earlier = volume::earlier_file_at(work.kind, &absolute).unwrap_or_else(|error| {
        work.say(&format!(
            "could not read the probe record of {named}: {error}"
        ));
        0
    });
    let mut question = file.question;
    if !question.is_movie {
        match shows_of(absolute.parent().unwrap_or(Path::new("."))) {
            Ok(shows) => question.shows = shows,
            Err(error) => {
                work.say(&format!(
                    "could not read the season mapping of {named}: {error}"
                ));
                record(
                    work,
                    &folder,
                    &entry,
                    &Answers::default(),
                    result::ERROR,
                    earlier,
                    "",
                );
                return false;
            }
        }
    }
    let show = signature(&question.shows);
    if file.episodes > 1 {
        record(
            work,
            &folder,
            &entry,
            &Answers::default(),
            result::NOTHING,
            earlier,
            &show,
        );
        return false;
    }
    let answers = providers.ask(&question);
    if let Some(failed) = &answers.failed {
        work.say(&format!("could not read the marks of {named}: {failed}"));
    }
    record(
        work,
        &folder,
        &entry,
        &answers,
        answers.result(),
        earlier,
        &show,
    );
    !answers.marks.is_empty()
}

/// The shows that the `season.nfo` of an episode's folder names. A folder that is no season has none.
fn shows_of(folder: &Path) -> Result<BTreeMap<String, Show>, String> {
    let name = folder.file_name().unwrap_or_default().to_string_lossy();
    let Some(season) = season_of_a_folder(&name) else {
        return Ok(BTreeMap::new());
    };
    match fs::read(folder.join("season.nfo")) {
        Ok(document) => Ok(nfo::read_season_shows(&document, season).0),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(BTreeMap::new()),
        Err(error) => Err(error.to_string()),
    }
}

/// The shows as a text for the attempt. With another one, the marks are those of another show.
fn signature(shows: &BTreeMap<String, Show>) -> String {
    let parts: Vec<String> = shows
        .iter()
        .map(|(provider, show)| format!("{provider}:{}:{}", show.id, show.season))
        .collect();
    parts.join(",")
}

/// Writes the marks and the attempt. The marks of a provider that answered take the place of those
/// that it gave before. A provider without an answer keeps its marks.
///
/// When the last attempt was about an earlier file at the path, or about another show, every mark of
/// it goes, whoever gave it.
fn record(
    work: &Work,
    folder: &Path,
    entry: &str,
    answers: &Answers,
    result: &str,
    earlier: i64,
    show: &str,
) {
    work.count(Fact::Marks, result);
    let at = work.now();
    let written = work.volume.update_ledger(folder, NAME, |ledger| {
        if is_about_another(ledger, entry, earlier, show) {
            ledger.marks.retain(|mark| mark.path != entry);
        }
        replace(&mut ledger.marks, entry, answers);
        ledger.note_attempt(Attempt {
            path: entry.to_owned(),
            at,
            result: result.to_owned(),
            provider: Names(answers.with_marks.clone()),
            show: show.to_owned(),
            ..Attempt::default()
        });
    });
    if let Err(error) = written {
        work.say(&format!(
            "could not record the marks attempt at {}: {error}",
            work.named(folder.join(entry))
        ));
    }
    work.write_rows(Fact::Marks, folder, result != result::ERROR);
}

fn is_about_another(ledger: &Ledger, entry: &str, earlier: i64, show: &str) -> bool {
    (earlier > 0 && !ledger.attempted_since(entry, earlier))
        || ledger
            .attempt_at(entry)
            .is_some_and(|attempt| attempt.show != show)
}

/// The new marks go where the first of the old ones was, or after the last mark of the file.
fn replace(held: &mut Vec<Mark>, entry: &str, answers: &Answers) {
    let is_old = |mark: &Mark| {
        mark.path == entry
            && answers
                .answered
                .iter()
                .any(|provider| *provider == mark.source)
    };
    let first = held.iter().position(is_old);
    held.retain(|mark| !is_old(mark));
    let after_the_last = || {
        held.iter()
            .rposition(|mark| mark.path == entry)
            .map(|last| last + 1)
    };
    let at = first.or_else(after_the_last).unwrap_or(held.len());
    let marks = answers.marks.iter().cloned().map(|mark| Mark {
        path: entry.to_owned(),
        ..mark
    });
    held.splice(at..at, marks);
}

enum Client {
    TheIntroDb(TheIntroDb),
    IntroDb(IntroDb),
}

impl Client {
    fn marks(&self, question: &Question) -> Result<Vec<Mark>, Failed> {
        match self {
            Self::TheIntroDb(client) => client.marks(question),
            Self::IntroDb(client) => client.marks(question),
        }
    }
}

struct Provider {
    name: &'static str,
    client: Client,
    /// Its allowance for the day is used up, so it isn't asked again in this run.
    is_spent: bool,
}

struct Providers(Vec<Provider>);

/// What the providers say about one file.
#[derive(Default)]
struct Answers {
    marks: Vec<Mark>,
    with_marks: Vec<String>,
    /// Those with an answer, also where it has no mark.
    answered: Vec<&'static str>,
    failed: Option<Failed>,
    is_partial: bool,
}

impl Providers {
    fn of(work: &Work) -> Result<Self, String> {
        let accounts = work.accounts(&work.sources(), &[&theintrodb::BLOCK, &introdb::BLOCK]);
        if accounts.is_empty() {
            return Err(
                "no provider reached this container, and the marks fact cannot ask without one"
                    .to_owned(),
            );
        }
        Ok(Self(
            accounts
                .iter()
                .map(|account| Provider::of(&work.access, account))
                .collect(),
        ))
    }

    fn are_spent(&self) -> bool {
        self.0.iter().all(|provider| provider.is_spent)
    }

    fn ask(&mut self, question: &Question) -> Answers {
        let mut answers = Answers::default();
        for provider in &mut self.0 {
            if provider.is_spent {
                answers.is_partial = true;
                continue;
            }
            match provider.client.marks(question) {
                Ok(marks) => {
                    answers.answered.push(provider.name);
                    if !marks.is_empty() {
                        answers.with_marks.push(provider.name.to_owned());
                        answers.marks.extend(marks);
                    }
                }
                Err(failed) => {
                    answers.is_partial = true;
                    provider.is_spent = failed.answered_with(429);
                    answers.failed.get_or_insert(failed);
                }
            }
        }
        answers
    }
}

impl Provider {
    fn of(access: &Access, account: &Account) -> Self {
        let name = account.block.name;
        let client = if name == introdb::BLOCK.name {
            Client::IntroDb(IntroDb::new(access, account))
        } else {
            Client::TheIntroDb(TheIntroDb::new(access, account))
        };
        Self {
            name,
            client,
            is_spent: false,
        }
    }
}

impl Answers {
    /// A file without the answer of every provider is asked about again after the time for an error.
    fn result(&self) -> &'static str {
        match self {
            _ if self.answered.is_empty() => result::ERROR,
            _ if self.is_partial => result::PARTIAL,
            _ if self.marks.is_empty() => result::NOTHING,
            _ => result::FOUND,
        }
    }
}

#[cfg(test)]
mod tests;
