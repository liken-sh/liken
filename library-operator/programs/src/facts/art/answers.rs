//! What each provider has of a picture.

mod fanart;
mod tmdb;
mod tvmaze;

use std::collections::BTreeMap;

use volume::names::Kind;

use super::choice::Candidate;
use super::gap::Gap;
use super::picture::Picture;
use crate::catalog::fact::Fact;
use crate::facts::Work;
use crate::providers::{self, Access, Account, Block, Failed};
use crate::walk::seasons::Shows;

/// The picture that the providers are asked for.
pub struct Asked<'a> {
    pub kind: Kind,
    pub picture: Picture,
    pub gap: &'a Gap,
    /// The ids in the `.nfo` file of the title.
    pub ids: &'a BTreeMap<String, String>,
    /// The shows that the season has at the providers, where a person named them.
    pub shows: &'a Shows,
}

impl Asked<'_> {
    /// An id of the title, or an empty text.
    fn id(&self, provider: &str) -> &str {
        self.ids.get(provider).map_or("", |id| id.trim())
    }
}

pub enum Provider {
    Tmdb(tmdb::Pictures),
    Fanart(providers::fanart::Fanart),
    TvMaze(tvmaze::Pictures),
}

impl Provider {
    pub fn new(access: &Access, account: &Account) -> Self {
        if account.block.name == providers::fanart::BLOCK.name {
            return Provider::Fanart(providers::fanart::Fanart::new(access, account));
        }
        if account.block.name == providers::tvmaze::BLOCK.name {
            return Provider::TvMaze(tvmaze::Pictures::new(access, account));
        }
        Provider::Tmdb(tmdb::Pictures::new(access, account))
    }

    fn block(&self) -> &'static Block {
        match self {
            Provider::Tmdb(_) => &providers::tmdb::BLOCK,
            Provider::Fanart(_) => &providers::fanart::BLOCK,
            Provider::TvMaze(_) => &providers::tvmaze::BLOCK,
        }
    }

    pub fn name(&self) -> &'static str {
        self.block().name
    }

    pub fn candidates(&self, asked: &Asked) -> Result<Vec<Candidate>, Failed> {
        match self {
            Provider::Tmdb(pictures) => pictures.candidates(asked),
            Provider::Fanart(client) => fanart::candidates(client, asked),
            Provider::TvMaze(pictures) => pictures.candidates(asked),
        }
    }

    /// Reads a picture into memory.
    pub fn file(&self, address: &str) -> Result<Vec<u8>, Failed> {
        match self {
            Provider::Tmdb(pictures) => pictures.client.file(address),
            Provider::Fanart(client) => client.file(address),
            Provider::TvMaze(pictures) => pictures.client.file(address),
        }
    }
}

/// The providers that this container can ask, in the order of the sources of the Library.
pub struct Line(Vec<Provider>);

impl Line {
    pub fn of(work: &Work) -> Self {
        let blocks = [
            &providers::tmdb::BLOCK,
            &providers::fanart::BLOCK,
            &providers::tvmaze::BLOCK,
        ];
        let accounts = work.accounts(&work.sources(), &blocks);
        Self(
            accounts
                .iter()
                .map(|account| Provider::new(&work.access, account))
                .collect(),
        )
    }

    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }

    pub fn serves(&self, fact: Fact) -> bool {
        self.0.iter().any(|provider| provider.block().serves(fact))
    }

    /// The first provider that has the picture, and what it has. An error is one only where no
    /// provider has it.
    pub fn ask(&self, asked: &Asked) -> Result<Option<(&Provider, Vec<Candidate>)>, Failed> {
        let mut failure = None;
        for provider in self
            .0
            .iter()
            .filter(|provider| provider.block().serves(asked.picture.fact))
        {
            match provider.candidates(asked) {
                Err(failed) => _ = failure.get_or_insert(failed),
                Ok(candidates) if candidates.is_empty() => {}
                Ok(candidates) => return Ok(Some((provider, candidates))),
            }
        }
        failure.map_or(Ok(None), Err)
    }
}
