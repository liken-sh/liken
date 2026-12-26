// The last answer of the progress read, kept until either file changes.
// A franchise page reads the progress of the room and then of each person
// in it, and every wall and strip reads it again on each open, so without
// the copy each of those reads runs the statement again for the same plays.
//
// The copy is checked against SQLite's `data_version` of both files. The
// number changes when another connection commits to the file, which here is
// the catalog agent or the progress agent, because this connection only
// reads. So the copy is dropped on the first read after any write, whether
// or not the follower of the store has said that something changed.
//
// The copy also keeps the episodes the catalog holds of each series the
// plays name, because the series rule needs them and they change with the
// same catalog file. Keeping them here lets the same check drop them, so
// no second copy has to know when it is stale. So does the series rule's
// answer for each audience asked of the copy, because a wall reads it on
// every re-read and the rule walks every play.
//
// A copy can be read on the reader thread's own source and handed to the
// browser's source, so a touch never runs the statement on the frame
// thread. See `read_plays` and `adopt_plays` in `catalog/local.rs`.

use std::sync::Arc;

use rusqlite::Connection;

use crate::catalog::progress::seen::HeldEpisodes;
use crate::catalog::{Seen, SeriesReaches};

/// One answer of the progress read, with what the series rule built on it.
#[derive(Clone)]
pub struct Kept {
    // The audience the copy was read for, sorted.
    people: Vec<String>,
    versions: Versions,
    pub(super) seen: Arc<Vec<Seen>>,
    // The episodes the catalog holds of each series the plays name. They
    // are read on the first series read after the plays, so a screen that
    // draws films alone never reads them.
    pub(super) held: Option<Arc<HeldEpisodes>>,
    // The series rule's answer for each audience it was asked for, in the
    // order the audience was named, because the answer lists people in
    // that order.
    pub(super) series: Vec<(Vec<String>, SeriesAnswer)>,
}

/// The series rule's answer for one audience, shared by the copy and its
/// readers.
pub(super) type SeriesAnswer = SeriesReaches;

/// The `data_version` of the catalog file and of the attached progress
/// file, as one connection reads them.
pub type Versions = (i64, i64);

pub(super) fn versions(connection: &Connection) -> rusqlite::Result<Versions> {
    let catalog = connection.query_row("PRAGMA main.data_version", [], |row| row.get(0))?;
    let progress = connection.query_row("PRAGMA progress.data_version", [], |row| row.get(0))?;
    Ok((catalog, progress))
}

impl Kept {
    pub fn new(people: &[String], versions: Versions, seen: Vec<Seen>) -> Self {
        Self {
            people: sorted(people),
            versions,
            seen: Arc::new(seen),
            held: None,
            series: Vec::new(),
        }
    }

    /// The copy as another connection's: the same plays, checked against
    /// that connection's versions from here on. A connection numbers its
    /// `data_version` from its own start, so the versions of the source
    /// that read the copy mean nothing to the one that adopts it.
    pub(super) fn adopted(self, versions: Versions) -> Self {
        Self { versions, ..self }
    }

    /// The series rule's answer for this audience, where the copy has
    /// built it.
    pub(super) fn series(&self, people: &[String]) -> Option<SeriesAnswer> {
        self.series
            .iter()
            .find(|(asked, _)| asked == people)
            .map(|(_, answer)| answer.clone())
    }

    /// Whether the copy answers this audience at these versions. A copy
    /// read for a larger audience holds every play of a smaller one inside
    /// it, because the read takes each play some person of the audience is
    /// on. An empty audience reads the plays that name nobody, which no
    /// other audience's copy holds.
    pub fn answers(&self, people: &[String], versions: Versions) -> bool {
        if self.versions != versions {
            return false;
        }
        match (self.people.is_empty(), people.is_empty()) {
            (true, true) => true,
            (false, false) => people
                .iter()
                .all(|person| self.people.binary_search(person).is_ok()),
            _ => false,
        }
    }
}

fn sorted(people: &[String]) -> Vec<String> {
    let mut people = people.to_vec();
    people.sort();
    people.dedup();
    people
}

#[cfg(test)]
mod tests {
    use super::*;

    fn names(people: &[&str]) -> Vec<String> {
        people.iter().map(|name| name.to_string()).collect()
    }

    #[test]
    fn a_copy_answers_its_own_audience_and_any_part_of_it() {
        let kept = Kept::new(&names(&["second", "first"]), (1, 1), Vec::new());

        assert!(kept.answers(&names(&["first", "second"]), (1, 1)));
        assert!(kept.answers(&names(&["second"]), (1, 1)));
        assert!(!kept.answers(&names(&["third"]), (1, 1)));
        assert!(!kept.answers(&[], (1, 1)));
    }

    #[test]
    fn a_copy_answers_nothing_after_either_file_changes() {
        let kept = Kept::new(&names(&["first"]), (1, 1), Vec::new());

        assert!(!kept.answers(&names(&["first"]), (2, 1)));
        assert!(!kept.answers(&names(&["first"]), (1, 2)));
    }

    #[test]
    fn a_copy_for_nobody_answers_only_nobody() {
        let kept = Kept::new(&[], (1, 1), Vec::new());

        assert!(kept.answers(&[], (1, 1)));
        assert!(!kept.answers(&names(&["first"]), (1, 1)));
    }
}
