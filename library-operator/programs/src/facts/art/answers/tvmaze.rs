//! The pictures of TVmaze, which has series alone. It says neither a language nor votes, and marks
//! one picture of each type as the main one.

use std::collections::HashMap;
use std::sync::{Mutex, PoisonError};

use volume::names::Kind;

use super::Asked;
use crate::catalog::fact::Fact;
use crate::facts::art::choice::Candidate;
use crate::providers::tvmaze::{Artwork, TvMaze};
use crate::providers::{Access, Account, Failed};

pub struct Pictures {
    pub client: TvMaze,
    /// The id at TVmaze of each title that was looked up, and none for a title that it doesn't have.
    shows: Mutex<HashMap<(&'static str, String), Option<i64>>>,
}

impl Pictures {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            client: TvMaze::new(access, account),
            shows: Mutex::default(),
        }
    }

    pub fn candidates(&self, asked: &Asked) -> Result<Vec<Candidate>, Failed> {
        let kind = match asked.picture.fact {
            Fact::Poster => "poster",
            Fact::Backdrop => "background",
            Fact::Banner => "banner",
            _ => return Ok(Vec::new()),
        };
        if asked.kind != Kind::Series {
            return Ok(Vec::new());
        }
        let Some(show) = self.show(asked)?.filter(|show| *show != 0) else {
            return Ok(Vec::new());
        };
        let images = self.client.images(show)?;
        let of_the_kind = images.into_iter().filter(|image| image.kind == kind);
        let (main, others): (Vec<_>, Vec<_>) = of_the_kind.partition(|image| image.main);
        let candidate = |image: Artwork| {
            let address = image.resolutions.original.url;
            (!address.is_empty()).then(|| Candidate {
                address,
                language: String::new(),
                votes: 0.0,
            })
        };
        Ok(main
            .into_iter()
            .chain(others)
            .filter_map(candidate)
            .collect())
    }

    /// The id at IMDb is the first to look for, because nearly every provider has it.
    fn show(&self, asked: &Asked) -> Result<Option<i64>, Failed> {
        for (scheme, id) in [("imdb", asked.id("imdb")), ("thetvdb", asked.id("tvdb"))] {
            if !id.is_empty()
                && let Some(show) = self.lookup(scheme, id)?
            {
                return Ok(Some(show));
            }
        }
        Ok(None)
    }

    fn lookup(&self, scheme: &'static str, id: &str) -> Result<Option<i64>, Failed> {
        let key = (scheme, id.to_owned());
        let mut shows = self.shows.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(show) = shows.get(&key) {
            return Ok(*show);
        }
        let show = self.client.lookup(scheme, id)?.map(|show| show.id);
        shows.insert(key, show);
        Ok(show)
    }
}
