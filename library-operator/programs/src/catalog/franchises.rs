//! The franchises of a repository: each one, its members in their order, and the episodes of a
//! member that is a part of a series.

use serde::{Deserialize, Serialize};

use super::items::{Header, ITEM, json};
use super::table::{Row, Stored, Table};
use crate::cells;

pub static FRANCHISES: Table = Table::new(
    "franchises",
    &["id"],
    &[
        "kind", "path", "title", "sort_key", "released", "added", "art", "duration", "body",
        "slug", "arts",
    ],
    Some(ITEM),
);
pub static FRANCHISE_MEMBERS: Table = Table::new(
    "franchise_members",
    &["franchise", "position"],
    &[
        "kind",
        "alias",
        "title",
        "released",
        "release_year",
        "timed",
        "time_from",
        "time_to",
        "universes",
    ],
    Some("franchise-member:"),
);
pub static FRANCHISE_RUNS: Table = Table::new(
    "franchise_runs",
    &["franchise", "position", "season", "episode"],
    &[],
    Some("franchise-run:"),
);

/// What a page of the franchise shows beside its members, with the names of the file.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct FranchiseBody {
    #[serde(skip_serializing_if = "String::is_empty")]
    pub universe: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub calendar: Option<Calendar>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub eras: Vec<Era>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub sources: Vec<String>,
}

/// The clock of a franchise. Every time in its file is in this unit, and counts from the event in
/// `zero` where there is one.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Calendar {
    /// `years` or `days`.
    pub unit: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub zero: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub before: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub after: String,
}

/// A named part of the timeline. Two of them can overlap.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Era {
    pub name: String,
    pub from: f64,
    pub to: f64,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct FranchiseRow {
    pub header: Header,
    pub body: FranchiseBody,
}

impl Stored for FranchiseRow {
    fn row(&self, library: &str) -> Row {
        let mut cells = self.header.cells(library, json(&self.body));
        cells.extend(cells![self.header.arts_as_json()]);
        Row::new(&FRANCHISES, cells)
    }
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct FranchiseMemberRow {
    pub franchise: String,
    pub position: i64,
    pub kind: String,
    /// The name of a provider for the title. The library that has the title resolves it.
    pub alias: String,
    pub title: String,
    pub released: String,
    pub release_year: i64,
    pub timed: bool,
    pub time_from: f64,
    pub time_to: f64,
    pub universes: String,
}

impl Stored for FranchiseMemberRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &FRANCHISE_MEMBERS,
            cells![
                library.to_owned(),
                self.franchise.clone(),
                self.position,
                self.kind.clone(),
                self.alias.clone(),
                self.title.clone(),
                self.released.clone(),
                self.release_year,
                self.timed,
                self.time_from,
                self.time_to,
                self.universes.clone(),
            ],
        )
    }
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct FranchiseRunRow {
    pub franchise: String,
    pub position: i64,
    pub season: i64,
    pub episode: i64,
}

impl Stored for FranchiseRunRow {
    fn row(&self, library: &str) -> Row {
        let cells = cells![
            library.to_owned(),
            self.franchise.clone(),
            self.position,
            self.season,
            self.episode
        ];
        Row::new(&FRANCHISE_RUNS, cells)
    }
}
