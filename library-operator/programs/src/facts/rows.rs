//! The rows of a folder after a fact wrote it.
//!
//! The files are the truth. A fact reads the folder again as the walk does, and writes the rows that
//! the next walk would write, so a screen has them some seconds after the file. A row that the
//! catalog refuses is a line in the log and not an error: the next walk writes it.

use std::path::Path;

use super::Work;
use super::columns::{self, Owned};
use crate::catalog::fact::Fact;
use crate::catalog::table::{Row, rows_of};
use crate::catalog::titles::AttemptRow;
use crate::opaque::hashed;
use crate::walk::{self, Rows};

impl Work {
    /// Writes the row of the fact's attempt at a folder, and with `wrote` also the columns that the
    /// fact owns.
    pub fn write_rows(&self, fact: Fact, folder: &Path, wrote: bool) {
        let Some(rows) = self.rows_of(fact, folder) else {
            return;
        };
        if wrote && let Err(error) = self.write_own_rows(fact, &rows) {
            self.say(&format!(
                "could not write the {} rows of {}: {error}",
                fact.name(),
                self.named(folder)
            ));
        }
        let of_the_fact = |attempt: &&AttemptRow| attempt.fact == fact.name();
        let attempts: Vec<AttemptRow> = rows.attempts.iter().filter(of_the_fact).cloned().collect();
        if let Err(error) = self.write_attempts(&attempts) {
            self.say(&format!(
                "could not write the {} attempt row of {}: {error}",
                fact.name(),
                self.named(folder)
            ));
        }
    }

    /// What the walk reads in the folder that a fact wrote: the title that holds it, or the one
    /// person.
    pub fn rows_of(&self, fact: Fact, folder: &Path) -> Option<Rows> {
        match fact {
            Fact::ContributorIds
            | Fact::ContributorBiography
            | Fact::ContributorHeadshot
            | Fact::ContributorMerge => Some(self.folders.contributor(folder)),
            _ => self.folders.read(&self.title_folder(folder)),
        }
    }

    pub fn write_own_rows(&self, fact: Fact, rows: &Rows) -> Result<(), String> {
        self.write_owned(&columns::owned(fact, self.kind, &self.library, rows))
    }

    fn write_owned(&self, owned: &Owned) -> Result<(), String> {
        self.mark(&owned.marks)?;
        self.catalog
            .apply(&owned.statements)
            .map(drop)
            .map_err(|error| error.to_string())
    }

    pub fn write_attempts(&self, attempts: &[AttemptRow]) -> Result<(), String> {
        let rows = rows_of(&self.library, attempts);
        self.mark(&rows)?;
        self.catalog
            .write(rows)
            .map(drop)
            .map_err(|error| error.to_string())
    }

    /// Says that the volume holds these rows, so the prune of a walk that read the folder before
    /// keeps them. It goes before the write.
    pub fn mark(&self, rows: &[Row]) -> Result<(), String> {
        if rows.is_empty() {
            return Ok(());
        }
        self.catalog.mark(rows, self.nanoseconds())
    }

    fn nanoseconds(&self) -> i64 {
        let since = self
            .clock
            .now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap_or_default();
        i64::try_from(since.as_nanos()).unwrap_or(i64::MAX)
    }

    /// Writes the rows of a person whose folder a fact just made, so the phase of the people finds
    /// them in the same run.
    pub fn write_person(&self, directory: &str) {
        let rows = self.folders.contributor(&self.root.join(directory));
        if let Err(error) = self.write_owned(&columns::new_person(&self.library, &rows)) {
            self.say(&format!(
                "could not write the row of entry {}: {error}",
                hashed(directory)
            ));
        }
    }

    /// Reads a title's folder as a rescan does, after its ids changed: the id is the key of every
    /// other row, so those under the old one go.
    pub fn rescan(&self, folder: &Path) {
        let title = self.title_folder(folder);
        if let Err(error) = walk::rescan(&self.catalog, &self.folders, &title, &self.log) {
            self.say(&format!(
                "could not rescan {} after its identity: {error}",
                self.named(folder)
            ));
        }
    }
}

#[cfg(test)]
mod tests;
