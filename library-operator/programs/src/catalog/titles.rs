//! What the catalog knows of a title beside its own row: the genres, the themes, the trailers, and
//! the last attempt of each fact.

use serde::{Serialize, Serializer};

use super::items::json;
use super::table::{Row, Stored, Table};
use crate::cells;

pub static GENRES: Table = Table::new("genres", &["item", "rank"], &["genre"], Some("genre:"));
pub static THEMES: Table = Table::new(
    "themes",
    &["item", "theme"],
    &["kind", "name", "season", "score", "evidence"],
    Some("theme:"),
);
pub static TRAILERS: Table = Table::new(
    "trailers",
    &["item", "provider", "key"],
    &[
        "site",
        "url",
        "name",
        "kind",
        "language",
        "official",
        "published",
        "resolution",
        "score",
        "reason",
    ],
    Some("trailer:"),
);
/// The column `concern` holds the name of the fact. It is a part of the key, so a better name would
/// need the whole table again.
pub static ATTEMPTS: Table = Table::new(
    "attempts",
    &["item", "concern"],
    &["at", "result", "provider", "dataset_modified"],
    Some("attempt:"),
);

/// One genre of a title. The rank is its place in the `.nfo` file, from 0: the first is the main
/// genre of the title.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct GenreRow {
    pub item: String,
    pub rank: i64,
    pub genre: String,
}

/// The rows of the genres of one title, in the order of the `.nfo` file.
pub fn genre_rows(item: &str, genres: &[String]) -> Vec<GenreRow> {
    (0..)
        .zip(genres)
        .map(|(rank, genre)| GenreRow {
            item: item.to_owned(),
            rank,
            genre: genre.clone(),
        })
        .collect()
}

impl Stored for GenreRow {
    fn row(&self, library: &str) -> Row {
        let cells = cells![
            library.to_owned(),
            self.item.clone(),
            self.rank,
            self.genre.clone()
        ];
        Row::new(&GENRES, cells)
    }
}

/// One theme of a movie, a series, or an episode.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct ThemeRow {
    pub item: String,
    pub theme: String,
    /// The table that has the item.
    pub kind: &'static str,
    /// The heading that a person reads.
    pub name: String,
    /// Whether the theme belongs to a time of the year.
    pub season: bool,
    pub score: i64,
    pub evidence: Vec<ThemePoint>,
}

/// One reason for a theme: the signal, its points, and what was found. In JSON it is a list of
/// three, because every screen has a copy of it.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct ThemePoint {
    pub signal: &'static str,
    pub points: i64,
    pub detail: String,
}

impl Serialize for ThemePoint {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        (self.signal, self.points, &self.detail).serialize(serializer)
    }
}

impl Stored for ThemeRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &THEMES,
            cells![
                library.to_owned(),
                self.item.clone(),
                self.theme.clone(),
                self.kind.to_owned(),
                self.name.clone(),
                self.season,
                self.score,
                json(&self.evidence),
            ],
        )
    }
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct TrailerRow {
    pub item: String,
    pub provider: String,
    /// The name of the video at the provider.
    pub key: String,
    pub site: String,
    pub url: String,
    pub name: String,
    pub kind: String,
    pub language: String,
    pub official: bool,
    pub published: String,
    pub resolution: i64,
    pub score: i64,
    pub reason: String,
}

impl Stored for TrailerRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &TRAILERS,
            cells![
                library.to_owned(),
                self.item.clone(),
                self.provider.clone(),
                self.key.clone(),
                self.site.clone(),
                self.url.clone(),
                self.name.clone(),
                self.kind.clone(),
                self.language.clone(),
                self.official,
                self.published.clone(),
                self.resolution,
                self.score,
                self.reason.clone(),
            ],
        )
    }
}

/// The last attempt of one fact at one item. For a fact about a file, the item is its path.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct AttemptRow {
    pub item: String,
    pub fact: String,
    pub at: i64,
    pub result: String,
    /// The providers that answered, with commas between them.
    pub provider: String,
    /// When the dataset file that answered was made, and 0 where none did.
    pub dataset_modified: i64,
}

impl Stored for AttemptRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &ATTEMPTS,
            cells![
                library.to_owned(),
                self.item.clone(),
                self.fact.clone(),
                self.at,
                self.result.clone(),
                self.provider.clone(),
                self.dataset_modified,
            ],
        )
    }
}
