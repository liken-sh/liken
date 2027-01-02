//! TMDb, which has most of what the catalog holds about a title and its people.

mod credits;
mod details;
mod images;
mod people;

use std::time::Duration;

use serde::Deserialize;
use volume::Ids;
use volume::names::Kind;

pub use details::{Details, Video};
pub use images::{Configuration, Image, Images};
pub use people::Person;

use super::answer::{Named, or_default};
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;
use crate::http::{Key, Secret};

/// TMDb allows about 40 requests in one second.
pub const BLOCK: Block = Block {
    name: "tmdb",
    base: "https://api.themoviedb.org",
    pace: Duration::from_millis(50),
    key: NeedsKey::Required,
    endpoint: false,
    facts: &[
        Fact::Identity,
        Fact::Overview,
        Fact::Tagline,
        Fact::Certification,
        Fact::RatingTmdb,
        Fact::Credits,
        Fact::Poster,
        Fact::Backdrop,
        Fact::Logo,
        Fact::SeasonPoster,
        Fact::EpisodeThumb,
        Fact::Keywords,
        Fact::Trailer,
        Fact::ContributorIds,
        Fact::ContributorBiography,
        Fact::ContributorHeadshot,
    ],
    fallback: &[],
};

/// The length of an API key of version 3, which is hexadecimal.
const V3_KEY: usize = 32;

/// One account with TMDb.
pub struct Tmdb {
    requests: Requests,
}

/// One title of a search. A movie and a series have the same fields under other names.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Found {
    #[serde(deserialize_with = "or_default")]
    pub id: i64,
    #[serde(deserialize_with = "or_default")]
    title: String,
    #[serde(deserialize_with = "or_default")]
    original_title: String,
    #[serde(deserialize_with = "or_default")]
    release_date: String,
    #[serde(deserialize_with = "or_default")]
    name: String,
    #[serde(deserialize_with = "or_default")]
    original_name: String,
    #[serde(deserialize_with = "or_default")]
    first_air_date: String,
    /// Two shows with one name differ in the country that a release's name can have.
    #[serde(deserialize_with = "or_default")]
    pub origin_country: Vec<String>,
}

fn either<'a>(one: &'a str, other: &'a str) -> &'a str {
    if one.is_empty() { other } else { one }
}

impl Found {
    pub fn name(&self) -> &str {
        either(&self.title, &self.name)
    }

    pub fn original_name(&self) -> &str {
        either(&self.original_title, &self.original_name)
    }

    /// The year of the first release anywhere, and 0 where TMDb has no date.
    pub fn year(&self) -> i64 {
        nfo::leading_year(either(&self.release_date, &self.first_air_date))
    }
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Search {
    #[serde(deserialize_with = "or_default")]
    results: Vec<Found>,
}

/// The titles that have an id of another database.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Find {
    #[serde(deserialize_with = "or_default")]
    movie_results: Vec<Found>,
    #[serde(deserialize_with = "or_default")]
    tv_results: Vec<Found>,
}

/// One episode of a season.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Episode {
    #[serde(rename = "episode_number", deserialize_with = "or_default")]
    pub number: i64,
    #[serde(deserialize_with = "or_default")]
    pub name: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Season {
    #[serde(deserialize_with = "or_default")]
    episodes: Vec<Episode>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct ExternalIds {
    #[serde(deserialize_with = "or_default")]
    imdb_id: String,
    #[serde(deserialize_with = "or_default")]
    tvdb_id: i64,
}

/// The list is `keywords` for a movie, and `results` for a series.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Keywords {
    #[serde(deserialize_with = "or_default")]
    keywords: Vec<Named>,
    #[serde(deserialize_with = "or_default")]
    results: Vec<Named>,
}

impl Tmdb {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            requests: access.requests(account, Some(key_of(&account.key)), Vec::new()),
        }
    }

    /// The titles with this name. A year above 0 keeps out the remakes.
    pub fn search(&self, kind: Kind, title: &str, year: i64) -> Result<Vec<Found>, Failed> {
        let (path, year_of_the_kind) = match kind {
            Kind::Series => ("/3/search/tv", "first_air_date_year"),
            Kind::Movies | Kind::Franchises => ("/3/search/movie", "year"),
        };
        let year = (year > 0).then(|| year.to_string());
        let mut parameters = vec![("query", title)];
        parameters.extend(year.as_deref().map(|year| (year_of_the_kind, year)));
        self.requests
            .get::<Search>(path, &parameters)
            .map(|answer| answer.results)
    }

    /// The length of a movie, or of an episode of a series. A search doesn't say it.
    pub fn runtime(&self, kind: Kind, id: i64) -> Result<Duration, Failed> {
        let minutes = self.details(kind, id)?.runtime_minutes();
        Ok(Duration::from_secs(
            u64::try_from(minutes).unwrap_or(0) * 60,
        ))
    }

    pub fn season(&self, id: i64, season: i64) -> Result<Vec<Episode>, Failed> {
        self.requests
            .get::<Season>(&format!("/3/tv/{id}/season/{season}"), &[])
            .map(|answer| answer.episodes)
    }

    /// The ids of a title in the other databases.
    pub fn external_ids(&self, kind: Kind, id: i64) -> Result<Ids, Failed> {
        let answer: ExternalIds = self
            .requests
            .get(&format!("{}/external_ids", title_path(kind, id)), &[])?;
        let mut ids = Ids::default();
        ids.extend(filled("imdb", &answer.imdb_id));
        ids.extend((answer.tvdb_id > 0).then(|| ("tvdb".to_owned(), answer.tvdb_id.to_string())));
        Ok(ids)
    }

    /// The title that has an id of `imdb` or of `tvdb`, or none of this kind.
    pub fn title_by_id(
        &self,
        kind: Kind,
        provider: &str,
        id: &str,
    ) -> Result<Option<Found>, Failed> {
        let answer: Find = self.find(provider, id)?;
        let results = match kind {
            Kind::Series => answer.tv_results,
            Kind::Movies | Kind::Franchises => answer.movie_results,
        };
        Ok(results.into_iter().find(|result| result.id > 0))
    }

    fn find<T: serde::de::DeserializeOwned>(&self, provider: &str, id: &str) -> Result<T, Failed> {
        let source = format!("{provider}_id");
        self.requests.get(
            &format!("/3/find/{}", one_part(id)),
            &[("external_source", &source)],
        )
    }

    /// What a title is about, as TMDb writes it.
    pub fn keywords(&self, kind: Kind, id: i64) -> Result<Vec<String>, Failed> {
        let answer: Keywords = self
            .requests
            .get(&format!("{}/keywords", title_path(kind, id)), &[])?;
        Ok(answer
            .keywords
            .into_iter()
            .chain(answer.results)
            .map(|keyword| keyword.name)
            .collect())
    }

    /// Reads a picture into memory. Its host gets no key.
    pub fn file(&self, address: &str) -> Result<Vec<u8>, Failed> {
        self.requests.file(address)
    }
}

/// An id that the provider gave, without one that is empty.
fn filled(provider: &str, id: &str) -> Option<(String, String)> {
    let id = id.trim();
    (!id.is_empty()).then(|| (provider.to_owned(), id.to_owned()))
}

/// TMDb takes an API key of version 3 in the query, and an access token of version 4 as a bearer
/// token. It refuses the key as a bearer token.
fn key_of(key: &str) -> Key {
    let secret = Secret::new(key);
    if key.len() == V3_KEY && key.bytes().all(|byte| byte.is_ascii_hexdigit()) {
        return Key::Query("api_key", secret);
    }
    Key::Header("authorization", "Bearer ", secret)
}

fn title_path(kind: Kind, id: i64) -> String {
    match kind {
        Kind::Series => format!("/3/tv/{id}"),
        Kind::Movies | Kind::Franchises => format!("/3/movie/{id}"),
    }
}

/// A text as one part of a path.
fn one_part(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for byte in text.bytes() {
        match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' => out.push(byte.into()),
            b'-' | b'_' | b'.' | b'~' | b'$' | b'&' | b'+' | b'=' | b':' | b'@' => {
                out.push(byte.into())
            }
            _ => out.push_str(&format!("%{byte:02X}")),
        }
    }
    out
}

#[cfg(test)]
mod tests;
