//! The wait of a program that must know that its rows are safe on other nodes,
//! such as one that answers a message only after that. The answer can be that
//! rows have to be written again. The program then writes them again, and waits
//! for the new edits.

use std::collections::BTreeMap;
use std::fmt;

use crate::agent::Doubts;
use crate::edits::{Row, Written};
use crate::error::{Cause, Error};

// How many times a program writes its rows again for one wait. The second time
// is for a deletion: only the answer to the first repeat names the deleted rows
// that the store does not vouch for.
const MOST_REWRITES: usize = 2;

/// The answer to a wait when the rows of a write may not stay as they were
/// written. Write them again, also those that look right.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct WriteAgain {
    /// The rows of the caller that were damaged or replaced.
    pub rows: Vec<Row>,
    /// Whether the store has more of them than it names. Any row can be one.
    pub counted: bool,
}

impl WriteAgain {
    /// Whether the copy is another one now, so that the store cannot tell
    /// anything about the write.
    pub fn another_copy(&self) -> bool {
        self.rows.is_empty() && !self.counted
    }

    /// The answer to the program whose rows are `own`, out of what the store
    /// says about rows of any program.
    pub(crate) fn about(doubts: Doubts, own: &dyn Fn(&Row) -> bool) -> Option<Self> {
        let again = Self {
            counted: doubts.unnamed > 0 || doubts.replaced,
            rows: doubts.rows.into_iter().filter(own).collect(),
        };
        (!again.another_copy()).then_some(again)
    }
}

impl fmt::Display for WriteAgain {
    // It names the tables and never a key, because the key of a row can be a
    // path, a title, or a person, and errors go to the log.
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        const AGAIN: &str = "the rows have to be written again";
        if self.another_copy() {
            return write!(f, "the copy of the store is another one now, so {AGAIN}");
        }
        let mut counts = BTreeMap::new();
        for row in &self.rows {
            *counts.entry(&row.table).or_insert(0) += 1;
        }
        let mut parts: Vec<String> = counts
            .iter()
            .map(|(table, count)| format!("{count} of {table}"))
            .collect();
        if self.counted {
            parts.push("rows that the store does not name".into());
        }
        write!(
            f,
            "damage or another node replaced rows, so {AGAIN}: {}",
            parts.join(", ")
        )
    }
}

/// Waits for a write, and for the repeats of it. `wait` waits for one write, and
/// `again` writes the rows again.
pub(crate) fn until_durable(
    written: Written,
    wait: impl Fn(Written) -> Result<(), Error>,
    mut again: impl FnMut(&[Row]) -> Result<Written, Error>,
) -> Result<(), Error> {
    let mut written = written;
    for repeats in 0.. {
        let Err(error) = wait_for_rows(written, &wait) else {
            return Ok(());
        };
        let Some(doubted) = error.write_again() else {
            return Err(error);
        };
        // This repeat found every row sound and as the program wants it. So the
        // rows without a name are those of others.
        let others = doubted.rows.is_empty() && doubted.counted;
        if repeats > 0 && !written.changed() && others {
            return Ok(());
        }
        if repeats == MOST_REWRITES {
            return Err(error);
        }
        written = again(&doubted.rows)?;
    }
    Ok(())
}

// Waits for the edits of a write, which says whether one of them lost, and then
// for everything that the copy held. A row that had its contents already made
// no edit, and the earlier edit that wrote it may not be safe yet.
fn wait_for_rows(
    written: Written,
    wait: impl Fn(Written) -> Result<(), Error>,
) -> Result<(), Error> {
    if written.changed() {
        wait(written)?;
    }
    wait(written.unchanged())
}

impl From<WriteAgain> for Error {
    fn from(again: WriteAgain) -> Self {
        Cause::WriteAgain(again).into()
    }
}

#[cfg(test)]
mod tests;
