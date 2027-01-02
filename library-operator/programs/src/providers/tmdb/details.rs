//! What TMDb says about a title itself: its details, its certification, and its videos.

use serde::Deserialize;
use volume::names::Kind;

use super::{Tmdb, either, title_path};
use crate::providers::Failed;
use crate::providers::answer::{Named, names_of, or_default};

/// One call answers the overview, the tagline, and the votes.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Details {
    #[serde(deserialize_with = "or_default")]
    pub overview: String,
    #[serde(deserialize_with = "or_default")]
    pub tagline: String,
    #[serde(deserialize_with = "or_default")]
    genres: Vec<Named>,
    #[serde(deserialize_with = "or_default")]
    production_companies: Vec<Named>,
    #[serde(deserialize_with = "or_default")]
    networks: Vec<Named>,
    #[serde(deserialize_with = "or_default")]
    created_by: Vec<Named>,
    #[serde(deserialize_with = "or_default")]
    release_date: String,
    #[serde(deserialize_with = "or_default")]
    first_air_date: String,
    #[serde(deserialize_with = "or_default")]
    runtime: i64,
    #[serde(deserialize_with = "or_default")]
    episode_run_time: Vec<i64>,
    /// 0 for a title without a vote.
    #[serde(deserialize_with = "or_default")]
    pub vote_average: f64,
    #[serde(deserialize_with = "or_default")]
    pub vote_count: i64,
}

impl Details {
    /// The date of the first release, as TMDb writes it.
    pub fn premiered(&self) -> &str {
        either(&self.release_date, &self.first_air_date)
    }

    /// The length of the movie, or the usual one of an episode.
    pub fn runtime_minutes(&self) -> i64 {
        if self.runtime > 0 {
            self.runtime
        } else {
            self.episode_run_time.first().copied().unwrap_or(0)
        }
    }

    /// The companies, or the networks of a series where TMDb names no company.
    pub fn studios(&self) -> Vec<String> {
        names_of(if self.production_companies.is_empty() {
            &self.networks
        } else {
            &self.production_companies
        })
    }

    pub fn genres(&self) -> Vec<String> {
        names_of(&self.genres)
    }

    /// Who created a series. A movie has nobody here.
    pub fn creators(&self) -> Vec<String> {
        names_of(&self.created_by)
    }
}

/// A movie has the certification at each release date, and a series has it as the rating of a
/// country.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Certifications {
    #[serde(deserialize_with = "or_default")]
    results: Vec<OfACountry>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct OfACountry {
    #[serde(deserialize_with = "or_default")]
    iso_3166_1: String,
    #[serde(deserialize_with = "or_default")]
    rating: String,
    #[serde(deserialize_with = "or_default")]
    release_dates: Vec<Release>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Release {
    #[serde(deserialize_with = "or_default")]
    certification: String,
}

/// A video of a title. TMDb has only the key of it on another site.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Video {
    #[serde(rename = "iso_639_1", deserialize_with = "or_default")]
    pub language: String,
    #[serde(deserialize_with = "or_default")]
    pub name: String,
    #[serde(deserialize_with = "or_default")]
    pub key: String,
    /// `YouTube` or `Vimeo`.
    #[serde(deserialize_with = "or_default")]
    pub site: String,
    /// The lines of the picture.
    #[serde(deserialize_with = "or_default")]
    pub size: i64,
    /// Such as `Trailer` or `Teaser`.
    #[serde(rename = "type", deserialize_with = "or_default")]
    pub kind: String,
    #[serde(deserialize_with = "or_default")]
    pub official: bool,
    #[serde(deserialize_with = "or_default")]
    pub published_at: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Videos {
    #[serde(deserialize_with = "or_default")]
    results: Vec<Video>,
}

impl Tmdb {
    pub fn details(&self, kind: Kind, id: i64) -> Result<Details, Failed> {
        self.requests.get(&title_path(kind, id), &[])
    }

    /// The certification in a country, such as `US`, and an empty text where it has none.
    pub fn certification(&self, kind: Kind, id: i64, country: &str) -> Result<String, Failed> {
        let list = match kind {
            Kind::Series => "content_ratings",
            Kind::Movies | Kind::Franchises => "release_dates",
        };
        let answer: Certifications = self
            .requests
            .get(&format!("{}/{list}", title_path(kind, id)), &[])?;
        let of_the_country = answer
            .results
            .iter()
            .filter(|result| result.iso_3166_1 == country);
        let all = of_the_country.flat_map(|result| {
            std::iter::once(&result.rating).chain(
                result
                    .release_dates
                    .iter()
                    .map(|release| &release.certification),
            )
        });
        Ok(all
            .map(|text| text.trim())
            .find(|text| !text.is_empty())
            .unwrap_or_default()
            .to_owned())
    }

    pub fn videos(&self, kind: Kind, id: i64) -> Result<Vec<Video>, Failed> {
        self.requests
            .get::<Videos>(&format!("{}/videos", title_path(kind, id)), &[])
            .map(|answer| answer.results)
    }
}
