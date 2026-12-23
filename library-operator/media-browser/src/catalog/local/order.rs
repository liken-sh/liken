// How each plain sort compares two titles in this process. A genre's titles
// and a studio's come off one item table for each library, so no one ORDER BY
// can answer them, and this answers what a library wall's ORDER BY does.

use std::cmp::Ordering;

use crate::catalog::{Slot, Sort};

/// Compare two titles by one sort, each as its sort key and its slot. Two
/// titles with one rating are in the order of their sort keys. Two titles
/// with one release are equal here, and the caller breaks that tie.
pub fn compared(sort: Sort, one: (&str, &Slot), other: (&str, &Slot)) -> Ordering {
    let (key, slot) = one;
    let (other_key, other_slot) = other;
    match sort {
        Sort::Newest => other_slot.released.cmp(&slot.released),
        Sort::Oldest => slot.released.cmp(&other_slot.released),
        Sort::Highest | Sort::Lowest => sort
            .scored(slot.score, other_slot.score)
            .then_with(|| key.cmp(other_key)),
        Sort::Title => key.cmp(other_key),
    }
}
