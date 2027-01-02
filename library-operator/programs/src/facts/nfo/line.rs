//! The providers that a container can ask, in the order of the sources of the Library.

use std::collections::{BTreeMap, HashSet};
use std::sync::{Arc, Mutex, PoisonError};

use volume::names::Kind;

use super::answer::Answer;
use super::{omdb, tmdb, tvmaze};
use crate::catalog::fact::Fact;
use crate::facts::{Work, imdb};
use crate::providers::{self, Block, Failed};

/// The title that a provider is asked about.
pub struct Asked {
    pub kind: Kind,
    /// The ids in the title's `.nfo` file, by provider.
    pub ids: BTreeMap<String, String>,
}

impl Asked {
    pub fn id(&self, provider: &str) -> &str {
        self.ids.get(provider).map_or("", |id| id.trim())
    }
}

/// Why a provider gave no answer.
pub enum Unanswered {
    /// It can't answer again in this run: its allowance of the day is used up, or its datasets
    /// could not be read. The titles that are left keep their gaps.
    Spent,
    Failed(String),
}

impl From<Failed> for Unanswered {
    fn from(failed: Failed) -> Self {
        Self::Failed(failed.to_string())
    }
}

/// A provider as the facts ask it.
pub trait Answerer: Send + Sync {
    fn block(&self) -> &'static Block;

    fn serves(&self, fact: Fact) -> bool {
        self.block().serves(fact)
    }

    /// None where the provider has nothing for the title.
    fn answer(&self, fact: Fact, title: &Asked) -> Result<Option<Answer>, Unanswered>;
}

pub struct Line {
    answerers: Vec<Box<dyn Answerer>>,
    /// The names of the blocks that can't answer again. They are spent for every fact that the
    /// container has left.
    spent: Mutex<HashSet<&'static str>>,
}

/// What the providers said about one title.
pub struct Said {
    pub answers: Vec<(&'static Block, Answer)>,
    /// Whether a provider was spent by this question.
    pub spent: bool,
}

impl Line {
    pub fn of(work: &Arc<Work>) -> Self {
        let blocks = [
            &providers::tmdb::BLOCK,
            &providers::omdb::BLOCK,
            &providers::tvmaze::BLOCK,
            &providers::imdb::BLOCK,
        ];
        let accounts = work.accounts(&work.sources(), &blocks);
        let answerer = |account: &providers::Account| -> Box<dyn Answerer> {
            match account.block.name {
                "omdb" => Box::new(omdb::Answers::new(&work.access, account)),
                "tvmaze" => Box::new(tvmaze::Answers::new(&work.access, account)),
                "imdb" => Box::new(imdb::Answers::new(work)),
                _ => Box::new(tmdb::Answers::new(&work.access, account)),
            }
        };
        Self::new(accounts.iter().map(answerer).collect())
    }

    pub fn new(answerers: Vec<Box<dyn Answerer>>) -> Self {
        Self {
            answerers,
            spent: Mutex::default(),
        }
    }

    pub fn is_empty(&self) -> bool {
        self.answerers.is_empty()
    }

    fn is_spent(&self, one: &dyn Answerer) -> bool {
        self.spent
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .contains(one.block().name)
    }

    /// Whether any provider can still answer a fact.
    pub fn is_live(&self, fact: Fact) -> bool {
        self.answerers
            .iter()
            .any(|one| one.serves(fact) && !self.is_spent(one.as_ref()))
    }

    /// Asks every provider that serves a fact. The first one that fails ends the question, and then
    /// nothing of the others is written either.
    pub fn ask(&self, fact: Fact, title: &Asked) -> Result<Said, String> {
        let mut said = Said {
            answers: Vec::new(),
            spent: false,
        };
        for one in self.answerers.iter().filter(|one| one.serves(fact)) {
            if self.is_spent(one.as_ref()) {
                continue;
            }
            match one.answer(fact, title) {
                Ok(answer) => said
                    .answers
                    .extend(answer.map(|answer| (one.block(), answer))),
                Err(Unanswered::Failed(error)) => return Err(error),
                Err(Unanswered::Spent) => {
                    self.spent
                        .lock()
                        .unwrap_or_else(PoisonError::into_inner)
                        .insert(one.block().name);
                    said.spent = true;
                }
            }
        }
        Ok(said)
    }
}
