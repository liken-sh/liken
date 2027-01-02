//! What a mark writes to an item. A mark is about one episode, and Jellyfin has a file of several
//! episodes as one item, with one position and one played state. The episodes share the file evenly,
//! as in the catalog.

use progress::mark::{Kind, Work};

use super::index::Span;
use super::item::ItemId;

/// One item, and the row of the mark that is about it.
#[derive(Clone, Debug)]
pub struct Target {
    pub item: ItemId,
    pub work: Work,
    /// The place of the episode in the item, from 1, and how many episodes the item has.
    part: i64,
    parts: i64,
    /// In seconds, and 0 where Jellyfin doesn't know it.
    run_time: i64,
}

impl Target {
    pub fn new(item: ItemId, work: Work, span: Span) -> Self {
        let (part, parts) = span.part_of(work.episode);
        Target {
            item,
            work,
            part,
            parts,
            run_time: span.run_time,
        }
    }

    pub fn is_last_part(&self) -> bool {
        self.part == self.parts
    }

    /// Whether this target decides over another one of the same item. The last watched episode
    /// does, so the item stands at the start of the one after it. Without a watched episode, it is
    /// the first cleared one.
    fn outranks(&self, other: &Target) -> bool {
        match (self.work.mark, other.work.mark) {
            (Kind::Watched, Kind::Watched) => self.part > other.part,
            (Kind::Cleared, Kind::Cleared) => self.part < other.part,
            (mark, _) => mark == Kind::Watched,
        }
    }

    /// Returns the position in the file and the played state, where none leaves it as it is.
    pub fn progress(&self) -> (i64, Option<bool>) {
        let is_watched = self.work.mark == Kind::Watched;
        if self.parts <= 1 {
            return (self.work.position, Some(is_watched));
        }
        let file = match self.run_time {
            0 => self.work.duration.saturating_mul(self.parts),
            run_time => run_time,
        };
        let end_of = |part: i64| part.saturating_mul(file) / self.parts;
        match is_watched {
            true if self.is_last_part() => (file, Some(true)),
            true => (end_of(self.part), None),
            false => (end_of(self.part - 1), Some(false)),
        }
    }
}

/// Adds a target. Each item has one.
pub fn add(targets: &mut Vec<Target>, target: Target) {
    match targets.iter_mut().find(|held| held.item == target.item) {
        Some(held) if target.outranks(held) => *held = target,
        Some(_) => {}
        None => targets.push(target),
    }
}
