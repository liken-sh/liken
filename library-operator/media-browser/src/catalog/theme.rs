// A theme is what a title is about in one word: Christmas, or heists. The
// catalog holds a row for each title of each theme, with how strongly the
// title belongs to it. This module holds the orders those rows are read in,
// and the subgenres' place in the day's draw.

use super::Slot;
use super::draw::{Date, Turn};
use super::pool::{Candidate, Kind};
use super::query::{Query, SeasonSort, Sort};
use super::recency::FLOOR;
use crate::catalog::Score;

/// One theme: the key its rows carry, and the name a heading draws. Every
/// strip of the home page holds a query, and a query may hold a theme, so
/// the two texts are boxed to keep a strip small.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Theme {
    pub slug: Box<str>,
    pub name: Box<str>,
}

/// How much of one theme the catalog holds: its films and series together,
/// and its episodes. `seasonal` is a theme that belongs to a time of the
/// year, and every other theme is a subgenre.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Held {
    pub theme: Theme,
    pub seasonal: bool,
    pub titles: u64,
    pub episodes: u64,
}

/// One title or episode of a theme as its read answers it: the points the
/// scan gave it, its rating, its sort key, and its slot.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Member {
    pub points: i64,
    pub rating: Option<Score>,
    pub key: String,
    pub slot: Slot,
}

/// The slots of a season in one of its orders.
pub fn ordered(members: Vec<Member>, theme: &Theme, sort: SeasonSort) -> Vec<Slot> {
    let members = match sort {
        SeasonSort::By(sort) => return sorted(members, sort),
        SeasonSort::Strongest => strongest(members),
        SeasonSort::Picked(today) => picked(members, theme, today),
    };
    members.into_iter().map(|member| member.slot).collect()
}

/// The slots of a theme in one of the plain orders. A title that ties with
/// another keeps its place from [`strongest`], and a rating order's slots
/// carry the rating their cards show.
pub fn sorted(members: Vec<Member>, sort: Sort) -> Vec<Slot> {
    let mut members = strongest(members);
    members.sort_by(|one, other| match sort {
        Sort::Newest => other.slot.released.cmp(&one.slot.released),
        Sort::Oldest => one.slot.released.cmp(&other.slot.released),
        Sort::Highest | Sort::Lowest => sort
            .scored(one.rating, other.rating)
            .then_with(|| one.key.cmp(&other.key)),
        Sort::Title => one.key.cmp(&other.key),
    });
    members
        .into_iter()
        .map(|member| Slot {
            score: member.rating.filter(|_| sort.rates()),
            ..member.slot
        })
        .collect()
}

/// The members, the ones the theme fits best first. The higher rating
/// breaks a tie, then the sort key, so the order is the same on every read.
pub fn strongest(mut members: Vec<Member>) -> Vec<Member> {
    members.sort_by(|one, other| {
        other
            .points
            .cmp(&one.points)
            .then_with(|| Sort::Highest.scored(one.rating, other.rating))
            .then_with(|| one.key.cmp(&other.key))
            .then_with(|| one.slot.library.cmp(&other.slot.library))
            .then_with(|| one.slot.id.cmp(&other.slot.id))
    });
    members
}

/// The members in the order one day shows them: each with a turn of its own,
/// and a chance of an early one that grows with its points, so the strongest
/// are likely near the front and tomorrow's order is another. A member that
/// comes or goes changes the order of no two others.
pub fn picked(members: Vec<Member>, theme: &Theme, today: Date) -> Vec<Member> {
    let mut turns: Vec<(Turn, Member)> = members
        .into_iter()
        .map(|member| {
            let turn = Turn::of(today, &theme.slug, &member.slot.id, chance(&member));
            (turn, member)
        })
        .collect();
    turns.sort_by(|(turn, one), (other_turn, other)| {
        turn.cmp(other_turn)
            .then_with(|| one.slot.library.cmp(&other.slot.library))
            .then_with(|| one.slot.id.cmp(&other.slot.id))
    });
    turns.into_iter().map(|(_, member)| member).collect()
}

// The chance of one member, as the cube of its points. By the points alone,
// the 272 horror films that are in Halloween for their genre outweigh the 15
// that are about Halloween, and those are rare in a strip.
fn chance(member: &Member) -> u64 {
    member.points.clamp(1, 1_000).unsigned_abs().pow(3)
}

/// The subgenres the day may draw. They are of the genres' kind, so a day
/// has a genre or a subgenre and the page is no longer. They weigh together
/// what the genres do, so each has about half of the days: by their counts
/// alone, the few hundred titles of the subgenres would lose nearly every
/// day to the thousands of the genres. A season is never drawn, because it
/// has its own days.
pub fn candidates(held: &[Held], pool: &[Candidate]) -> Vec<Candidate> {
    let subgenres: Vec<&Held> = held
        .iter()
        .filter(|held| !held.seasonal && held.titles >= FLOOR as u64)
        .collect();
    let genres: u64 = pool
        .iter()
        .filter(|candidate| candidate.kind() == Kind::Genre)
        .map(|candidate| candidate.weight)
        .sum();
    let titles: u64 = subgenres.iter().map(|held| held.titles).sum();
    subgenres
        .into_iter()
        .map(|held| Candidate {
            query: Query::Subgenre {
                theme: held.theme.clone(),
                sort: Sort::Highest,
            },
            name: held.theme.name.to_string(),
            weight: (held.titles * genres.max(titles) / titles).max(1),
        })
        .collect()
}

#[cfg(test)]
mod tests;
