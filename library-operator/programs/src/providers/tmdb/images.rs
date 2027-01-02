//! The pictures of TMDb: the lists of a title, a season, and an episode, and the sizes of them.

use serde::Deserialize;

use super::Tmdb;
use crate::providers::Failed;
use crate::providers::answer::or_default;

/// Where the pictures of people are.
pub(super) const IMAGES: &str = "https://image.tmdb.org/t/p/";

/// Every picture has this size.
const ORIGINAL: &str = "original";

const CONFIGURATION: &str = "/3/configuration";

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Image {
    #[serde(rename = "file_path", deserialize_with = "or_default")]
    pub path: String,
    /// Empty for a picture without text.
    #[serde(rename = "iso_639_1", deserialize_with = "or_default")]
    pub language: String,
    #[serde(deserialize_with = "or_default")]
    pub vote_average: f64,
    #[serde(deserialize_with = "or_default")]
    pub vote_count: i64,
}

/// A movie and a series have posters, backdrops, and logos. A season has posters, and an episode has
/// stills.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Images {
    #[serde(deserialize_with = "or_default")]
    pub posters: Vec<Image>,
    #[serde(deserialize_with = "or_default")]
    pub backdrops: Vec<Image>,
    #[serde(deserialize_with = "or_default")]
    pub logos: Vec<Image>,
    #[serde(deserialize_with = "or_default")]
    pub stills: Vec<Image>,
}

/// The host of the pictures, and the sizes that it has of each kind.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Configuration {
    #[serde(deserialize_with = "or_default")]
    secure_base_url: String,
    #[serde(deserialize_with = "or_default")]
    pub poster_sizes: Vec<String>,
    #[serde(deserialize_with = "or_default")]
    pub backdrop_sizes: Vec<String>,
    #[serde(deserialize_with = "or_default")]
    pub logo_sizes: Vec<String>,
    #[serde(deserialize_with = "or_default")]
    pub still_sizes: Vec<String>,
}

impl Configuration {
    /// The address of a picture in the wanted size, or in the original one where the sizes of its
    /// kind don't have that.
    pub fn address(&self, sizes: &[String], wanted: &str, path: &str) -> String {
        let size = if sizes.iter().any(|size| size == wanted) {
            wanted
        } else {
            ORIGINAL
        };
        let host = self
            .secure_base_url
            .strip_suffix('/')
            .unwrap_or(&self.secure_base_url);
        format!("{host}/{size}{path}")
    }
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Settings {
    #[serde(deserialize_with = "or_default")]
    images: Configuration,
}

impl Tmdb {
    pub fn configuration(&self) -> Result<Configuration, Failed> {
        let answer: Settings = self.requests.get(CONFIGURATION, &[])?;
        if answer.images.secure_base_url.is_empty() {
            return Err(Failed::Broken {
                provider: super::BLOCK.name,
                path: CONFIGURATION.to_owned(),
                reason: "the answer names no image host".to_owned(),
            });
        }
        Ok(answer.images)
    }

    /// The pictures of what a path names: `/3/movie/1002`, `/3/tv/1002`, `/3/tv/1002/season/1`, or
    /// `/3/tv/1002/season/1/episode/3`.
    pub fn images(&self, of: &str) -> Result<Images, Failed> {
        self.requests.get(&format!("{of}/images"), &[])
    }
}
