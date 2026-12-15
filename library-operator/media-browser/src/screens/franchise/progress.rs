// How far the room and each person in it reached in one franchise: the
// bar under every held member, the row each thread stands on, and the
// row the page opens on. The thread rule is the one every container
// uses, so the row the room stands on here is the row the home page's
// continue-watching card names.

use std::collections::HashMap;

use super::{Franchise, leaves};
use crate::audience::Viewer;
use crate::catalog::franchise::Entry;
use crate::catalog::progress::thread;
use crate::catalog::{Resume, Source};
use crate::screens::home::resume::containers::{Episodes, Leaf, Work, on_leaves};
use crate::screens::reached::{Reached, Reaches};

// The kind word a held series carries.
const SERIES: &str = "series";

/// What the read hangs on the page: one bar share per row, the row the
/// room's thread stands on with everyone present, and one
/// circle per person whose own thread stands on another row.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Marks {
    /// The share of each row's member the room reached, in the wall's
    /// own order, and none for a row no play of theirs names.
    pub bars: Vec<Option<f32>>,
    /// The people of the room with a counted play of each row's film or
    /// series, which draw along the foot of its poster, in the wall's own
    /// order. A gap draws none, and nor does any row of a room of one.
    pub faces: Vec<Vec<Viewer>>,
    /// The row the room's thread stands on, and none where no thread of
    /// theirs stands, or the room finished the story.
    pub room: Option<usize>,
    /// Everyone in the room, who draw as the stack on
    /// that row, and none where the room has no row.
    pub viewers: Vec<Viewer>,
    /// One person and the row their own thread stands on, for
    /// every person whose own thread stands on a row other than the
    /// room's.
    pub solo: Vec<(Viewer, usize)>,
}

impl Marks {
    /// The bar one row draws, and none for a row the read did not reach.
    pub fn bar(&self, row: usize) -> Option<f32> {
        self.bars.get(row).copied().flatten()
    }

    /// The faces one row draws, and none for a row the read did not reach.
    pub fn faces(&self, row: usize) -> &[Viewer] {
        self.faces.get(row).map(Vec::as_slice).unwrap_or_default()
    }

    /// Whether any marker stands. The circles take their column only
    /// where one does.
    pub fn marked(&self) -> bool {
        self.room.is_some() || !self.solo.is_empty()
    }
}

/// Read how far these people reached in every held member of the order,
/// and hang the bars and the markers on the page. On the first read after
/// an open, focus lands on the room's row. The browser calls it at every
/// open and at every re-read, because only the browser holds the
/// audience.
pub fn read(page: &mut Franchise, source: &mut dyn Source, people: &[String], viewers: &[Viewer]) {
    let mut episodes = Episodes::default();
    let leaves = leaves::of(source, &mut episodes, &page.entries);
    let rows = rows(&page.entries, &leaves);
    let played = plays(source, &page.entries, people);
    let room = stands(&leaves, &rows, &played);
    let reach = Reaches::read(source, people);
    let posters = posters(&reach, &page.entries, people, viewers);
    let bars = posters.iter().map(|poster| poster.share).collect();
    let solo = solo(source, &page.entries, people, viewers, &leaves, &rows, room);
    page.marks = Marks {
        bars,
        faces: posters.into_iter().map(|poster| poster.faces).collect(),
        viewers: match room {
            Some(_) => viewers.to_vec(),
            None => Vec::new(),
        },
        room,
        solo,
    };
    if !page.placed {
        if let Some(row) = room {
            page.focus = row;
        }
        page.placed = true;
    }
}

// The row every leaf stands on, which is the row of the member at the
// leaf's own story position.
fn rows(entries: &[Entry], leaves: &[Leaf]) -> Vec<Option<usize>> {
    leaves
        .iter()
        .map(|leaf| {
            entries
                .iter()
                .position(|entry| entry.position == leaf.member)
        })
        .collect()
}

// The row one audience's thread stands on, and nothing where the walk
// over the whole order offers nothing.
fn stands(
    leaves: &[Leaf],
    rows: &[Option<usize>],
    played: &HashMap<Work, Vec<Resume>>,
) -> Option<usize> {
    let offer = thread::walk(leaves.len(), &on_leaves(leaves, played))?;
    rows.get(offer.leaf).copied().flatten()
}

// The circle of every person whose own thread stands on a row other than
// the room's. A room of one person draws none, because that person's own
// walk is the room's walk.
fn solo(
    source: &mut dyn Source,
    entries: &[Entry],
    people: &[String],
    viewers: &[Viewer],
    leaves: &[Leaf],
    rows: &[Option<usize>],
    room: Option<usize>,
) -> Vec<(Viewer, usize)> {
    if people.len() < 2 {
        return Vec::new();
    }
    people
        .iter()
        .zip(viewers)
        .filter_map(|(person, viewer)| {
            let alone = plays(source, entries, std::slice::from_ref(person));
            let row = stands(leaves, rows, &alone)?;
            (Some(row) != room).then(|| (viewer.clone(), row))
        })
        .collect()
}

// Every play of this audience on every work the order holds, keyed by
// the work, which is the shape the walk reads them in. A series two
// members hold is read once. The catalog answers only the plays every
// named person is on and marks the ones that name exactly these people,
// so each audience needs a read of its own.
fn plays(
    source: &mut dyn Source,
    entries: &[Entry],
    people: &[String],
) -> HashMap<Work, Vec<Resume>> {
    let mut played: HashMap<Work, Vec<Resume>> = HashMap::new();
    for held in entries.iter().filter_map(|entry| entry.held.as_ref()) {
        let work = (held.library.clone(), held.id.clone());
        played
            .entry(work)
            .or_insert_with(|| source.plays_of(&held.library, &held.id, people));
    }
    played
}

// How far the room got in the title of every row: a film as its poster
// draws it, the run of the series a series member covers, and nothing for
// a gap. A member's run is the episodes the entry covers, specials
// included, because a franchise can name a special as a member of its
// own. So a member's bar and faces are not those of the series' poster,
// which counts every season but the specials.
fn posters(
    reach: &Reaches,
    entries: &[Entry],
    people: &[String],
    viewers: &[Viewer],
) -> Vec<Reached> {
    entries
        .iter()
        .map(|entry| match entry.held.as_ref() {
            Some(held) if held.kind == SERIES => {
                let work = (held.library.clone(), held.id.clone());
                let covers = |(season, episode)| entry.covers(season, episode);
                Reached::run(reach.series.get(&work), covers, people, viewers)
            }
            Some(held) => reach.at(&held.kind, &held.library, &held.id, people, viewers),
            None => Reached::default(),
        })
        .collect()
}

#[cfg(test)]
mod tests;
