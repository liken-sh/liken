// The continue-watching row: the leaves the audience's threads offer,
// one card per leaf with the reasons stacked on it, newest thread first.
// The row reads every play of the audience once, finds the containers
// those plays seed (the film, its set, the series, and every franchise the
// work belongs to), walks each one, and folds the offers into cards. A
// press on a card opens the page its first reason points at.

mod arrival;
pub(crate) mod containers;
mod reason;

use std::collections::{HashMap, HashSet};

pub use reason::Reason;

use self::containers::{Container, MOVIES, Work};
use crate::catalog::progress::{Version, thread};
use crate::catalog::recency::SHOWN;
use crate::catalog::{Entry, Membership, Resume, Slot, Source};
use crate::screens::{InFranchise, Item, facts};

/// The heading over the row.
pub const HEADING: &str = "Continue watching";

// The kind word a play of a series carries, as the progress read writes
// it.
const SERIES: &str = "series";

// One card of the row: the leaf as a slot, with the position to resume
// at where a thread stands unfinished on it; the reasons in their order;
// and the recorded time of the newest play that moved a thread onto it,
// or the arrival of a new episode for a caught-up audience, which the row
// sorts on.
#[derive(Debug, Clone, PartialEq)]
pub struct Card {
    pub slot: Slot,
    pub reasons: Vec<Reason>,
    pub recorded: i64,
    order: (Version, String),
}

// The row for these people: at most `SHOWN` cards, newest first.
pub fn cards(source: &mut dyn Source, people: &[String]) -> Vec<Card> {
    let plays = grouped(source.continue_watching(people));
    let mut cards: Vec<Card> = Vec::new();
    let mut episodes = containers::Episodes::default();
    for container in seeded(source, &plays) {
        let leaves = containers::leaves(source, &mut episodes, &container);
        let Some(offer) = thread::walk(leaves.len(), &containers::on_leaves(&leaves, &plays))
        else {
            continue;
        };
        let leaf = &leaves[offer.leaf];
        let arrived = match &container {
            Container::Series { library, id, .. } => {
                arrival::new_episode(&episodes.of(source, library, id), &offer)
            }
            _ => None,
        };
        let reason = match (&offer.progress, &container, arrived) {
            (Some(_), _, _) => Reason::Resume {
                series: leaf
                    .slot
                    .episode
                    .as_ref()
                    .map(|place| place.name.clone())
                    .unwrap_or_default(),
            },
            (None, Container::Series { title, .. }, Some(_)) => Reason::New {
                series: title.clone(),
            },
            (None, _, _) => match containers::title(source, &container) {
                Some(title) => next_in(&container, leaf.member, title),
                None => continue,
            },
        };
        let mut slot = leaf.slot.clone();
        slot.progress = offer.progress;
        let order =
            arrived.map_or_else(|| offer.standing.order(), |at| (Version::of_second(at), ""));
        fold(
            &mut cards,
            slot,
            reason,
            arrived.unwrap_or(offer.recorded),
            order,
        );
    }
    for card in &mut cards {
        reason::stacked(&mut card.reasons);
    }
    cards.sort_by(|a, b| b.order.cmp(&a.order));
    cards.truncate(SHOWN);
    cards
}

// The "next in" reason of one container, spelled with its title.
pub(crate) fn next_in(container: &Container, member: i64, title: String) -> Reason {
    match container {
        Container::Film(_) | Container::Series { .. } => Reason::Series(title),
        Container::Set { .. } => Reason::Set(title),
        Container::Franchise(membership) => Reason::Franchise {
            library: membership.library.clone(),
            id: membership.id.clone(),
            position: member,
            title,
            runs: runs_of(membership, member),
        },
    }
}

// The runs of the member at this position in the membership, and none
// where the membership holds no such member, which is the whole show.
fn runs_of(membership: &Membership, member: i64) -> Vec<(i64, i64)> {
    membership
        .members
        .iter()
        .find(|entry| entry.position == member)
        .map(|entry| entry.runs.clone())
        .unwrap_or_default()
}

// One offer onto the cards. The card of the same leaf takes the reason,
// the newer time, and the resume position where this thread resumes. A
// leaf no card holds becomes one.
fn fold(cards: &mut Vec<Card>, slot: Slot, reason: Reason, recorded: i64, order: (Version, &str)) {
    let order = (order.0, order.1.to_owned());
    let same = |card: &Card| {
        card.slot.library == slot.library && card.slot.kind == slot.kind && card.slot.id == slot.id
    };
    match cards.iter_mut().find(|card| same(card)) {
        Some(card) => {
            card.reasons.push(reason);
            if order > card.order {
                card.recorded = recorded;
                card.order = order;
            }
            if slot.progress.is_some() {
                card.slot.progress = slot.progress;
            }
        }
        None => cards.push(Card {
            slot,
            reasons: vec![reason],
            order,
            recorded,
        }),
    }
}

// Every play of the audience, keyed by the work it names, in the order
// the read answered them.
fn grouped(plays: Vec<Resume>) -> HashMap<Work, Vec<Resume>> {
    let mut grouped: HashMap<Work, Vec<Resume>> = HashMap::new();
    for play in plays {
        grouped
            .entry((play.library.clone(), play.id.clone()))
            .or_default()
            .push(play);
    }
    grouped
}

// The containers the plays seed, each once, in the order of the newest
// play of each work. Only a work with a play that names exactly the
// audience seeds any, because a container with no such play has no
// thread. A film seeds itself, its set, and its franchises. A series seeds
// itself and its franchises.
// The franchises come from one read over every seed work, and each
// franchise is walked once, in the order of the newest play of the works
// that seeded it.
fn seeded(source: &mut dyn Source, plays: &HashMap<Work, Vec<Resume>>) -> Vec<Container> {
    let mut works: Vec<&Resume> = plays
        .values()
        .filter_map(|plays| {
            plays
                .iter()
                .filter(|play| play.exact)
                .max_by_key(|play| play.progress.order())
        })
        .collect();
    works.sort_by_key(|work| {
        (
            std::cmp::Reverse(work.progress.order()),
            work.library.clone(),
            work.id.clone(),
        )
    });
    let named: Vec<Work> = works
        .iter()
        .map(|work| (work.library.clone(), work.id.clone()))
        .collect();
    let mut franchises = source.memberships(&named);
    let mut seen: HashSet<(u8, String, String)> = HashSet::new();
    let mut containers = Vec::new();
    for work in works {
        let mut of_work = of_work(source, work);
        let (mine, rest): (Vec<Membership>, Vec<Membership>) = franchises
            .drain(..)
            .partition(|membership| membership.members.iter().any(|entry| names(entry, work)));
        franchises = rest;
        of_work.extend(mine.into_iter().map(Container::Franchise));
        for container in of_work {
            if seen.insert(container.key()) {
                containers.push(container);
            }
        }
    }
    containers
}

// Whether one entry of an order is this work.
fn names(entry: &Entry, work: &Resume) -> bool {
    entry
        .held
        .as_ref()
        .is_some_and(|held| held.library == work.library && held.id == work.id)
}

// The containers one work seeds, its franchises aside.
fn of_work(source: &mut dyn Source, work: &Resume) -> Vec<Container> {
    let mut containers = Vec::new();
    if work.kind == SERIES {
        containers.push(Container::Series {
            library: work.library.clone(),
            id: work.id.clone(),
            title: work.title.clone(),
        });
    } else {
        let Some(details) = source.movie(&work.library, &work.id) else {
            return Vec::new();
        };
        containers.push(Container::Film(Box::new(Slot {
            library: work.library.clone(),
            kind: MOVIES.to_string(),
            id: work.id.clone(),
            title: work.title.clone(),
            released: work.released.clone(),
            art: work.art.clone(),
            duration: details.duration,
            rating: details.rating,
            tagline: details.tagline,
            ..Slot::default()
        })));
        if !details.set_id.is_empty() {
            containers.push(Container::Set {
                library: work.library.clone(),
                id: details.set_id,
            });
        }
    }
    containers
}

// One card as the item the strip draws: the caption every slot of its
// kind takes, the reasons as the second line, and the member the first
// reason opens where that reason is a franchise.
pub fn item(card: Card) -> Item {
    let under = under(&card.slot, &card.reasons);
    let franchise = card.reasons.first().and_then(in_franchise);
    Item::resumed(card.slot, under, franchise)
}

// The second line of a card: every reason, and the season of an episode
// leaf after them.
pub(crate) fn under(slot: &Slot, reasons: &[Reason]) -> String {
    let season = slot
        .episode
        .as_ref()
        .map(|place| format!("S{:02}", place.season))
        .unwrap_or_default();
    facts::joined(&[&reason::line(reasons), &season])
}

// The franchise member a reason names, and nothing for every other reason.
pub(crate) fn in_franchise(reason: &Reason) -> Option<InFranchise> {
    match reason {
        Reason::Franchise {
            library,
            id,
            position,
            runs,
            ..
        } => Some(InFranchise {
            library: library.clone(),
            id: id.clone(),
            position: *position,
            runs: runs.clone(),
        }),
        _ => None,
    }
}

#[cfg(test)]
mod tests;
