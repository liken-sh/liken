// What the people at the screen have seen of each of a person's credits.
// A person has seen a film when the finished rule counts one of their
// plays as finished, which the reach of plan 86 gives as a share of 1. A
// person has seen a series when they finished every episode the library
// holds, specials aside, by the series rule of plan 107. The dots, the
// bars, the facts line, and the label all count by these rules, so they
// agree.

use super::credit::{Credit, Seen};
use crate::audience::Viewer;
use crate::catalog::{Reach, SeriesReach, Source};
use crate::screens::reached::Reaches;

// The kind word a series' slot carries.
const SERIES: &str = "series";

/// Read what these people have seen of every credit, and hang the bar
/// and the faces under each poster, the way every poster of a film or a
/// series draws them. With nobody at the screen no credit is seen.
pub fn read(
    credits: &mut [Credit],
    source: &mut dyn Source,
    people: &[String],
    viewers: &[Viewer],
) {
    let reach = Reaches::read(source, people);
    for credit in credits.iter_mut() {
        let work = credit.work();
        credit.item.reached = reach.of(&credit.item, people, viewers);
        let seen = match credit.item.kind == SERIES {
            true => finished_series(reach.series.get(&work), people),
            false => finished_film(reach.films.get(&work), people),
        };
        credit.seen = Seen::of(seen, people.len());
    }
}

// How many of these people finished the film.
fn finished_film(reach: Option<&Reach>, people: &[String]) -> usize {
    let Some(reach) = reach else {
        return 0;
    };
    reach
        .people
        .iter()
        .filter(|(name, share)| people.contains(name) && *share >= 1.0)
        .count()
}

// How many of these people finished the series.
fn finished_series(reach: Option<&SeriesReach>, people: &[String]) -> usize {
    let Some(reach) = reach else {
        return 0;
    };
    people
        .iter()
        .filter(|person| reach.finished(person))
        .count()
}

/// How many credits everyone at the screen has seen.
pub fn everyone(credits: &[Credit]) -> usize {
    credits
        .iter()
        .filter(|credit| credit.seen == Seen::Everyone)
        .count()
}
