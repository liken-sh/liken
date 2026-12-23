// How far the people watching got in each film and each series a screen
// draws a poster of. Every poster of a film or a series draws it the same
// way, on a wall, in a strip, and on a franchise page, so the people
// choosing a title see who has seen it wherever they are. The bar under the
// poster is how far all of them got, and while more than one person
// watches, a face for each person with a counted play of the title draws
// along the foot of the poster.

use std::collections::HashMap;

use crate::audience::Viewer;
use crate::catalog::{Reach, SeriesReach, SeriesReaches, Source, Work};
use crate::screens::Item;

// The kind words of the two kinds of slot that draw a reach. An episode, a
// folded show, a set, a franchise, and a person carry their own words and
// are left as they are.
const MOVIES: &str = "movies";
const SERIES: &str = "series";

/// How far the people watching got in one title, as its poster draws it.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Reached {
    /// The share of the title every person watching reached, and nothing
    /// where one of them has no play of it.
    pub share: Option<f32>,
    /// The people watching who have a play of the title, in the audience's
    /// order. Empty while one person or nobody watches, because then the
    /// bar says it all.
    pub faces: Vec<Viewer>,
}

impl Reached {
    /// The reach of one film for these people, from the store's answer.
    /// `viewers` are the same people as circles draw them, in the same
    /// order.
    pub fn film(reach: Option<&Reach>, people: &[String], viewers: &[Viewer]) -> Self {
        match reach {
            Some(reach) => Self::faced(reach.shared(people), &reach.names(), people, viewers),
            None => Self::default(),
        }
    }

    /// The reach of one series for these people, by the rule of
    /// [`SeriesReach::shared`].
    pub fn series(reach: Option<&SeriesReach>, people: &[String], viewers: &[Viewer]) -> Self {
        match reach {
            Some(reach) => Self::faced(reach.shared(people), &reach.names(), people, viewers),
            None => Self::default(),
        }
    }

    /// The reach of the run of one series that `covers` accepts, as a
    /// franchise member that names part of a series draws it: the share
    /// of that run, and a face for each person with a play inside it.
    pub fn run(
        reach: Option<&SeriesReach>,
        covers: impl Fn((i64, i64)) -> bool,
        people: &[String],
        viewers: &[Viewer],
    ) -> Self {
        match reach {
            Some(reach) => Self::faced(
                reach.share_over(people, &covers),
                &reach.names_over(&covers),
                people,
                viewers,
            ),
            None => Self::default(),
        }
    }

    // A share, and a face for each viewer the reach names.
    fn faced(share: Option<f32>, names: &[String], people: &[String], viewers: &[Viewer]) -> Self {
        Self {
            share,
            faces: match people.len() > 1 {
                true => viewers
                    .iter()
                    .filter(|viewer| names.contains(&viewer.name))
                    .cloned()
                    .collect(),
                false => Vec::new(),
            },
        }
    }
}

/// How far an audience got in every film and every series, as one screen
/// reads it once and fills each of its lists of slots from it.
#[derive(Debug, Clone, Default)]
pub struct Reaches {
    pub films: HashMap<Work, Reach>,
    pub series: SeriesReaches,
}

impl Reaches {
    /// Read both answers for these people.
    pub fn read(source: &mut dyn Source, people: &[String]) -> Self {
        Self {
            films: source.film_reach(people),
            series: source.series_reach(people),
        }
    }

    /// The reach one slot draws, and nothing for a slot that draws none.
    pub fn of(&self, item: &Item, people: &[String], viewers: &[Viewer]) -> Reached {
        self.at(&item.kind, &item.library, &item.id, people, viewers)
    }

    /// The reach of one title by its slot's kind word, library, and id.
    pub fn at(
        &self,
        kind: &str,
        library: &str,
        id: &str,
        people: &[String],
        viewers: &[Viewer],
    ) -> Reached {
        let work = (library.to_string(), id.to_string());
        match kind {
            MOVIES => Reached::film(self.films.get(&work), people, viewers),
            SERIES => Reached::series(self.series.get(&work), people, viewers),
            _ => Reached::default(),
        }
    }
}

/// Read how far these people got in every title among these slots, and
/// clear it on every slot no play of theirs names, so a re-read after the
/// audience changes takes the old bars and faces away. Slots of which none
/// draws a reach read nothing.
pub fn read(items: &mut [Item], source: &mut dyn Source, people: &[String], viewers: &[Viewer]) {
    if !items.iter().any(reaches) {
        return;
    }
    fill(items, &Reaches::read(source, people), people, viewers);
}

/// Hang this answer on the slots that draw a reach, for a screen that reads
/// the answer once and fills several lists of slots from it.
pub fn fill(items: &mut [Item], answer: &Reaches, people: &[String], viewers: &[Viewer]) {
    for item in items.iter_mut().filter(|item| reaches(item)) {
        item.reached = answer.of(item, people, viewers);
    }
}

/// Whether these slots draw the reach of this title.
pub fn draws(items: &[Item], library: &str, id: &str) -> bool {
    items
        .iter()
        .any(|item| reaches(item) && item.library == library && item.id == id)
}

/// Whether a slot draws a reach: a poster of a film or of a whole series.
/// A folded show carries the series' id under an episode's kind and draws
/// its own one-play bar. The frame of a line of dialogue is a moment of the
/// film and not the film, so it draws none.
pub fn reaches(item: &Item) -> bool {
    (item.kind == MOVIES || item.kind == SERIES) && item.episode.is_none() && item.said.is_none()
}
