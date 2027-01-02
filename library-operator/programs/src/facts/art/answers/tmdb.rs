//! The pictures of TMDb. An address has the host and the size in it, which TMDb says in its settings.

use std::sync::{Mutex, PoisonError};

use volume::names::Kind;

use super::Asked;
use crate::catalog::fact::Fact;
use crate::facts::art::choice::Candidate;
use crate::facts::art::picture::OfTmdb;
use crate::providers::tmdb::{Configuration, Image, Tmdb};
use crate::providers::{Access, Account, Failed};

pub struct Pictures {
    pub client: Tmdb,
    /// The settings, once they were read.
    settings: Mutex<Option<Configuration>>,
}

impl Pictures {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            client: Tmdb::new(access, account),
            settings: Mutex::default(),
        }
    }

    pub fn candidates(&self, asked: &Asked) -> Result<Vec<Candidate>, Failed> {
        let Some(list) = asked.picture.of_tmdb() else {
            return Ok(Vec::new());
        };
        let images = self.client.images(&path(asked))?;
        let images = match list {
            OfTmdb::Posters => images.posters,
            OfTmdb::Backdrops => images.backdrops,
            OfTmdb::Logos => images.logos,
            OfTmdb::Stills => images.stills,
        };
        if images.is_empty() {
            return Ok(Vec::new());
        }
        let settings = self.settings()?;
        let sizes = match list {
            OfTmdb::Posters => &settings.poster_sizes,
            OfTmdb::Backdrops => &settings.backdrop_sizes,
            OfTmdb::Logos => &settings.logo_sizes,
            OfTmdb::Stills => &settings.still_sizes,
        };
        let candidate = |image: Image| Candidate {
            address: settings.address(sizes, list.size(), &image.path),
            language: image.language,
            votes: image.vote_average,
        };
        Ok(images
            .into_iter()
            .filter(|image| !image.path.is_empty())
            .map(candidate)
            .collect())
    }

    fn settings(&self) -> Result<Configuration, Failed> {
        let mut held = self.settings.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(settings) = &*held {
            return Ok(settings.clone());
        }
        let settings = self.client.configuration()?;
        Ok(held.insert(settings).clone())
    }
}

/// Where the lists of pictures are: under the title, its season, or its episode.
fn path(asked: &Asked) -> String {
    let (show, season) = asked.shows.on("tmdb", &asked.gap.tmdb, asked.gap.season);
    match (asked.picture.fact, asked.kind) {
        (Fact::SeasonPoster, _) => format!("/3/tv/{show}/season/{season}"),
        (Fact::EpisodeThumb, _) => {
            format!("/3/tv/{show}/season/{season}/episode/{}", asked.gap.episode)
        }
        (_, Kind::Series) => format!("/3/tv/{}", asked.gap.tmdb),
        _ => format!("/3/movie/{}", asked.gap.tmdb),
    }
}
