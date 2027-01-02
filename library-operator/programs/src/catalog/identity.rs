//! The ids, the other names, and the display names of a title. Each comes from what the volume
//! holds, so a second walk makes the same ones, and the catalog has no id of its own.

use std::collections::BTreeMap;

use sha2::{Digest, Sha256};

use crate::opaque::hexadecimal;

/// What an item is. It leads the id, so a movie and a series with the same number at one provider
/// are two items.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Scope {
    Movie,
    Series,
    Episode,
}

impl Scope {
    pub fn name(self) -> &'static str {
        match self {
            Self::Movie => "movie",
            Self::Series => "series",
            Self::Episode => "episode",
        }
    }

    /// The providers whose id can be the id of the title, the best first. An episode has its id from
    /// the series.
    pub fn providers(self) -> &'static [&'static str] {
        match self {
            Self::Movie => &["tmdb", "imdb"],
            Self::Series => &["tvdb", "tmdb", "imdb"],
            Self::Episode => &[],
        }
    }

    fn ids<'a>(self, ids: &'a BTreeMap<String, String>) -> impl Iterator<Item = String> + 'a {
        self.providers().iter().filter_map(move |provider| {
            let id = ids.get(*provider).filter(|id| !id.is_empty())?;
            Some(format!("{}:{provider}:{id}", self.name()))
        })
    }

    fn of_the_folder(self, folder_key: &str) -> String {
        format!("{}:path:{folder_key}", self.name())
    }
}

/// The id of a title: that of the first provider that has one, such as `movie:tmdb:1001`, or that
/// of its folder, such as `movie:path:the-long-survey-1982`, which a rename of the folder breaks.
pub fn item_id(scope: Scope, ids: &BTreeMap<String, String>, folder_key: &str) -> String {
    scope
        .ids(ids)
        .next()
        .unwrap_or_else(|| scope.of_the_folder(folder_key))
}

/// The id of an episode, such as `episode:tvdb:800001:s02e05` in the series `series:tvdb:800001`.
pub fn episode_id(series: &str, season: i64, episode: i64) -> String {
    let (_, tail) = series.split_once(':').unwrap_or_default();
    format!("episode:{tail}:s{season:02}e{episode:02}")
}

/// Where a name of an item was read.
pub const FROM_PROVIDER: &str = "provider";
pub const FROM_FOLDER: &str = "folder";

/// Every name that leads to an item, with where it was read: one for the folder, one for each
/// provider, also for those whose id is never the id of the title, and the id itself, so a reader
/// never treats the id as a special case.
pub fn names_of(
    scope: Scope,
    ids: &BTreeMap<String, String>,
    folder_key: &str,
    id: &str,
) -> Vec<(String, &'static str)> {
    let mut names: Vec<(String, &str)> = scope.ids(ids).map(|name| (name, FROM_PROVIDER)).collect();
    if !folder_key.is_empty() {
        names.push((scope.of_the_folder(folder_key), FROM_FOLDER));
    }
    if !id.is_empty() && !names.iter().any(|(name, _)| name == id) {
        names.push((id.to_owned(), FROM_PROVIDER));
    }
    for (provider, other) in ids.iter().filter(|(_, other)| !other.is_empty()) {
        let name = format!("{}:{provider}:{other}", scope.name());
        if !names.iter().any(|(held, _)| *held == name) {
            names.push((name, FROM_PROVIDER));
        }
    }
    names
}

/// The title without a leading article, so "The Long Survey" is under L in a list.
pub fn sort_key(title: &str) -> &str {
    ["The ", "A ", "An "]
        .iter()
        .find_map(|article| {
            let (start, rest) = title.split_at_checked(article.len())?;
            nfo::case::equal(start, article).then_some(rest)
        })
        .unwrap_or(title)
}

/// A readable name for an address, such as `the-long-survey-1982`. It is not the id, so a
/// corrected title can change it. A year of 0 is none.
pub fn slug(title: &str, year: i64) -> String {
    let mut slug = String::new();
    let mut gap = false;
    for letter in nfo::case::lower(title).chars() {
        let plain = match letter {
            'a'..='z' | '0'..='9' => Some(letter.to_string()),
            _ => without_accent(letter).map(str::to_owned),
        };
        match plain {
            Some(plain) => {
                if gap && !slug.is_empty() {
                    slug.push('-');
                }
                gap = false;
                slug.push_str(&plain);
            }
            None => gap = true,
        }
    }
    match (slug.is_empty(), year > 0) {
        (_, false) => slug,
        (true, true) => year.to_string(),
        (false, true) => format!("{slug}-{year}"),
    }
}

/// The common letters of the Latin script with an accent, as they are in an address.
const ACCENTS: [(&str, &str); 18] = [
    ("a", "àáâãäåāăą"),
    ("c", "çćĉċč"),
    ("d", "ďđ"),
    ("e", "èéêëēĕėęě"),
    ("g", "ĝğġģ"),
    ("i", "ìíîïĩīĭįı"),
    ("l", "ĺļľŀł"),
    ("n", "ñńņňŉ"),
    ("o", "òóôõöøōŏő"),
    ("r", "ŕŗř"),
    ("s", "śŝşš"),
    ("t", "ţťŧ"),
    ("u", "ùúûüũūŭůűų"),
    ("y", "ýÿŷ"),
    ("z", "źżž"),
    ("ss", "ß"),
    ("ae", "æ"),
    ("oe", "œ"),
];

/// The plain letters for one letter with an accent.
pub(crate) fn without_accent(letter: char) -> Option<&'static str> {
    ACCENTS
        .iter()
        .find(|(_, letters)| letters.contains(letter))
        .map(|(plain, _)| *plain)
}

/// What a title with no id of a provider has for its id: the slug of its folder's name. A name in
/// another script leaves only its year or nothing, and two titles of one year would be one. Such a
/// slug gets the start of a hash of the name.
pub fn folder_key(name: &str) -> String {
    let key = slug(name, 0);
    if key.contains(|letter: char| letter.is_ascii_lowercase()) {
        return key;
    }
    let hash = &hexadecimal(&Sha256::digest(name.as_bytes()))[..8];
    if key.is_empty() {
        return hash.to_owned();
    }
    format!("{key}-{hash}")
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde::Deserialize;

    #[derive(Deserialize)]
    struct Recorded {
        scope: String,
        ids: Option<BTreeMap<String, String>>,
        folder: String,
        id: String,
        episode: String,
        aliases: Vec<(String, String)>,
    }

    #[test]
    fn every_recorded_title_has_the_same_ids() {
        let recorded: Vec<Recorded> =
            serde_json::from_str(include_str!("../../testdata/catalog/ids.json")).unwrap();
        for held in recorded {
            let scope = [Scope::Movie, Scope::Series, Scope::Episode]
                .into_iter()
                .find(|scope| scope.name() == held.scope)
                .unwrap();
            let ids = held.ids.unwrap_or_default();
            let id = item_id(scope, &ids, &held.folder);
            let names: Vec<(String, String)> = names_of(scope, &ids, &held.folder, &id)
                .into_iter()
                .map(|(name, source)| (name, source.to_owned()))
                .collect();
            assert_eq!(
                (&id, episode_id(&id, 2, 105), names),
                (&held.id, held.episode, held.aliases)
            );
        }
    }
}
