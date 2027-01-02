//! Fanart.tv, which has pictures alone. It is the only provider of clear art, landscapes, discs, and
//! the banners of a season.

use std::time::Duration;

use serde::Deserialize;
use volume::names::Kind;

use super::answer::or_default;
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;
use crate::http::{Key, Secret};

/// Fanart.tv publishes no number of requests.
pub const BLOCK: Block = Block {
    name: "fanart",
    base: "https://webservice.fanart.tv",
    pace: Duration::from_millis(100),
    key: NeedsKey::Required,
    endpoint: false,
    facts: &[
        Fact::Poster,
        Fact::Backdrop,
        Fact::Logo,
        Fact::Clearart,
        Fact::Banner,
        Fact::Landscape,
        Fact::Discart,
        Fact::SeasonPoster,
        Fact::SeasonBanner,
    ],
    fallback: &[],
};

pub struct Fanart {
    requests: Requests,
}

/// One picture.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Image {
    #[serde(deserialize_with = "or_default")]
    pub url: String,
    /// `00` for a picture without text.
    #[serde(deserialize_with = "or_default")]
    pub lang: String,
    /// How many people like it, as a text.
    #[serde(deserialize_with = "or_default")]
    pub likes: String,
    /// The number of a season or `all`, for the pictures of seasons alone.
    #[serde(deserialize_with = "or_default")]
    pub season: String,
}

/// The pictures of a movie or of a series, one list for each type.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Images {
    #[serde(
        alias = "movieposter",
        alias = "tvposter",
        deserialize_with = "or_default"
    )]
    pub posters: Vec<Image>,
    #[serde(
        alias = "moviebackground",
        alias = "showbackground",
        deserialize_with = "or_default"
    )]
    pub backgrounds: Vec<Image>,
    /// Logos with many lines, which are in a list of their own.
    #[serde(
        alias = "hdmovielogo",
        alias = "hdtvlogo",
        deserialize_with = "or_default"
    )]
    pub hd_logos: Vec<Image>,
    #[serde(
        alias = "movielogo",
        alias = "clearlogo",
        deserialize_with = "or_default"
    )]
    pub logos: Vec<Image>,
    #[serde(
        alias = "hdmovieclearart",
        alias = "hdclearart",
        deserialize_with = "or_default"
    )]
    pub hd_clearart: Vec<Image>,
    #[serde(
        alias = "movieart",
        alias = "clearart",
        deserialize_with = "or_default"
    )]
    pub clearart: Vec<Image>,
    #[serde(
        alias = "moviebanner",
        alias = "tvbanner",
        deserialize_with = "or_default"
    )]
    pub banners: Vec<Image>,
    #[serde(
        alias = "moviethumb",
        alias = "tvthumb",
        deserialize_with = "or_default"
    )]
    pub thumbs: Vec<Image>,
    #[serde(rename = "moviedisc", deserialize_with = "or_default")]
    pub discs: Vec<Image>,
    #[serde(rename = "seasonposter", deserialize_with = "or_default")]
    pub season_posters: Vec<Image>,
    #[serde(rename = "seasonbanner", deserialize_with = "or_default")]
    pub season_banners: Vec<Image>,
}

impl Fanart {
    pub fn new(access: &Access, account: &Account) -> Self {
        let key = Key::Query("api_key", Secret::new(&account.key));
        Self {
            requests: access.requests(account, Some(key), Vec::new()),
        }
    }

    /// The pictures of a title, or none where Fanart.tv doesn't have it. A movie has its id of TMDb
    /// or of IMDb here, and a series the one of TheTVDB.
    pub fn images(&self, kind: Kind, id: &str) -> Result<Option<Images>, Failed> {
        let list = match kind {
            Kind::Series => "tv",
            Kind::Movies | Kind::Franchises => "movies",
        };
        match self.requests.get(&format!("/v3/{list}/{id}"), &[]) {
            Err(failed) if failed.answered_with(404) => Ok(None),
            answer => answer.map(Some),
        }
    }

    /// Reads a picture into memory.
    pub fn file(&self, address: &str) -> Result<Vec<u8>, Failed> {
        self.requests.file(address)
    }
}
