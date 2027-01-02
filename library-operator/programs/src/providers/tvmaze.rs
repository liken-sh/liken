//! TVmaze, which has series alone and needs no account.

use std::time::Duration;

use serde::Deserialize;

use super::answer::or_default;
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;

/// TVmaze allows 20 requests in 10 seconds from one address.
pub const BLOCK: Block = Block {
    name: "tvmaze",
    base: "https://api.tvmaze.com",
    pace: Duration::from_millis(500),
    key: NeedsKey::No,
    endpoint: false,
    facts: &[
        Fact::Identity,
        Fact::Overview,
        Fact::Credits,
        Fact::Poster,
        Fact::Backdrop,
        Fact::Banner,
    ],
    fallback: &[],
};

pub struct TvMaze {
    requests: Requests,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default, rename_all = "camelCase")]
pub struct Show {
    #[serde(deserialize_with = "or_default")]
    pub id: i64,
    #[serde(deserialize_with = "or_default")]
    pub name: String,
    #[serde(deserialize_with = "or_default")]
    pub premiered: String,
    #[serde(deserialize_with = "or_default")]
    pub genres: Vec<String>,
    /// The minutes of the slot, and the average ones of the episodes.
    #[serde(deserialize_with = "or_default")]
    pub runtime: i64,
    #[serde(deserialize_with = "or_default")]
    pub average_runtime: i64,
    /// In HTML.
    #[serde(deserialize_with = "or_default")]
    pub summary: String,
    /// The broadcaster. A show of a streaming service has a web channel in its place.
    pub network: Option<Network>,
    pub web_channel: Option<Network>,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Network {
    #[serde(deserialize_with = "or_default")]
    pub name: String,
}

/// One person of the cast, and who they play.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct CastMember {
    #[serde(deserialize_with = "or_default")]
    pub person: Person,
    #[serde(deserialize_with = "or_default")]
    pub character: Character,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Person {
    #[serde(deserialize_with = "or_default")]
    pub name: String,
    #[serde(deserialize_with = "or_default")]
    pub image: Picture,
}

/// The address of a picture in its full size.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Picture {
    #[serde(deserialize_with = "or_default")]
    pub original: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Character {
    #[serde(deserialize_with = "or_default")]
    pub name: String,
}

/// One credit of the crew. The kind is the job, such as `Creator`.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct CrewMember {
    #[serde(rename = "type", deserialize_with = "or_default")]
    pub kind: String,
    #[serde(deserialize_with = "or_default")]
    pub person: Person,
}

/// One picture of a show. The kind is `poster`, `banner`, `background`, or `typography`.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Artwork {
    #[serde(rename = "type", deserialize_with = "or_default")]
    pub kind: String,
    /// Whether TVmaze shows this one first.
    #[serde(deserialize_with = "or_default")]
    pub main: bool,
    #[serde(deserialize_with = "or_default")]
    pub resolutions: Resolutions,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Resolutions {
    #[serde(deserialize_with = "or_default")]
    pub original: Resolution,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Resolution {
    #[serde(deserialize_with = "or_default")]
    pub url: String,
}

impl TvMaze {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            requests: access.requests(account, None, Vec::new()),
        }
    }

    /// The show with an id of `imdb` or of `thetvdb`, or none that TVmaze has.
    pub fn lookup(&self, scheme: &str, id: &str) -> Result<Option<Show>, Failed> {
        match self.requests.get("/lookup/shows", &[(scheme, id)]) {
            Err(failed) if failed.answered_with(404) => Ok(None),
            answer => answer.map(Some),
        }
    }

    pub fn show(&self, id: i64) -> Result<Show, Failed> {
        self.requests.get(&format!("/shows/{id}"), &[])
    }

    /// The cast, in the order of its billing.
    pub fn cast(&self, id: i64) -> Result<Vec<CastMember>, Failed> {
        self.list(id, "cast")
    }

    pub fn crew(&self, id: i64) -> Result<Vec<CrewMember>, Failed> {
        self.list(id, "crew")
    }

    pub fn images(&self, id: i64) -> Result<Vec<Artwork>, Failed> {
        self.list(id, "images")
    }

    fn list<T: serde::de::DeserializeOwned>(&self, id: i64, name: &str) -> Result<Vec<T>, Failed> {
        let list: Option<Vec<T>> = self.requests.get(&format!("/shows/{id}/{name}"), &[])?;
        Ok(list.unwrap_or_default())
    }

    /// Reads a picture into memory.
    pub fn file(&self, address: &str) -> Result<Vec<u8>, Failed> {
        self.requests.file(address)
    }
}

#[cfg(test)]
mod tests;
