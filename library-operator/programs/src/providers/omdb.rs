//! OMDb, which answers one request for a title with the plot, the certification in the US, and
//! the scores of three sites. It finds a title by its id at IMDb.

mod values;

use std::collections::HashMap;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use serde::Deserialize;

use super::access::{Access, Account, Block, NeedsKey};
use super::{Failed, Requests};
use crate::catalog::fact::Fact;
use crate::http::{Key, Secret};

pub const BLOCK: Block = Block {
    name: "omdb",
    base: "https://www.omdbapi.com",
    pace: Duration::from_millis(100),
    key: NeedsKey::Required,
    endpoint: false,
    // Its credits are names without an id, so it does not serve them.
    facts: &[
        Fact::Overview,
        Fact::Certification,
        Fact::RatingImdb,
        Fact::RatingRottenTomatoes,
        Fact::RatingMetacritic,
    ],
    fallback: &[],
};

/// One title as OMDb writes it. Every value is a text, and `N/A` where it has none.
#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "PascalCase")]
pub struct Title {
    plot: Option<String>,
    rated: Option<String>,
    released: Option<String>,
    runtime: Option<String>,
    genre: Option<String>,
    ratings: Option<Vec<Score>>,
    metascore: Option<String>,
    #[serde(rename = "imdbRating")]
    imdb_rating: Option<String>,
    #[serde(rename = "imdbVotes")]
    imdb_votes: Option<String>,
    response: Option<String>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Score {
    source: Option<String>,
    value: Option<String>,
}

/// Why OMDb gave no answer about a title.
#[derive(Debug, PartialEq, Eq)]
pub enum Unanswered {
    /// The key has no request left today, so no other title is asked about in this run.
    Spent,
    Failed(Failed),
}

/// One account at OMDb. It keeps each title for the life of the container, so the facts of one
/// title cost one of the thousand requests that a free key has in a day.
pub struct Omdb {
    requests: Requests,
    held: Mutex<Held>,
}

#[derive(Default)]
struct Held {
    /// None for a title that OMDb does not have.
    titles: HashMap<String, Option<Arc<Title>>>,
    /// Whether a request with this key was ever answered.
    worked: bool,
}

impl Omdb {
    pub fn new(access: &Access, account: &Account) -> Self {
        let key = Key::Query("apikey", Secret::new(account.key.clone()));
        Self {
            requests: access.requests(account, Some(key), Vec::new()),
            held: Mutex::default(),
        }
    }

    /// The title with an id at IMDb, or none where OMDb does not have it.
    pub fn title(&self, imdb: &str) -> Result<Option<Arc<Title>>, Unanswered> {
        // The facts of a container run one after the other, so nobody waits for the lock.
        let mut held = self.held.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(title) = held.titles.get(imdb) {
            return Ok(title.clone());
        }
        match self
            .requests
            .get::<Title>("/", &[("i", imdb), ("plot", "full")])
        {
            Ok(title) => {
                held.worked = true;
                let title = title.found().then(|| Arc::new(title));
                held.titles.insert(imdb.to_owned(), title.clone());
                Ok(title)
            }
            Err(failed)
                if failed.answered_with(401) && (held.worked || names_the_limit(&failed)) =>
            {
                Err(Unanswered::Spent)
            }
            Err(failed) => Err(Unanswered::Failed(failed)),
        }
    }
}

/// OMDb answers 401 for a key that it refuses and for one that is used up for the day, and only the
/// text tells them apart. A key that worked before in this run is used up, whatever the text says.
fn names_the_limit(failed: &Failed) -> bool {
    matches!(failed, Failed::Answered { body, .. } if body.to_ascii_lowercase().contains("limit"))
}

#[cfg(test)]
mod tests;
