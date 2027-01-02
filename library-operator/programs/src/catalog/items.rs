//! The titles, the episodes, the sets, and the other names that lead to them.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use sqlite_client::rusqlite::types::Value;

use super::identity::{Scope, names_of};
use super::table::{Row, Stored, Table};
use crate::cells;

pub static MOVIES: Table = Table::new(
    "movies",
    &["id"],
    &[
        "kind",
        "path",
        "title",
        "sort_key",
        "released",
        "added",
        "art",
        "duration",
        "body",
        "slug",
        "set_id",
        "nfo_facts",
        "arts",
        "content_rating",
        "tagline",
        "rating",
    ],
    Some(ITEM),
);
pub static SETS: Table = Table::new(
    "sets",
    &["id"],
    &[
        "kind", "path", "title", "sort_key", "released", "added", "art", "duration", "body", "slug",
    ],
    Some(ITEM),
);
pub static SERIES: Table = Table::new(
    "series",
    &["id"],
    &[
        "kind",
        "path",
        "title",
        "sort_key",
        "released",
        "added",
        "art",
        "duration",
        "body",
        "slug",
        "nfo_facts",
        "arts",
        "content_rating",
        "tagline",
        "rating",
    ],
    Some(ITEM),
);
pub static EPISODES: Table = Table::new(
    "episodes",
    &["id"],
    &[
        "kind",
        "path",
        "title",
        "sort_key",
        "released",
        "added",
        "art",
        "duration",
        "body",
        "slug",
        "series",
        "season",
        "episode",
        "arts",
        "nfo_facts",
        "content_rating",
        "tagline",
    ],
    Some(ITEM),
);
/// An alias can be the same text as an item's id: a title that gains the id of a provider keeps its
/// earlier id as a name. So the two have marks of their own, or the alias would keep the earlier row.
pub static ALIASES: Table = Table::new("aliases", &["alias"], &["item", "source"], Some("alias:"));

pub(super) const ITEM: &str = "item:";

/// What every kind of item has.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Header {
    pub id: String,
    pub kind: String,
    /// The folder or the file, relative to the root of the library.
    pub path: String,
    pub title: String,
    pub sort_key: String,
    pub slug: String,
    pub released: String,
    /// When it came into the library, in Unix seconds.
    pub added: i64,
    /// The poster, and then every picture, the poster first. A set has only the poster.
    pub art: String,
    pub arts: Vec<String>,
    pub duration: i64,
    /// The facts that the `.nfo` file answers, from `nfo::fact_list`. A set has none.
    pub nfo_facts: String,
}

impl Header {
    // The cells of the columns from the library to the slug.
    pub(super) fn cells(&self, library: &str, body: String) -> Vec<Value> {
        cells![
            library.to_owned(),
            self.id.clone(),
            self.kind.clone(),
            self.path.clone(),
            self.title.clone(),
            self.sort_key.clone(),
            self.released.clone(),
            self.added,
            self.art.clone(),
            self.duration,
            body,
            self.slug.clone(),
        ]
    }

    /// The column `arts`: a list also where it is empty, so a reader always finds one.
    pub fn arts_as_json(&self) -> String {
        json(&self.arts)
    }
}

/// The text of a column with JSON, for a value whose type always has one.
pub(crate) fn json(value: &impl Serialize) -> String {
    let text = crate::json::text(value).unwrap_or_default();
    String::from_utf8(text).unwrap_or_default()
}

/// A person and the part that they play.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct CastMember {
    #[serde(skip_serializing_if = "String::is_empty")]
    pub name: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub role: String,
}

/// What `movie.nfo` holds beside the header.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MovieBody {
    #[serde(skip_serializing_if = "String::is_empty")]
    pub plot: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub tagline: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub cast: Vec<CastMember>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub directors: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub writers: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub studios: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub genres: Vec<String>,
    /// The other titles, which the search matches.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub alternate_titles: Vec<String>,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub collection: String,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub provider_ids: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub country: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub content_rating: String,
    /// The score at each site, on the scale of that site.
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub ratings: BTreeMap<String, f64>,
}

/// What `tvshow.nfo` holds beside the header.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SeriesBody {
    #[serde(skip_serializing_if = "String::is_empty")]
    pub plot: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub tagline: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub cast: Vec<CastMember>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub creators: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub studios: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub genres: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub alternate_titles: Vec<String>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub provider_ids: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub country: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub content_rating: String,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub ratings: BTreeMap<String, f64>,
}

/// What the `.nfo` file of an episode holds beside the header.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EpisodeBody {
    #[serde(skip_serializing_if = "String::is_empty")]
    pub plot: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub directors: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub writers: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub cast: Vec<CastMember>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub provider_ids: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub ratings: BTreeMap<String, f64>,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct MovieRow {
    pub header: Header,
    pub body: MovieBody,
    /// Empty for a film of no set.
    pub set_id: String,
}

impl Stored for MovieRow {
    fn row(&self, library: &str) -> Row {
        let mut cells = self.header.cells(library, json(&self.body));
        cells.extend(cells![
            self.set_id.clone(),
            self.header.nfo_facts.clone(),
            self.header.arts_as_json(),
            self.body.content_rating.clone(),
            self.body.tagline.clone(),
            nfo::wall_rating(&self.body.ratings),
        ]);
        Row::new(&MOVIES, cells)
    }
}

/// A set of films. Its body is an empty object.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct SetRow {
    pub header: Header,
}

impl Stored for SetRow {
    fn row(&self, library: &str) -> Row {
        Row::new(&SETS, self.header.cells(library, "{}".to_owned()))
    }
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct SeriesRow {
    pub header: Header,
    pub body: SeriesBody,
}

impl Stored for SeriesRow {
    fn row(&self, library: &str) -> Row {
        let mut cells = self.header.cells(library, json(&self.body));
        cells.extend(cells![
            self.header.nfo_facts.clone(),
            self.header.arts_as_json(),
            self.body.content_rating.clone(),
            self.body.tagline.clone(),
            nfo::wall_rating(&self.body.ratings),
        ]);
        Row::new(&SERIES, cells)
    }
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct EpisodeRow {
    pub header: Header,
    pub body: EpisodeBody,
    /// The id of its series.
    pub series: String,
    pub season: i64,
    pub episode: i64,
}

impl Stored for EpisodeRow {
    fn row(&self, library: &str) -> Row {
        let mut cells = self.header.cells(library, json(&self.body));
        cells.extend(cells![
            self.series.clone(),
            self.season,
            self.episode,
            self.header.arts_as_json(),
            self.header.nfo_facts.clone(),
            // An episode has no certificate and no tagline. The empty texts say that the row was
            // written with the two columns.
            String::new(),
            String::new(),
        ]);
        Row::new(&EPISODES, cells)
    }
}

/// One name that leads to an item.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct AliasRow {
    pub alias: String,
    pub item: String,
    /// `identity::FROM_PROVIDER` or `identity::FROM_FOLDER`.
    pub source: &'static str,
}

impl Stored for AliasRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &ALIASES,
            cells![
                library.to_owned(),
                self.alias.clone(),
                self.item.clone(),
                self.source.to_owned()
            ],
        )
    }
}

/// Every name of a title, as rows.
pub fn aliases_of(
    scope: Scope,
    ids: &BTreeMap<String, String>,
    folder_key: &str,
    id: &str,
) -> Vec<AliasRow> {
    names_of(scope, ids, folder_key, id)
        .into_iter()
        .map(|(alias, source)| AliasRow {
            alias,
            item: id.to_owned(),
            source,
        })
        .collect()
}
