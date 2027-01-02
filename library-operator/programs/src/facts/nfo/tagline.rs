//! The tagline, which is the one line that a film's card leads with.
//!
//! Radarr writes an empty element into every file, beside a plot. So the tagline is a fact of its
//! own, which fills that one element and never writes over the tagline of another program.
//!
//! Radarr also writes the file again when its data changes, and the element is then empty. So the
//! ledger keeps the tagline, and the walk reads it there. The fact puts it back into the file when
//! its attempt is 30 days old, so the two programs change the file for each other at most once a
//! month.

use std::fs;
use std::io::ErrorKind;

use volume::ledger::{Item, Ledger};

use super::answer::merged;
use super::group::{elements_of, group_of};
use super::line::Line;
use super::title::{Filled, Filling};
use crate::catalog::fact::{Fact, result};
use crate::catalog::titles::AttemptRow;
use crate::facts::work::SELF;
use crate::opaque::opaque_id;

const NO_ROOT: &str = "the .nfo file has no root element";

/// Tries the edit, so nobody is asked for a tagline that has no place to go.
fn takes_a_tagline(document: &[u8]) -> Result<(), String> {
    if !nfo::has_root_element(document) {
        return Err(NO_ROOT.to_owned());
    }
    let element = nfo::text_element("tagline", "liken");
    let edited = nfo::edit_group(document, &group_of(Fact::Tagline)?, &[element]);
    edited.map(drop).map_err(|error| error.to_string())
}

/// The tagline that this fact wrote.
fn wrote(ledger: &Ledger) -> &str {
    ledger
        .item_at(SELF)
        .map_or("", |item| item.tagline.as_str())
}

fn is_of_another(document: &[u8], ledger: &Ledger) -> bool {
    let held = nfo::tagline(document);
    !held.is_empty() && held != wrote(ledger)
}

/// What an edit came to.
enum Edited {
    /// Another program wrote a tagline while the providers answered.
    Left,
    /// What the file holds now, and whether it changed.
    Holds(Vec<u8>, bool),
}

impl Filling<'_> {
    pub fn fill_tagline(&self, line: &Line) -> Filled {
        let id = opaque_id(&self.title.id);
        let read = match fs::read(&self.path) {
            Err(error) if error.kind() == ErrorKind::NotFound => {
                Ok(nfo::minimal(self.root, &self.title.name))
            }
            read => read.map_err(|error| error.to_string()),
        };
        let document = match read.and_then(|document| takes_a_tagline(&document).map(|()| document))
        {
            Ok(document) => document,
            Err(error) => {
                self.work.say(&format!(
                    "could not read or edit the .nfo file of {id}: {error}"
                ));
                return self.end(result::ERROR);
            }
        };
        let ledger = match volume::read_ledger(&self.folder, self.fact.name()) {
            Ok(ledger) => ledger,
            Err(error) => {
                self.work
                    .say(&format!("could not read the ledger of {id}: {error}"));
                return Filled::with(result::ERROR);
            }
        };
        if is_of_another(&document, &ledger) {
            return self.leave(&ledger);
        }
        // A folder that takes no write costs no request.
        if let Err(error) = self
            .work
            .volume
            .check_ledger(&self.folder, self.fact.name())
        {
            return self.note_refused(error);
        }
        let said = match line.ask(self.fact, &self.asked(&document)) {
            Ok(said) => said,
            Err(error) => {
                self.work.say(&format!(
                    "could not ask for the {} of {id}: {error}",
                    self.fact.name()
                ));
                return self.end(result::ERROR);
            }
        };
        if said.answers.is_empty() && said.spent {
            return Filled::LEFT;
        }
        let (answer, names) = merged(self.fact, said.answers);
        if !answer.answers(self.fact) {
            return self.unheld();
        }
        let edited = self.edit_tagline(
            &document,
            &ledger,
            &elements_of(self.fact, &answer),
            &answer.tagline,
        );
        let (held, wrote) = match edited {
            Ok(Edited::Left) => return self.leave(&ledger),
            Ok(Edited::Holds(held, wrote)) => (held, wrote),
            Err(error) => return self.failed("write", error, &names),
        };
        let group = group_of(self.fact);
        let hash = group
            .and_then(|group| nfo::group_hash(&held, &group).map_err(|error| error.to_string()));
        let hash = match hash {
            Ok(hash) => hash,
            Err(error) => return self.failed("write", error, &names),
        };
        if wrote {
            self.work.say(&format!(
                "wrote the {} of {id} from {}",
                self.fact.name(),
                names.join(", ")
            ));
        }
        let mut item = Item {
            tagline: answer.tagline,
            ..self.item(&names, hash)
        };
        item.id.extend(nfo::ids(&held));
        self.record(Some(item), result::FOUND, &names);
        Filled {
            result: Some(result::FOUND),
            wrote,
        }
    }

    /// Ends the work on a title that has the tagline of another program.
    ///
    /// It is a fight only where this fact had written one before. A title that the fact never asked
    /// about gets its rows and no attempt: the catalog read it before the other program wrote.
    fn leave(&self, ledger: &Ledger) -> Filled {
        if !wrote(ledger).is_empty() {
            return self.fought();
        }
        if ledger
            .attempt_at(SELF)
            .is_none_or(|attempt| attempt.at.is_zero())
        {
            self.work.write_rows(self.fact, &self.folder, true);
            return Filled::with(result::FOUND);
        }
        self.end(result::FOUND)
    }

    /// Reads the file again under its lock, because the providers took time to answer. A tagline
    /// that somebody wrote in between stays.
    fn edit_tagline(
        &self,
        document: &[u8],
        ledger: &Ledger,
        elements: &[String],
        tagline: &str,
    ) -> Result<Edited, String> {
        let group = group_of(self.fact)?;
        let _lock = self
            .work
            .volume
            .lock_nfo(&self.path)
            .map_err(|error| error.to_string())?;
        let (mut left, mut wrote) = (false, false);
        let held = self.work.volume.update(&self.path, |fresh| {
            (left, wrote) = (false, false);
            let fresh = fresh.unwrap_or(document);
            if !nfo::has_root_element(fresh) {
                return Err(volume::Error::other(NO_ROOT));
            }
            left = is_of_another(fresh, ledger);
            if left || nfo::tagline(fresh) == tagline {
                return Ok(None);
            }
            wrote = true;
            nfo::edit_group(fresh, &group, elements)
                .map(Some)
                .map_err(volume::Error::other)
        });
        let held = held.map_err(|error| error.to_string())?;
        Ok(if left {
            Edited::Left
        } else {
            Edited::Holds(held.unwrap_or_default(), wrote)
        })
    }

    /// Writes the attempt straight into the catalog, so no later pass of this Job tries the folder
    /// again. The next walk removes the row, because the volume has no such attempt.
    fn note_refused(&self, error: volume::Error) -> Filled {
        let (fact, id) = (self.fact.name(), opaque_id(&self.title.id));
        self.work.say(&format!(
            "could not write the {fact} ledger of {id}: {error}"
        ));
        let attempt = AttemptRow {
            item: self.title.id.clone(),
            fact: fact.to_owned(),
            at: self.work.now().unix(),
            result: result::ERROR.to_owned(),
            ..AttemptRow::default()
        };
        if let Err(error) = self.work.write_attempts(&[attempt]) {
            self.work.say(&format!(
                "could not write the {fact} attempt row of {id}: {error}"
            ));
        }
        Filled::with(result::ERROR)
    }
}
