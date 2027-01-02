// What a program says about the copy of a store that it has.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};

use crate::message::{Message, null_is_empty};

/// How many rows each table of a store has, from a copy that is complete. A
/// screen compares its own copy with it, in the tables that both have.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Totals {
    pub tables: BTreeMap<String, u64>,
}

/// Whether the recorder has its Database open, for the `Ready` condition of the
/// Catalog.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StoreReport {
    #[serde(deserialize_with = "null_is_empty")]
    pub database: String,
    /// Whether it records nothing yet, because the Database has no watch
    /// history and an earlier release's store is still there.
    #[serde(deserialize_with = "null_is_empty")]
    pub waits_for_import: bool,
}

impl Message for Totals {}
impl Message for StoreReport {}
