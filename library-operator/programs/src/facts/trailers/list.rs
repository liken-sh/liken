//! Which of the videos that the providers named stay in the list of a title, in which order, and
//! which one of them is pulled.

use std::cmp::Reverse;
use std::collections::BTreeMap;

use volume::ledger::Trailer;

use super::names::folded;
use crate::catalog::titles::TrailerRow;

/// The most entries of one provider.
const OF_A_PROVIDER: usize = 5;

/// The list of a title, with one entry for each name that a provider has, and the best ones of each
/// provider. Two providers with one name have two videos, and both stay.
pub fn kept(entries: Vec<Trailer>) -> Vec<Trailer> {
    let mut kept: Vec<Trailer> = Vec::new();
    let mut places: BTreeMap<(String, String), usize> = BTreeMap::new();
    for entry in entries {
        let name = (entry.provider.clone(), folded(&entry.name));
        match places.get(&name) {
            Some(&place) if is_better(&entry, &kept[place]) => kept[place] = entry,
            Some(_) => {}
            None => {
                places.insert(name, kept.len());
                kept.push(entry);
            }
        }
    }
    // Both sorts are stable, so entries with equal scores stay in the order of the answer until the
    // list is cut, and the key then decides.
    kept.sort_by(|one, other| {
        one.provider
            .cmp(&other.provider)
            .then(other.score.cmp(&one.score))
    });
    let mut of_the_provider: BTreeMap<String, usize> = BTreeMap::new();
    kept.retain(|entry| {
        let count = of_the_provider.entry(entry.provider.clone()).or_default();
        *count += 1;
        *count <= OF_A_PROVIDER
    });
    kept.sort_by(|one, other| {
        let order = |entry: &Trailer| {
            (
                entry.provider.clone(),
                Reverse(entry.score),
                entry.key.clone(),
            )
        };
        order(one).cmp(&order(other))
    });
    kept
}

/// Whether an entry takes the place of the one before it with the same name: the higher score, and
/// then the earlier day, with a day before none.
fn is_better(entry: &Trailer, held: &Trailer) -> bool {
    let order = |entry: &Trailer| (Reverse(entry.score), entry.published.is_empty());
    order(entry)
        .cmp(&order(held))
        .then_with(|| entry.published.cmp(&held.published))
        .is_lt()
}

/// The trailer to pull: the one with the best score, the highest picture, and the earliest day, from
/// a site that this container can pull from.
pub fn chosen(rows: &[TrailerRow], can_pull: impl Fn(&str) -> bool) -> Option<&TrailerRow> {
    let order = |row: &&TrailerRow| {
        (
            Reverse(row.score),
            Reverse(row.resolution),
            row.published.clone(),
        )
    };
    rows.iter()
        .filter(|row| can_pull(&row.site))
        .min_by_key(order)
}

/// The most bytes that one pulled file may take on the volume.
pub const LARGEST_FILE: u64 = 512 << 20;

/// One video file that a site has of a trailer.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct File {
    pub address: String,
    /// 0 where the site doesn't say it.
    pub height: i64,
    /// 0 where the site doesn't say it.
    pub size: i64,
}

/// The file to pull: the highest one that is no higher than the film, or else the lowest one above
/// it. One that the site says is too large is left where it is, because its pull would fail.
pub fn chosen_file(files: &[File], height_of_the_film: i64) -> Option<&File> {
    let small = || {
        files
            .iter()
            .filter(|file| u64::try_from(file.size).unwrap_or(0) <= LARGEST_FILE)
    };
    let (fits, above) = (
        small().filter(|file| file.height <= height_of_the_film),
        small().filter(|file| file.height > height_of_the_film),
    );
    // The first of two with one height.
    fits.min_by_key(|file| Reverse(file.height))
        .or_else(|| above.min_by_key(|file| file.height))
}
