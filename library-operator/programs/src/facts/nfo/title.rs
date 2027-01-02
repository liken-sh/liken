//! One fact of one movie or series: read the `.nfo` file, ask the providers, write the elements of
//! the fact, and note the answer in its ledger.

use std::fs;
use std::io::ErrorKind;
use std::path::PathBuf;
use std::sync::Arc;

use nfo::Group;
use volume::ledger::{self, Attempt, Item, Names};

use super::answer::{Answer, merged};
use super::line::{Asked, Line};
use super::{credits, group};
use crate::catalog::fact::{Fact, result};
use crate::facts::work::SELF;
use crate::facts::{Title, Work, imdb};
use crate::opaque::opaque_id;

/// How the work on one title ended.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Filled {
    /// The result of the attempt, and none for a title that was left for the next run.
    pub result: Option<&'static str>,
    /// Whether the `.nfo` file changed.
    pub wrote: bool,
}

impl Filled {
    pub const LEFT: Self = Self {
        result: None,
        wrote: false,
    };

    pub fn with(result: &'static str) -> Self {
        Self {
            result: Some(result),
            wrote: false,
        }
    }
}

/// One fact of one title.
pub struct Filling<'a> {
    pub work: &'a Arc<Work>,
    pub fact: Fact,
    pub title: &'a Title,
    pub folder: PathBuf,
    pub path: PathBuf,
    /// The name of the root element.
    pub root: &'static str,
}

impl<'a> Filling<'a> {
    pub fn new(work: &'a Arc<Work>, fact: Fact, title: &'a Title) -> Self {
        let folder = work.folder(&title.path);
        let (path, root) = work.nfo_file(&folder);
        Self {
            work,
            fact,
            title,
            folder,
            path,
            root,
        }
    }

    /// Writes `could not DID the FACT of ID: ERROR` to the log.
    pub fn say_failed(&self, did: &str, error: impl std::fmt::Display) {
        self.work.say(&format!(
            "could not {did} the {} of {}: {error}",
            self.fact.name(),
            opaque_id(&self.title.id)
        ));
    }

    /// An attempt without an answer.
    pub fn end(&self, result: &'static str) -> Filled {
        self.record(None, result, &[]);
        Filled::with(result)
    }

    pub fn failed(
        &self,
        did: &str,
        error: impl std::fmt::Display,
        names: &[&'static str],
    ) -> Filled {
        self.say_failed(did, error);
        self.record(None, result::ERROR, names);
        Filled::with(result::ERROR)
    }

    pub fn fought(&self) -> Filled {
        let (fact, id) = (self.fact.name(), opaque_id(&self.title.id));
        self.work.say(&format!(
            "another writer holds the {fact} of {id}, so this run left it"
        ));
        self.end(result::FIGHT)
    }

    pub fn unheld(&self) -> Filled {
        self.work.say(&format!(
            "no provider holds the {} of {}",
            self.fact.name(),
            opaque_id(&self.title.id)
        ));
        self.end(result::NOTHING)
    }

    pub fn asked(&self, document: &[u8]) -> Asked {
        Asked {
            kind: self.work.kind,
            ids: nfo::ids(document),
        }
    }

    /// Notes the attempt, and with it what was written, in one write. So nobody reads an answer
    /// without its attempt.
    pub fn record(&self, item: Option<Item>, result: &'static str, names: &[&'static str]) {
        let work = self.work;
        work.count(self.fact, result);
        let attempt = Attempt {
            path: SELF.to_owned(),
            at: work.now(),
            result: result.to_owned(),
            provider: names_of(names),
            dataset_modified: imdb::time_of(work, self.fact, names),
            ..Attempt::default()
        };
        let noted = work
            .volume
            .update_ledger(&self.folder, self.fact.name(), |ledger| {
                if let Some(item) = &item {
                    ledger.note_item(item.clone());
                }
                ledger.note_attempt(attempt.clone());
            });
        if let Err(error) = noted {
            let folder = work.named(&self.folder);
            work.say(&format!(
                "could not record the {} attempt at {folder}: {error}",
                self.fact.name()
            ));
        }
        work.write_rows(self.fact, &self.folder, result == result::FOUND);
    }

    /// What the ledger keeps of an answer. The ids say which title it is of, so when somebody
    /// corrects an id of the title, the answer no longer counts.
    pub fn item(&self, names: &[&'static str], wrote: Option<String>) -> Item {
        Item {
            path: SELF.to_owned(),
            provider: names_of(names),
            wrote: wrote.unwrap_or_default(),
            written: self.work.now(),
            ..Item::default()
        }
    }

    pub fn fill(&self, line: &Line) -> Filled {
        let read = match fs::read(&self.path) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(Vec::new()),
            read => read,
        };
        let id = opaque_id(&self.title.id);
        let document = match read {
            Ok(document) if nfo::has_root_element(&document) => document,
            Ok(_) => nfo::minimal(self.root, &self.title.name),
            Err(error) => {
                self.work
                    .say(&format!("could not read the .nfo file of {id}: {error}"));
                return self.end(result::ERROR);
            }
        };
        match group::held_by_another(&self.folder, self.fact, SELF, &document) {
            Ok(false) => (),
            Ok(true) => return self.fought(),
            Err(error) => return self.failed("read", error, &[]),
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
        if said.answers.is_empty() {
            return if said.spent {
                Filled::LEFT
            } else {
                self.unheld()
            };
        }
        let (mut answer, names) = merged(self.fact, said.answers);
        if self.fact == Fact::Credits {
            credits::keep_people(&mut answer.credits, &document);
        }
        if !answer.answers(self.fact) {
            return self.end(result::NOTHING);
        }
        self.write(document, &answer, &names)
    }

    /// The other phases edit the same file while the providers answer. So the edit takes the lock
    /// of the file and reads it again, and what they wrote in between stays.
    fn write(&self, document: Vec<u8>, answer: &Answer, names: &[&'static str]) -> Filled {
        let written = group::group_of(self.fact).and_then(|group| {
            let (document, wrote) = self.edit(document, answer, &group)?;
            Ok((group, document, wrote))
        });
        let (group, document, wrote) = match written {
            Ok(written) => written,
            Err(error) => return self.failed("write", error, names),
        };
        let hash = match nfo::group_hash(&document, &group) {
            Ok(hash) => hash,
            Err(error) => return self.failed("read back", error, names),
        };
        // After the `.nfo` file, so a person who is new there gets an entry in the same run.
        if self.fact == Fact::Credits {
            credits::write(self.work, &self.folder, &answer.credits);
        }
        let (fact, id, from) = (
            self.fact.name(),
            opaque_id(&self.title.id),
            names.join(", "),
        );
        self.work.say(&if wrote {
            format!("wrote the {fact} of {id} from {from}")
        } else {
            format!("the .nfo file of {id} already holds the {fact} from {from}")
        });
        let mut item = self.item(names, hash);
        if let Some(rating) = answer.rating {
            item.rating = Some(ledger::Rating {
                value: rating.value,
                votes: rating.votes,
            });
            item.id.extend(nfo::ids(&document));
        }
        self.record(Some(item), result::FOUND, names);
        Filled {
            result: Some(result::FOUND),
            wrote,
        }
    }

    /// Returns what the file holds now, and whether it changed.
    fn edit(
        &self,
        document: Vec<u8>,
        answer: &Answer,
        group: &Group,
    ) -> Result<(Vec<u8>, bool), String> {
        let _lock = self
            .work
            .volume
            .lock_nfo(&self.path)
            .map_err(|error| error.to_string())?;
        // What the file has where there is nothing to change.
        let mut unchanged = None;
        let held = self.work.volume.update(&self.path, |fresh| {
            let current = fresh
                .filter(|fresh| nfo::has_root_element(fresh))
                .unwrap_or(&document);
            unchanged = None;
            if !group::needs_write(self.fact, current, answer) {
                unchanged = Some(current.to_owned());
                return Ok(None);
            }
            let elements = group::elements_of(self.fact, answer);
            nfo::edit_group(current, group, &elements)
                .map(Some)
                .map_err(volume::Error::other)
        });
        let held = held.map_err(|error| error.to_string())?;
        Ok(match unchanged {
            Some(document) => (document, false),
            None => (held.unwrap_or_default(), true),
        })
    }
}

pub fn names_of(names: &[&'static str]) -> Names {
    let mut of_the_ledger = Names::default();
    of_the_ledger.extend(names.iter().map(|name| (*name).to_owned()));
    of_the_ledger
}
