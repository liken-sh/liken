//! The people of `.contributors/`, and the credits that name them.

use super::table::{Row, Stored, Table};
use crate::cells;

pub static CONTRIBUTORS: Table = Table::new(
    "contributors",
    &["path"],
    &[
        "name",
        "born",
        "died",
        "biography",
        "headshot",
        "died_found",
    ],
    Some("contributor:"),
);
pub static CONTRIBUTOR_IDS: Table = Table::new(
    "contributor_ids",
    &["path", "scheme"],
    &["id"],
    Some("contributor-id:"),
);
/// Two entries can hold one id until they are merged. The alias then leads to the entry with the
/// shortest path, whatever the order of a walk, because an alias that moves is a new edit for every
/// copy. It also moves when its entry no longer holds the id, so the rows of `contributor_ids` are
/// written first.
pub static CONTRIBUTOR_ALIASES: Table = Table::new(
    "contributor_aliases",
    &["scheme", "id"],
    &["path"],
    Some("contributor-alias:"),
)
.with_update(
    "UPDATE SET path = excluded.path WHERE contributor_aliases.path <> excluded.path AND (\
     (length(excluded.path), excluded.path) < (length(contributor_aliases.path), contributor_aliases.path) \
     OR NOT EXISTS (SELECT 1 FROM contributor_ids AS held WHERE held.library = contributor_aliases.library \
     AND held.path = contributor_aliases.path AND held.scheme = contributor_aliases.scheme \
     AND held.id = contributor_aliases.id))",
);
pub static CONTRIBUTOR_MERGES: Table = Table::new(
    "contributor_merges",
    &["path"],
    &["merged_into"],
    Some("contributor-merge:"),
);
pub static CREDITS: Table = Table::new(
    "credits",
    &["item", "billing"],
    &["contributor", "name", "part", "role"],
    Some("credit:"),
);

#[derive(Clone, Debug, Default, PartialEq)]
pub struct ContributorRow {
    /// The folder of the person, relative to the root of the library.
    pub path: String,
    pub name: String,
    pub born: String,
    pub died: String,
    /// The day on which the date of the death was found.
    pub died_found: String,
    /// Whether the two files are in the folder.
    pub biography: bool,
    pub headshot: bool,
}

impl Stored for ContributorRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &CONTRIBUTORS,
            cells![
                library.to_owned(),
                self.path.clone(),
                self.name.clone(),
                self.born.clone(),
                self.died.clone(),
                self.biography,
                self.headshot,
                self.died_found.clone(),
            ],
        )
    }
}

/// One id of one person. It is a row of two tables.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct ContributorIdRow {
    pub path: String,
    pub scheme: String,
    pub id: String,
}

/// The rows of `contributor_ids` and then those of `contributor_aliases`, which read them.
pub fn id_rows(library: &str, ids: &[ContributorIdRow]) -> Vec<Row> {
    let held = ids.iter().map(|id| {
        let cells = cells![
            library.to_owned(),
            id.path.clone(),
            id.scheme.clone(),
            id.id.clone()
        ];
        Row::new(&CONTRIBUTOR_IDS, cells)
    });
    let aliases = ids.iter().map(|id| {
        let cells = cells![
            library.to_owned(),
            id.scheme.clone(),
            id.id.clone(),
            id.path.clone()
        ];
        Row::new(&CONTRIBUTOR_ALIASES, cells)
    });
    held.chain(aliases).collect()
}

/// An entry that a merge removed, and the entry that stays.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct ContributorMergeRow {
    pub path: String,
    pub merged_into: String,
}

impl Stored for ContributorMergeRow {
    fn row(&self, library: &str) -> Row {
        let cells = cells![
            library.to_owned(),
            self.path.clone(),
            self.merged_into.clone()
        ];
        Row::new(&CONTRIBUTOR_MERGES, cells)
    }
}

/// One credit of a title. The place in the order is its key, because a person without an entry in
/// `.contributors/` has one too.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct CreditRow {
    pub item: String,
    pub billing: i64,
    pub contributor: String,
    pub name: String,
    pub part: String,
    pub role: String,
}

impl Stored for CreditRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &CREDITS,
            cells![
                library.to_owned(),
                self.item.clone(),
                self.billing,
                self.contributor.clone(),
                self.name.clone(),
                self.part.clone(),
                self.role.clone(),
            ],
        )
    }
}
