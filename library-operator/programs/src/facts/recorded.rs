//! How the facts read and compare names, from `testdata/facts/names.json`, which
//! `record_factnames_test.go` writes.

use serde::Deserialize;

#[derive(Deserialize)]
pub(crate) struct Names {
    pub titles: Vec<Title>,
    pub files: Vec<File>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct Title {
    pub text: String,
    pub plain: String,
    pub title: String,
    pub qualifier: String,
    pub year: i64,
    pub country: String,
    /// The folder of a person with this name, without an id and with two.
    pub folder: String,
    pub folder_with_an_id: String,
    pub one_line: String,
}

/// A file, and what its name says of an episode. The title is empty where it says nothing.
#[derive(Deserialize)]
pub(crate) struct File {
    pub name: String,
    pub season: i64,
    pub episode: i64,
    pub title: String,
}

pub(crate) fn names() -> Names {
    serde_json::from_str(include_str!("../../testdata/facts/names.json")).unwrap()
}
