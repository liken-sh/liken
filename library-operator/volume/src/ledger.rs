//! The ledgers in `.liken/`, the directory beside a title. Each fact has one
//! file there, `.liken/<fact>.yaml`, with what it found and when it tried. The
//! files hold hours of computation and the edits of people.

mod names;
mod records;

use std::collections::HashSet;
use std::ffi::OsString;
use std::fs;
use std::path::{MAIN_SEPARATOR, Path};

pub use names::{Ids, Names};
pub use records::*;

use crate::error::Error;
use crate::names::{LIKEN, SELF};
use crate::write::Volume;
use crate::yaml::{self, Field, Unknown};

// The provider of an item that another tool had written already.
const EXISTING: &str = "existing";

// The facts whose ledger names media files. The entries of a file that is no
// longer in the folder go away with the next update.
const FILE_FACTS: [&str; 8] = [
    "arrival",
    "probe",
    "trickplay",
    "episode-thumb",
    "marks",
    "appearances",
    "titles",
    "dialogue",
];

/// Whether the ledger of a fact names media files.
pub fn names_a_media_file(fact: &str) -> bool {
    FILE_FACTS.contains(&fact)
}

/// The ledger of a fact in the folder of a title. Without a file, it is empty.
/// Fields that this version does not know are ignored.
pub fn read_ledger(folder: &Path, fact: &str) -> Result<Ledger, Error> {
    let path = folder.join(LIKEN).join(file_name(fact));
    match fs::read(&path) {
        Ok(bytes) => Ledger::parse(&bytes, fact),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(Ledger::default()),
        Err(error) => Err(Error::io(&path, error)),
    }
}

fn file_name(fact: &str) -> String {
    format!("{fact}.yaml")
}

/// Reads a file of this crate's types, and the names of the fields that the type
/// does not have. A file with nothing in it has no value.
pub(crate) fn read_file<T: Field>(bytes: &[u8], file: &str) -> Result<(T, Unknown), Error> {
    let mut unknown = Unknown::new();
    let read = yaml::parse(bytes).and_then(|node| {
        node.map_or_else(
            || Ok(T::default()),
            |node| T::read_or_null(&node, &mut unknown),
        )
    });
    match read {
        Ok(read) => Ok((read, unknown)),
        Err(fault) => Err(Error::Yaml {
            file: file.to_owned(),
            line: fault.line,
            message: fault.message,
        }),
    }
}

/// Reads a file that is going to be written again. That would lose a field that
/// this version does not know, so such a file is refused.
pub(crate) fn read_to_change<T: Field>(bytes: &[u8], file: &str) -> Result<T, Error> {
    let (read, mut fields) = read_file(bytes, file)?;
    if fields.is_empty() {
        return Ok(read);
    }
    fields.sort();
    fields.dedup();
    Err(Error::Unknown {
        file: file.to_owned(),
        fields,
    })
}

impl Ledger {
    /// Reads the text of a ledger. The fact is for the errors.
    pub fn parse(bytes: &[u8], fact: &str) -> Result<Self, Error> {
        read_file(bytes, &file_name(fact)).map(|(ledger, _)| ledger)
    }

    pub fn to_yaml(&self) -> String {
        yaml::text_of(&self.value())
    }

    pub fn item_at(&self, path: &str) -> Option<&Item> {
        self.items.iter().find(|item| item.path == path)
    }

    /// Whether the fact itself wrote the file of an entry, and not another tool.
    pub fn wrote_item(&self, path: &str) -> bool {
        self.item_at(path)
            .is_some_and(|item| !item.written.is_zero() && !item.provider.is(EXISTING))
    }

    pub fn probe_at(&self, path: &str) -> Option<&Probe> {
        self.probes.iter().find(|probe| probe.path == path)
    }

    pub fn attempt_at(&self, path: &str) -> Option<&Attempt> {
        self.attempts.iter().find(|attempt| attempt.path == path)
    }

    /// Whether there is an attempt at this path at or after a second.
    pub fn attempted_since(&self, path: &str, second: i64) -> bool {
        self.attempt_at(path)
            .is_some_and(|attempt| attempt.at.unix() >= second)
    }

    /// Records an attempt in place of the one before it at the same path, as the
    /// other methods do for their records.
    pub fn note_attempt(&mut self, attempt: Attempt) {
        note(&mut self.attempts, attempt);
    }

    pub fn note_item(&mut self, item: Item) {
        note(&mut self.items, item);
    }

    pub fn note_probe(&mut self, probe: Probe) {
        note(&mut self.probes, probe);
    }

    pub fn note_appearances(&mut self, appearances: Appearances) {
        note(&mut self.appearances, appearances);
    }

    // Takes out the entries of files that are not in the folder. An entry for
    // the folder itself or for a path below it stays, because the listing says
    // nothing about those.
    fn drop_gone(&mut self, held: &HashSet<OsString>) {
        fn keep<T: AtPath>(list: &mut Vec<T>, held: &HashSet<OsString>) {
            list.retain(|entry| {
                let path = entry.path();
                path.is_empty()
                    || path == SELF
                    || path.contains(MAIN_SEPARATOR)
                    || held.contains(std::ffi::OsStr::new(path))
            });
        }
        keep(&mut self.attempts, held);
        keep(&mut self.items, held);
        keep(&mut self.probes, held);
        keep(&mut self.marks, held);
        keep(&mut self.appearances, held);
        keep(&mut self.dialogue, held);
        keep(&mut self.files, held);
    }
}

/// An entry that belongs to a file or to the folder.
trait AtPath {
    fn path(&self) -> &str;
}

macro_rules! at_path {
    ($($name:ident)*) => { $(
        impl AtPath for $name {
            fn path(&self) -> &str {
                &self.path
            }
        }
    )* };
}
at_path!(Attempt Item Probe Mark Appearances Dialogue Arrival);

fn note<T: AtPath>(list: &mut Vec<T>, entry: T) {
    match list.iter_mut().find(|held| held.path() == entry.path()) {
        Some(held) => *held = entry,
        None => list.push(entry),
    }
}

impl Volume {
    /// Reads the ledger of a fact, changes it, and writes it. When another
    /// writer changed the file in between, the change runs again on what that
    /// writer left, so it has to set what it records and not add to it.
    ///
    /// A file with a field that this version does not know stays as it is, and
    /// the call fails.
    ///
    /// Where the ledger names media files, the entries of files that are no
    /// longer in the folder go away.
    pub fn update_ledger(
        &self,
        folder: &Path,
        fact: &str,
        mut change: impl FnMut(&mut Ledger),
    ) -> Result<(), Error> {
        // A folder that can't be listed drops nothing.
        let held = names_a_media_file(fact).then(|| listing(folder)).flatten();
        let file = file_name(fact);
        self.update_into(&folder.join(LIKEN), &file, |now| {
            let mut ledger: Ledger = read_to_change(now.unwrap_or_default(), &file)?;
            change(&mut ledger);
            if let Some(held) = &held {
                ledger.drop_gone(held);
            }
            Ok(Some(ledger.to_yaml().into_bytes()))
        })?;
        Ok(())
    }

    /// Whether a folder takes the ledger of a fact, for work that costs much. It
    /// reads the ledger as an update does, and writes an empty temporary file
    /// beside it.
    pub fn check_ledger(&self, folder: &Path, fact: &str) -> Result<(), Error> {
        let directory = folder.join(LIKEN);
        let file = file_name(fact);
        let path = directory.join(&file);
        match fs::read(&path) {
            Ok(bytes) => read_to_change::<Ledger>(&bytes, &file).map(drop)?,
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => {}
            Err(error) => return Err(Error::io(&path, error)),
        }
        self.make_directory(&directory)?;
        let temporary = self.temporary(&path);
        self.stage(&temporary, &[])?;
        self.remove_temporary(&temporary)
    }
}

fn listing(folder: &Path) -> Option<HashSet<OsString>> {
    let entries = fs::read_dir(folder).ok()?;
    entries
        .map(|entry| entry.map(|entry| entry.file_name()).ok())
        .collect()
}
