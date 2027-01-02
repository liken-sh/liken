//! `contributor.yaml`, the file of a person in `.contributors/`, and
//! `billing.yaml`, the whole list of credits of a title.

use std::fs;
use std::path::Path;

use sha2::{Digest, Sha256};

use crate::error::Error;
use crate::ledger::{Ids, read_file, read_to_change};
use crate::yaml::{self, Field, record};

const CONTRIBUTOR: &str = "contributor.yaml";
const BILLING: &str = "billing.yaml";

record! {
    Contributor {
        name: String = "name",
        ids: Ids = "ids",
        /// A date, as in `1899-08-13`.
        born: String = "born",
        died: String = "died",
        /// The day on which a fact first wrote `died`.
        died_found: String = "diedFound",
        /// The entry that took the place of this one, relative to the root of the
        /// library. An entry with it has no other field.
        merged_into: String = "mergedInto",
    }
}

impl Contributor {
    pub fn parse(bytes: &[u8]) -> Result<Self, Error> {
        read_file(bytes, CONTRIBUTOR).map(|(contributor, _)| contributor)
    }

    /// Reads a file that is going to be written again. It refuses a field that
    /// this version does not know, because the write would lose it.
    pub fn parse_for_update(bytes: &[u8]) -> Result<Self, Error> {
        read_to_change(bytes, CONTRIBUTOR)
    }

    pub fn to_yaml(&self) -> String {
        yaml::text_of(&self.value())
    }

    /// Whether nothing but the place of the entry that stays is in it.
    pub(crate) fn is_merged(&self) -> bool {
        let mut rest = self.clone();
        rest.merged_into.clear();
        rest.died_found.clear();
        !self.merged_into.is_empty() && rest.absent()
    }
}

/// Reads the file of a person, with its bytes for [`content_hash`]. Without a
/// file there is nothing.
pub fn read_contributor(path: &Path) -> Result<Option<(Contributor, Vec<u8>)>, Error> {
    match fs::read(path) {
        Ok(bytes) => Ok(Some((Contributor::parse(&bytes)?, bytes))),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(error) => Err(Error::io(path, error)),
    }
}

/// The SHA-256 of a file in hexadecimal. A fact that wrote a file records it, and
/// so sees later that somebody changed the file.
pub fn content_hash(bytes: &[u8]) -> String {
    hexadecimal(&Sha256::digest(bytes))
}

pub(crate) fn hexadecimal(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

record! {
    Billing {
        billing: Vec<BilledPerson> = always "billing",
    }
}

record! {
    BilledPerson {
        name: String = always "name",
        department: String = "department",
        job: String = "job",
    }
}

impl Billing {
    pub fn parse(bytes: &[u8]) -> Result<Self, Error> {
        read_file(bytes, BILLING).map(|(billing, _)| billing)
    }

    pub fn to_yaml(&self) -> String {
        yaml::text_of(&self.value())
    }
}
