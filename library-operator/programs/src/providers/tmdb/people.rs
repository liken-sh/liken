//! What TMDb says about a person.

use serde::Deserialize;
use volume::Ids;

use super::{Tmdb, filled, images::IMAGES};
use crate::providers::Failed;
use crate::providers::answer::or_default;

/// The height at which the media browser draws a person is under that of this size.
const HEADSHOT: &str = "h632";

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Person {
    /// 0 for an answer that isn't about a person.
    #[serde(deserialize_with = "or_default")]
    pub id: i64,
    #[serde(deserialize_with = "or_default")]
    pub name: String,
    #[serde(deserialize_with = "or_default")]
    pub biography: String,
    #[serde(deserialize_with = "or_default")]
    pub birthday: String,
    #[serde(deserialize_with = "or_default")]
    pub deathday: String,
    #[serde(deserialize_with = "or_default")]
    profile_path: String,
}

impl Person {
    /// The address of the headshot, and an empty text where there is none.
    pub fn headshot(&self) -> String {
        if self.profile_path.trim().is_empty() {
            return String::new();
        }
        format!("{IMAGES}{HEADSHOT}{}", self.profile_path)
    }
}

/// The answer also has the accounts of the person on social networks, which aren't ids.
#[derive(Default, Deserialize)]
#[serde(default)]
struct PersonIds {
    #[serde(deserialize_with = "or_default")]
    imdb_id: String,
    #[serde(deserialize_with = "or_default")]
    wikidata_id: String,
    #[serde(deserialize_with = "or_default")]
    tvrage_id: i64,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Found {
    #[serde(deserialize_with = "or_default")]
    person_results: Vec<FoundPerson>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct FoundPerson {
    #[serde(deserialize_with = "or_default")]
    id: i64,
}

impl Tmdb {
    pub fn person(&self, id: &str) -> Result<Person, Failed> {
        self.requests.get(&format!("/3/person/{id}"), &[])
    }

    /// The ids of a person in the other databases.
    pub fn person_ids(&self, id: &str) -> Result<Ids, Failed> {
        let answer: PersonIds = self
            .requests
            .get(&format!("/3/person/{id}/external_ids"), &[])?;
        let mut ids = Ids::default();
        ids.extend(filled("imdb", &answer.imdb_id));
        ids.extend(filled("wikidata", &answer.wikidata_id));
        ids.extend(
            (answer.tvrage_id > 0).then(|| ("tvrage".to_owned(), answer.tvrage_id.to_string())),
        );
        Ok(ids)
    }

    /// The id on TMDb of the person with an id on IMDb, or none that TMDb knows.
    pub fn person_by_imdb(&self, imdb: &str) -> Result<Option<String>, Failed> {
        let answer: Found = self.find("imdb", imdb)?;
        Ok(answer
            .person_results
            .iter()
            .find(|person| person.id > 0)
            .map(|person| person.id.to_string()))
    }
}
