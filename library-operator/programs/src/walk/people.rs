//! The read of the people in `.contributors/`.

use std::io::ErrorKind;
use std::path::Path;

use volume::names::CONTRIBUTORS;

use super::ledgers::Folder;
use super::listing;
use super::pool::{self, Found};
use super::reading::Reading;
use super::{Folders, Rows};
use crate::catalog::fact::Fact;
use crate::catalog::people::{ContributorIdRow, ContributorMergeRow, ContributorRow};
use crate::catalog::titles::AttemptRow;

const DEPTH_OF_A_PERSON: usize = 2;
const FILE: &str = "contributor.yaml";
pub const BIOGRAPHY: &str = "biography.txt";
pub const HEADSHOT: &str = "headshot.jpg";

const OF_A_PERSON: [Fact; 4] = [
    Fact::ContributorIds,
    Fact::ContributorBiography,
    Fact::ContributorHeadshot,
    Fact::ContributorMerge,
];

impl Folders {
    /// The rows of one person.
    pub fn contributor(&self, folder: &Path) -> Rows {
        let mut reading = Reading::of(self);
        reading.contributor(folder);
        reading.done()
    }

    /// The attempts at the people whose death the last question to Wikidata found, and the one at the
    /// question itself.
    pub fn recent_deaths(&self) -> Result<Vec<AttemptRow>, String> {
        let rows = self.people_ledger();
        if rows.read_error {
            Err("could not read the ledger of recent deaths".to_owned())
        } else {
            Ok(rows.attempts)
        }
    }

    /// The rows of the ledger that all people share.
    pub(super) fn people_ledger(&self) -> Rows {
        let mut reading = Reading::of(self);
        let folder = self.root.join(CONTRIBUTORS);
        reading.ledgers(&Folder::with_facts(
            &folder,
            CONTRIBUTORS,
            &[Fact::ContributorDeaths],
        ));
        reading.done()
    }

    /// Reads a folder of the people: `.contributors/<start>/<person>`. A library without
    /// `.contributors` has no people.
    pub(super) fn read_people(&self, folder: &pool::Folder) -> Found {
        if folder.depth == DEPTH_OF_A_PERSON {
            return (Some(self.contributor(&folder.path)), Vec::new());
        }
        match listing::list(&folder.path) {
            Ok(listing) => {
                let below = listing.entries.iter().filter(|entry| entry.is_folder());
                let rows = Rows {
                    not_text: listing.not_text,
                    ..Rows::default()
                };
                (
                    Some(rows),
                    below.map(|entry| folder.below(&entry.name)).collect(),
                )
            }
            Err(error) if folder.depth == 0 && error.kind() == ErrorKind::NotFound => {
                (None, Vec::new())
            }
            Err(error) => (
                Some(Rows::unread(&folder.path, error.to_string())),
                Vec::new(),
            ),
        }
    }
}

impl Reading<'_> {
    fn contributor(&mut self, folder: &Path) {
        let read = volume::read_contributor(&folder.join(FILE));
        let Some((person, _)) = self.or_name(folder, FILE, read) else {
            return;
        };
        let path = self.folders.relative(folder);
        if !person.merged_into.is_empty() {
            let merge = ContributorMergeRow {
                path: path.clone(),
                merged_into: person.merged_into,
            };
            self.rows.contributor_merges.push(merge);
            self.ledgers(&Folder::with_facts(
                folder,
                &path,
                &[Fact::ContributorMerge],
            ));
            return;
        }
        let biography = listing::is_file(&folder.join(BIOGRAPHY));
        let headshot = listing::is_file(&folder.join(HEADSHOT));
        let row = ContributorRow {
            path: path.clone(),
            name: person.name,
            born: person.born,
            died: person.died,
            died_found: person.died_found,
            biography: self.or_note(biography),
            headshot: self.or_note(headshot),
        };
        self.rows.contributors.push(row);
        let ids = person.ids.iter().filter(|(_, id)| !id.is_empty());
        self.rows
            .contributor_ids
            .extend(ids.map(|(scheme, id)| ContributorIdRow {
                path: path.clone(),
                scheme: scheme.clone(),
                id: id.clone(),
            }));
        self.ledgers(&Folder::with_facts(folder, &path, &OF_A_PERSON));
    }
}
