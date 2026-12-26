// The order of the strips down the page. No two of one kind are one above the
// other while a strip of another kind is left to go between them.

use std::cmp::Reverse;

use super::{Block, Row};
use crate::catalog::Query;
use crate::catalog::pool::Kind;

/// The strips in the order of the page, once they are read. A strip that holds
/// nothing draws nothing, so it separates no two others.
///
/// The first strip for the people who died lately is under the
/// continue-watching row and the strip of what somebody recommended, and each
/// further one is behind the next strip that a person sees: the season's,
/// which stay together, then the released one, then the added one. Those that
/// are left over join the strips the day chose, which are in the order
/// [`spread`] finds.
pub(super) fn arrange(blocks: Vec<Block>) -> Vec<Block> {
    let (mut page, mut remembered, mut chosen, mut below) = (vec![], vec![], vec![], vec![]);
    let (mut season, mut released, mut added) = (vec![], vec![], vec![]);
    for block in blocks {
        let group = match block.row() {
            Row::Banner | Row::Continue | Row::Query(Query::Recommended { .. }) => &mut page,
            Row::Query(Query::InMemoriam { .. } | Query::Remembered { .. }) => &mut remembered,
            Row::Query(Query::Season { .. } | Query::SeasonEpisodes { .. }) => &mut season,
            Row::Query(Query::Released { .. }) => &mut released,
            Row::Query(Query::Added { .. }) => &mut added,
            Row::Query(_) => &mut chosen,
            Row::Libraries | Row::Genres | Row::Subgenres | Row::Franchises => &mut below,
        };
        group.push(block);
    }

    let seen = |block: &Block| !block.is_empty();
    let (remembered, mut empty): (Vec<Block>, Vec<Block>) = remembered.into_iter().partition(seen);
    let mut remembered = remembered.into_iter();
    page.extend(remembered.next());
    for group in [season, released, added] {
        let parts = group.iter().any(seen);
        page.extend(group);
        if parts {
            page.extend(remembered.next());
        }
    }

    let (shown, unseen): (Vec<Block>, Vec<Block>) = remembered.chain(chosen).partition(seen);
    empty.extend(unseen);
    let kinds: Vec<Option<Kind>> = shown.iter().map(|block| block.row().kind()).collect();
    let order = spread(nearest(page.iter().rev()), &kinds, nearest(below.iter()));
    let mut shown: Vec<Option<Block>> = shown.into_iter().map(Some).collect();
    page.extend(order.into_iter().filter_map(|index| shown[index].take()));
    page.extend(empty);
    page.extend(below);
    page
}

// The kind of the first of these that a person sees.
fn nearest<'a>(mut blocks: impl Iterator<Item = &'a Block>) -> Option<Kind> {
    blocks.find(|block| !block.is_empty())?.row().kind()
}

/// The order that puts as few strips as possible next to one of their own
/// kind, as indexes into `kinds`. `above` and `below` are the kinds of the
/// strips around them, and a strip with no kind may stand next to any other.
/// Two of a kind that have to touch do so at the end. Among the orders that are
/// as good, the kind with the most strips left goes first, and then the strip
/// that came first.
fn spread(above: Option<Kind>, kinds: &[Option<Kind>], below: Option<Kind>) -> Vec<usize> {
    let mut above = above;
    let mut waiting: Vec<usize> = (0..kinds.len()).collect();
    let mut order = Vec::new();
    while !waiting.is_empty() {
        let next = (0..waiting.len())
            .min_by_key(|at| {
                let mut rest: Vec<Option<Kind>> = waiting.iter().map(|at| kinds[*at]).collect();
                let kind = rest.remove(*at);
                let alike = rest.iter().filter(|other| **other == kind).count();
                let touches = usize::from(kind.is_some() && kind == above);
                let least = touches + fewest(kind, &rest, below);
                (least, touches, Reverse(alike))
            })
            .unwrap_or_default();
        let index = waiting.remove(next);
        above = kinds[index];
        order.push(index);
    }
    order
}

// The fewest times that two of one kind touch in the best order of `rest`
// between these two. Each strip of another kind parts two of a kind, so only a
// kind with more strips than that touches itself.
fn fewest(above: Option<Kind>, rest: &[Option<Kind>], below: Option<Kind>) -> usize {
    let ends = [above, below];
    rest.iter()
        .chain(&ends)
        .filter(|kind| kind.is_some())
        .map(|kind| {
            let alike = rest.iter().filter(|other| *other == kind).count();
            let around = ends.iter().filter(|other| *other == kind).count();
            (alike + around).saturating_sub(rest.len() - alike + 1)
        })
        .max()
        .unwrap_or_default()
}

#[cfg(test)]
mod tests;
