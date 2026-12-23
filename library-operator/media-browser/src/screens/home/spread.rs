// The order of the strips that the day chose, down the page. No two of one
// kind are one above the other while a strip of another kind is left to go
// between them.

use std::cmp::Reverse;

use super::{Block, Row};
use crate::catalog::Query;
use crate::catalog::pool::Kind;

/// The strips the day chose, which stand between the recently added strip and
/// the libraries, in the order [`spread`] finds for the ones a person sees. A
/// strip that holds nothing draws nothing, so it goes behind them.
pub(super) fn arrange(mut blocks: Vec<Block>) -> Vec<Block> {
    let place = |found: fn(&Row) -> bool| blocks.iter().position(|block| found(&block.row()));
    let added = place(|row| matches!(row, Row::Query(Query::Added { .. })));
    let libraries = place(|row| *row == Row::Libraries);
    let (Some(added), Some(libraries)) = (added, libraries) else {
        return blocks;
    };
    let below = blocks.split_off(libraries);
    let chosen = blocks.split_off(added + 1);

    let seen = |block: &&Block| !block.is_empty();
    let kind = |block: &Block| block.row().kind();
    let kinds: Vec<Option<Kind>> = chosen.iter().filter(seen).map(kind).collect();
    let order = spread(
        blocks.iter().rev().find(seen).and_then(kind),
        &kinds,
        below.iter().find(seen).and_then(kind),
    );

    let (shown, empty): (Vec<Block>, Vec<Block>) =
        chosen.into_iter().partition(|block| !block.is_empty());
    let mut shown: Vec<Option<Block>> = shown.into_iter().map(Some).collect();
    blocks.extend(order.into_iter().filter_map(|index| shown[index].take()));
    blocks.extend(empty);
    blocks.extend(below);
    blocks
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
