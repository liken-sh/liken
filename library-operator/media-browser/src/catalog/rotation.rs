// The rotation of the subgenres. The home page has a strip for a few of them
// each day, and each has its turn before one comes back, however many titles
// it holds. The strips depend on the civil date and on which subgenres the
// catalog holds, and on nothing else, so every screen shows the same ones and
// none keeps a record of what it showed.

use super::draw::{self, Date};
use super::query::{Query, Sort};
use super::recency::FLOOR;
use super::theme::Held;

/// How many subgenres have a strip each day.
pub const DAILY: usize = 4;

// The fewest places from one turn of a subgenre to its next: two days of
// places, so no strip shows on two days in a row, or half the count where that
// is more. A longer distance would leave less of the order to the shuffle.
// Fewer subgenres than two days of places are as far apart as they can be.
fn apart(count: usize) -> usize {
    (DAILY * 2).max(count / 2).min(count)
}

// The day the first cycle starts. Any fixed day would do.
const START: Date = Date {
    year: 2026,
    month: 1,
    day: 1,
};

/// The strips of the subgenres on this day. A subgenre with too few titles
/// for a strip has no turn, and neither does a season, which has its own
/// days.
///
/// The days take their places from one long line of cycles, `DAILY` places a
/// day. A cycle is every subgenre once, in an order of its own. Where the
/// count does not divide by `DAILY`, the last day of a cycle takes its other
/// places from the start of the next one.
///
/// A subgenre that joins or leaves changes the length of every cycle, so the
/// strips of that day and the days after it can be others.
pub fn strips(held: &[Held], today: Date) -> Vec<Query> {
    let mut keyed: Vec<(u64, &Held)> = held
        .iter()
        .filter(|held| !held.seasonal && held.titles >= FLOOR as u64)
        .map(|held| (draw::hashed(0, "subgenre", &held.theme.slug), held))
        .collect();
    keyed.sort_by(|(_, one), (_, other)| one.theme.slug.cmp(&other.theme.slug));
    let keys: Vec<u64> = keyed.iter().map(|(key, _)| *key).collect();
    places(&keys, today)
        .into_iter()
        .map(|index| Query::Subgenre {
            theme: keyed[index].1.theme.clone(),
            sort: Sort::Newest,
        })
        .collect()
}

// Which of the subgenres have the day's places. The order of a cycle depends
// on the one before it, so this walks every cycle from the first. A year of
// days is about 1,500 places, so the walk costs far less than one read.
fn places(keys: &[u64], today: Date) -> Vec<usize> {
    let count = keys.len();
    if count <= DAILY {
        return (0..count).collect();
    }
    let days = (today.seconds() - START.seconds()).unsigned_abs() / 86_400;
    let first = days as usize * DAILY;
    let mut order = Vec::new();
    for cycle in 0..=first / count {
        order = following(&order, keys, cycle);
    }
    let mut line = order.clone();
    line.extend(following(&order, keys, first / count + 1));
    line.into_iter().skip(first % count).take(DAILY).collect()
}

// The order of one cycle, after the order of the one before it, which is
// empty for the first cycle. Each place takes the first subgenre of the
// cycle's shuffle that had its last turn at least [`apart`] places ago. There
// is always one: the last turns that are too near are fewer than the subgenres
// still waiting.
fn following(previous: &[usize], keys: &[u64], cycle: usize) -> Vec<usize> {
    let mut waiting: Vec<usize> = (0..keys.len()).collect();
    waiting.sort_by_key(|index| (draw::mixed(keys[*index] ^ cycle as u64), *index));
    let apart = apart(keys.len());
    (0..keys.len())
        .map(|place| {
            let near = previous.len().min(keys.len() - apart + 1 + place);
            let next = waiting
                .iter()
                .position(|index| !previous[near..].contains(index))
                .unwrap_or_default();
            waiting.remove(next)
        })
        .collect()
}

#[cfg(test)]
mod tests;
