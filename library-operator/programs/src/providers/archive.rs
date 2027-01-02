//! The collection of trailers of the Internet Archive. People upload them, and the collection has
//! whole films too.

use std::time::Duration;

use serde::de::{Deserialize, Deserializer};
use serde_json::Value;

use super::answer::or_default;
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;
use crate::http::escaped;

/// The archive publishes no number of requests.
pub const BLOCK: Block = Block {
    name: "archive",
    base: "https://archive.org",
    pace: Duration::from_millis(250),
    key: NeedsKey::No,
    endpoint: false,
    facts: &[Fact::Trailer],
    fallback: &[],
};

const ITEMS: &str = "20";
const FIELDS: &str = "identifier,title,year,date,licenseurl,mediatype";

pub struct Archive {
    requests: Requests,
    base: String,
}

/// A field as text. People and programs fill the fields, so one can be a text, a number, or a list
/// of texts, of which the first counts. Everything else is empty.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Word(pub String);

impl<'de> Deserialize<'de> for Word {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(Word(match Value::deserialize(from)? {
            Value::String(text) => text,
            Value::Number(number) => number
                .as_f64()
                .map(|number| number.to_string())
                .unwrap_or_default(),
            Value::Array(list) => list
                .first()
                .and_then(Value::as_str)
                .unwrap_or_default()
                .to_owned(),
            _ => String::new(),
        }))
    }
}

/// One item of a search.
#[derive(Clone, Debug, Default, serde::Deserialize, PartialEq)]
#[serde(default)]
pub struct Item {
    #[serde(deserialize_with = "or_default")]
    pub identifier: String,
    pub title: Word,
    pub year: Word,
    pub date: Word,
}

#[derive(Default, serde::Deserialize)]
#[serde(default)]
struct Search {
    #[serde(deserialize_with = "or_default")]
    response: Found,
}

#[derive(Default, serde::Deserialize)]
#[serde(default)]
struct Found {
    #[serde(deserialize_with = "or_default")]
    docs: Vec<Item>,
}

#[derive(Default, serde::Deserialize)]
#[serde(default)]
struct Metadata {
    #[serde(deserialize_with = "or_default")]
    files: Vec<ItemFile>,
}

/// One file of an item.
#[derive(Clone, Debug, Default, serde::Deserialize, PartialEq)]
#[serde(default)]
pub struct ItemFile {
    pub name: Word,
    pub format: Word,
    /// In seconds, or as `h:mm:ss`.
    pub length: Word,
    pub height: Word,
    pub size: Word,
}

impl Archive {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            requests: access.requests(account, None, Vec::new()),
            base: account.base.clone(),
        }
    }

    /// The items with the words of a title next to each other.
    pub fn search(&self, title: &str) -> Result<Vec<Item>, Failed> {
        let query = format!(
            "collection:movie_trailers AND title:(\"{}\")",
            title.replace('"', "\\\"")
        );
        let parameters = [
            ("q", query.as_str()),
            ("fl[]", FIELDS),
            ("rows", ITEMS),
            ("output", "json"),
        ];
        self.requests
            .get::<Search>("/advancedsearch.php", &parameters)
            .map(|answer| answer.response.docs)
    }

    /// The video files of an item.
    pub fn videos(&self, identifier: &str) -> Result<Vec<ItemFile>, Failed> {
        let metadata: Metadata = self.requests.get(&format!("/metadata/{identifier}"), &[])?;
        Ok(metadata
            .files
            .into_iter()
            .filter(ItemFile::is_video)
            .collect())
    }

    /// The page that an item plays on.
    pub fn page_of(identifier: &str) -> String {
        format!("{}/details/{identifier}", BLOCK.base)
    }

    /// The address of one file of an item.
    pub fn address_of(&self, identifier: &str, file: &str) -> String {
        format!("{}/download/{identifier}/{}", self.base, one_part(file))
    }

    /// What a file is pulled through.
    pub fn requests(&self) -> &Requests {
        &self.requests
    }
}

impl ItemFile {
    fn is_video(&self) -> bool {
        const FORMATS: [&str; 13] = [
            "MPEG4",
            "h.264",
            "h.264 IA",
            "Matroska",
            "QuickTime",
            "Ogg Video",
            "WebM",
            "MPEG2",
            "Windows Media",
            "Flash Video",
            "DivX",
            "512Kb MPEG4",
            "Cinepack",
        ];
        const ENDINGS: [&str; 11] = [
            ".mp4", ".mkv", ".mov", ".avi", ".webm", ".ogv", ".m4v", ".wmv", ".flv", ".mpg",
            ".mpeg",
        ];
        let name = nfo::case::lower(&self.name.0);
        FORMATS.contains(&self.format.0.as_str())
            || ENDINGS.iter().any(|ending| name.ends_with(ending))
    }

    /// How long the file plays, where it says so.
    pub fn duration(&self) -> Option<Duration> {
        let parts: Vec<&str> = self.length.0.split(':').collect();
        if parts.len() > 3 {
            return None;
        }
        let mut seconds = 0.0;
        for part in parts {
            let value: f64 = part.trim().parse().ok().filter(|value| *value >= 0.0)?;
            seconds = seconds * 60.0 + value;
        }
        Duration::try_from_secs_f64(seconds).ok()
    }
}

/// A file's name as one part of an address. These signs stay as they are in a path, and in a query
/// they don't.
fn one_part(name: &str) -> String {
    let mut out = String::with_capacity(name.len());
    for letter in name.chars() {
        match letter {
            '$' | '&' | '+' | '=' | ':' | '@' => out.push(letter),
            ' ' => out.push_str("%20"),
            _ => out.push_str(&escaped(letter.encode_utf8(&mut [0; 4]))),
        }
    }
    out
}
