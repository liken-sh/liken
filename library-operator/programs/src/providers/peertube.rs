//! A PeerTube server, which has videos and knows no ids of titles.

use std::time::Duration;

use serde::Deserialize;

use super::answer::or_default;
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;

/// A server allows 50 requests in 10 seconds, unless its owner set another number.
pub const BLOCK: Block = Block {
    name: "peertube",
    base: "",
    pace: Duration::from_millis(250),
    key: NeedsKey::No,
    endpoint: true,
    facts: &[Fact::Trailer],
    fallback: &[],
};

/// How many results a search has, the newest first. A channel of trailers has a few for each title.
const RESULTS: &str = "20";
const NEWEST: &str = "-publishedAt";

pub struct PeerTube {
    requests: Requests,
    base: String,
}

/// One video of a search.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default, rename_all = "camelCase")]
pub struct Video {
    #[serde(deserialize_with = "or_default")]
    pub uuid: String,
    #[serde(rename = "shortUUID", deserialize_with = "or_default")]
    pub short_uuid: String,
    #[serde(deserialize_with = "or_default")]
    pub name: String,
    #[serde(deserialize_with = "or_default")]
    pub published_at: String,
    #[serde(deserialize_with = "or_default")]
    pub language: Language,
}

/// The id is empty where nobody set a language.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Language {
    #[serde(deserialize_with = "or_default")]
    pub id: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Search {
    #[serde(deserialize_with = "or_default")]
    data: Vec<Video>,
}

/// The files of a video. Many servers have them only in the playlists.
#[derive(Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
struct Details {
    #[serde(deserialize_with = "or_default")]
    files: Vec<VideoFile>,
    #[serde(deserialize_with = "or_default")]
    streaming_playlists: Vec<Playlist>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Playlist {
    #[serde(deserialize_with = "or_default")]
    files: Vec<VideoFile>,
}

/// One file of a video. Its address answers the whole file.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default, rename_all = "camelCase")]
pub struct VideoFile {
    #[serde(deserialize_with = "or_default")]
    pub resolution: Resolution,
    #[serde(deserialize_with = "or_default")]
    pub size: i64,
    #[serde(deserialize_with = "or_default")]
    pub file_download_url: String,
}

/// The id is the height, and 0 for a file with the sound alone.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Resolution {
    #[serde(deserialize_with = "or_default")]
    pub id: i64,
}

impl PeerTube {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            requests: access.requests(account, None, Vec::new()),
            base: account.base.clone(),
        }
    }

    pub fn search(&self, text: &str) -> Result<Vec<Video>, Failed> {
        let parameters = [("search", text), ("count", RESULTS), ("sort", NEWEST)];
        self.requests
            .get::<Search>("/api/v1/search/videos", &parameters)
            .map(|answer| answer.data)
    }

    /// The page that a video plays on.
    pub fn page_of(&self, video: &Video) -> String {
        let id = if video.short_uuid.is_empty() {
            &video.uuid
        } else {
            &video.short_uuid
        };
        format!("{}/w/{id}", self.base)
    }

    /// The files of a video that have a picture.
    pub fn files(&self, uuid: &str) -> Result<Vec<VideoFile>, Failed> {
        let details: Details = self.requests.get(&format!("/api/v1/videos/{uuid}"), &[])?;
        let with_a_picture = |files: Vec<VideoFile>| -> Vec<VideoFile> {
            files
                .into_iter()
                .filter(|file| !file.file_download_url.is_empty() && file.resolution.id != 0)
                .collect()
        };
        let files = with_a_picture(details.files);
        if !files.is_empty() {
            return Ok(files);
        }
        Ok(details
            .streaming_playlists
            .into_iter()
            .flat_map(|playlist| with_a_picture(playlist.files))
            .collect())
    }

    /// What a file is pulled through.
    pub fn requests(&self) -> &Requests {
        &self.requests
    }
}
