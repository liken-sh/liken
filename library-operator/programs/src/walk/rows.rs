//! What the walk read: the rows of one folder or of several, and what the log and the close
//! container have to know.

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use volume::orphans::Orphan;

use super::Folders;
use super::franchises::Franchises;
use crate::catalog::fact::Fact;
use crate::catalog::files::{
    DialogueRow, FileRow, MarkRow, StreamRow, replace_marks, replace_streams,
};
use crate::catalog::franchises::{FranchiseMemberRow, FranchiseRow, FranchiseRunRow};
use crate::catalog::items::{AliasRow, EpisodeRow, MovieRow, SeriesRow, SetRow};
use crate::catalog::people::{
    ContributorIdRow, ContributorMergeRow, ContributorRow, CreditRow, id_rows,
};
use crate::catalog::table::{Row, Statement, Stored};
use crate::catalog::titles::{AttemptRow, GenreRow, ThemeRow, TrailerRow};
use crate::catalog::{Catalog, files};
use crate::log::Log;

#[derive(Debug, Default)]
pub struct Rows {
    pub movies: Vec<MovieRow>,
    /// Empty until the walk ends, because a set is made of all its films.
    pub sets: Vec<SetRow>,
    pub series: Vec<SeriesRow>,
    pub episodes: Vec<EpisodeRow>,
    pub files: Vec<FileRow>,
    pub streams: Vec<StreamRow>,
    pub marks: Vec<MarkRow>,
    pub dialogue: Vec<DialogueRow>,
    pub aliases: Vec<AliasRow>,
    pub attempts: Vec<AttemptRow>,
    pub contributors: Vec<ContributorRow>,
    pub contributor_ids: Vec<ContributorIdRow>,
    pub contributor_merges: Vec<ContributorMergeRow>,
    pub credits: Vec<CreditRow>,
    pub trailers: Vec<TrailerRow>,
    pub genres: Vec<GenreRow>,
    pub themes: Vec<ThemeRow>,
    pub franchises: Vec<FranchiseRow>,
    pub franchise_members: Vec<FranchiseMemberRow>,
    pub franchise_runs: Vec<FranchiseRunRow>,

    /// Something could not be read, so these are only a part of the rows. No row that is missing here
    /// may leave the catalog.
    pub read_error: bool,
    /// The folders that could not be read, and why.
    pub unread: Vec<(PathBuf, String)>,
    /// How many names are no UTF-8, which the catalog can't hold.
    pub not_text: usize,
    pub titles: usize,
    /// The folders with neither an `.nfo` file nor a year in the name.
    pub unidentified: Vec<String>,
    pub reopened: Reopened,
    /// The temporary files in `.liken/` of writers that stopped.
    pub stale_partials: Vec<PathBuf>,
    /// The outputs of videos that are gone, and old temporary files beside the media.
    pub orphans: Vec<Orphan>,
    pub temporaries: Vec<PathBuf>,
}

/// The facts that are open again, because what they said is no longer true of the volume.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Reopened {
    pub replaced: Vec<Replaced>,
    /// How many outputs of each fact are gone.
    pub missing: BTreeMap<&'static str, usize>,
    /// The attempts at files that are gone. They open nothing.
    pub gone: usize,
    /// The pictures that were asked of another show than the one the season names now.
    pub reshown: usize,
    /// The elements of a `season.nfo` that name no show, and why.
    pub skipped_shows: Vec<(String, String)>,
}

/// A file with another size than the one that the probe read.
#[derive(Clone, Debug, PartialEq)]
pub struct Replaced {
    pub path: String,
    pub recorded: i64,
    pub found: i64,
}

impl Reopened {
    pub(super) fn note_missing(&mut self, fact: Fact) {
        *self.missing.entry(fact.name()).or_default() += 1;
    }

    pub fn add(&mut self, other: Self) {
        self.replaced.extend(other.replaced);
        for (fact, count) in other.missing {
            *self.missing.entry(fact).or_default() += count;
        }
        self.gone += other.gone;
        self.reshown += other.reshown;
        self.skipped_shows.extend(other.skipped_shows);
    }
}

impl From<Franchises> for Rows {
    fn from(read: Franchises) -> Self {
        Self {
            titles: read.franchises.len(),
            franchises: read.franchises,
            franchise_members: read.members,
            franchise_runs: read.runs,
            read_error: !read.unread.is_empty(),
            unread: read.unread,
            unidentified: read.unidentified,
            ..Self::default()
        }
    }
}

impl Rows {
    /// What is left of a folder that could not be read.
    pub(super) fn unread(folder: &Path, why: String) -> Self {
        Self {
            read_error: true,
            unread: vec![(folder.to_owned(), why)],
            ..Self::default()
        }
    }

    /// Names in the log what could not be read, and why.
    pub(super) fn log_unread(&self, folders: &Folders, log: &Log) {
        for (folder, why) in &self.unread {
            let named = folders.opaque(folder);
            log.line(&format!("could not read {named}: {why}"));
        }
    }

    /// The items, which the batches of the walk are counted in.
    pub fn items(&self) -> usize {
        self.movies.len() + self.series.len() + self.episodes.len() + self.franchises.len()
    }

    /// Takes the rows of another folder. What is no row stays with the other one.
    pub(super) fn take_rows(&mut self, other: &mut Self) {
        self.movies.append(&mut other.movies);
        self.sets.append(&mut other.sets);
        self.series.append(&mut other.series);
        self.episodes.append(&mut other.episodes);
        self.files.append(&mut other.files);
        self.streams.append(&mut other.streams);
        self.marks.append(&mut other.marks);
        self.dialogue.append(&mut other.dialogue);
        self.aliases.append(&mut other.aliases);
        self.attempts.append(&mut other.attempts);
        self.contributors.append(&mut other.contributors);
        self.contributor_ids.append(&mut other.contributor_ids);
        self.contributor_merges
            .append(&mut other.contributor_merges);
        self.credits.append(&mut other.credits);
        self.trailers.append(&mut other.trailers);
        self.genres.append(&mut other.genres);
        self.themes.append(&mut other.themes);
        self.franchises.append(&mut other.franchises);
        self.franchise_members.append(&mut other.franchise_members);
        self.franchise_runs.append(&mut other.franchise_runs);
    }

    // The rows that are written one by one, in the order in which they are written.
    fn rows(&self, library: &str) -> Vec<Row> {
        fn all<'a, S: Stored>(library: &'a str, list: &'a [S]) -> impl Iterator<Item = Row> + 'a {
            list.iter().map(move |one| one.row(library))
        }
        let items = all(library, &self.movies)
            .chain(all(library, &self.sets))
            .chain(all(library, &self.series))
            .chain(all(library, &self.episodes));
        let of_files = all(library, &self.files)
            .chain(all(library, &self.dialogue))
            .chain(self.files.iter().flat_map(|file| file.links(library)));
        let people = all(library, &self.contributors)
            .chain(id_rows(library, &self.contributor_ids))
            .chain(all(library, &self.contributor_merges));
        let of_titles = all(library, &self.credits)
            .chain(all(library, &self.trailers))
            .chain(all(library, &self.genres))
            .chain(all(library, &self.themes));
        let franchises = all(library, &self.franchises)
            .chain(all(library, &self.franchise_members))
            .chain(all(library, &self.franchise_runs));
        items
            .chain(of_files)
            .chain(all(library, &self.aliases))
            .chain(all(library, &self.attempts))
            .chain(people)
            .chain(of_titles)
            .chain(franchises)
            .collect()
    }

    /// Writes the rows, and marks each as one that the volume has. The marks go first: the prune of a
    /// walk beside a rescan can come between the two.
    pub fn write(&self, catalog: &Catalog, library: &str, epoch: i64) -> Result<(), String> {
        let rows = self.rows(library);
        catalog.mark(&rows, epoch)?;
        let mut statements: Vec<Statement> = rows.into_iter().map(Statement::from).collect();
        statements.extend(replace_streams(library, &self.streams));
        statements.extend(replace_marks(library, &self.files, &self.marks));
        catalog
            .apply(&statements)
            .map(|_| ())
            .map_err(|error| error.to_string())
    }

    /// The film's own videos, and no trailer or other extra.
    pub(super) fn features(&self) -> impl Iterator<Item = &FileRow> {
        files::videos(&self.files).filter(|file| file.role == super::classes::role::PRIMARY)
    }
}
