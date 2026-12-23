// The invented genres and the invented pool of the sample catalog, so
// a run with no catalog opens a home page with drawn strips.

use super::{
    ARRIVALS_FROM, Catalog, DAY, FEATURES, IMPORT_STEP_DAYS, IN_SETS, MOVIES, PER_SET, SERIALS,
    SERIALS_LIBRARY, movie, movie_arrival, people, rate, ratings, serial_slot, sorted, trailing,
};
use crate::catalog::draw::Date;
use crate::catalog::pool::{Candidate, listed};
use crate::catalog::reception::{Scored, Scores, Side, liked_more};
use crate::catalog::{GenreEntry, GenreSort, Order, Query, Slot, TILE_CANDIDATES, unrepeated};

// The invented genres. Every movie carries one or two of them by its
// number, so every genre has titles that lead with it and titles that
// trail with it.
const GENRES: [&str; 5] = ["Drama", "Mystery", "Western", "Comedy", "Thriller"];

/// The genres of one invented movie in the local catalog's order: the lead by
/// the number, and a second where it differs from the lead.
pub fn movie_genres(number: i64) -> Vec<String> {
    let lead = GENRES[(number % 5) as usize];
    let second = GENRES[((number / 5) % 5) as usize];
    let mut genres = vec![lead.to_string()];
    if second != lead {
        genres.push(second.to_string());
    }
    genres
}

/// Every invented serial carries the same two genres, as its page
/// says.
pub fn serial_genres() -> Vec<String> {
    vec!["Drama".into(), "Mystery".into()]
}

// The invented arrival of one serial: its import day.
fn serial_arrival(number: i64) -> i64 {
    ARRIVALS_FROM + number * IMPORT_STEP_DAYS * DAY
}

/// The genre query as the sample answers it: every movie and serial
/// that carries the genre, in the order the sort names, then by library
/// and id, which is the local catalog's own order.
// `Leads` keeps the rank-first order. The plain sorts drop the rank
// and read the way the library wall's do.
pub fn titles(name: &str, order: Order, sort: GenreSort) -> Vec<Slot> {
    let mut found: Vec<(usize, i64, Slot)> = Vec::new();
    for number in 1..=MOVIES {
        if let Some(rank) = movie_genres(number).iter().position(|genre| genre == name) {
            found.push((
                rank,
                movie_arrival(number),
                Slot::of(FEATURES, "movies", movie(number)),
            ));
        }
    }
    for number in 1..=SERIALS {
        if let Some(rank) = serial_genres().iter().position(|genre| genre == name) {
            found.push((
                rank,
                serial_arrival(number),
                serial_slot(SERIALS_LIBRARY, number),
            ));
        }
    }
    if sort.rates() {
        found.iter_mut().for_each(|(_, _, slot)| rate(slot));
    }
    found.sort_by(|(rank, added, slot), (other_rank, other_added, other)| {
        match sort {
            GenreSort::Leads => rank.cmp(other_rank).then_with(|| match order {
                Order::Released => other.released.cmp(&slot.released),
                Order::Added => other_added.cmp(added),
            }),
            GenreSort::By(plain) => sorted(plain, slot, other),
        }
        .then_with(|| slot.library.cmp(&other.library))
        .then_with(|| slot.id.cmp(&other.id))
    });
    found.into_iter().map(|(_, _, slot)| slot).collect()
}

/// Every invented genre as the genres strip draws it, in name order: the
/// count of the titles that carry it, and the posters of its candidates,
/// which the genre read already orders the way the local catalog orders them.
pub fn genres() -> Vec<GenreEntry> {
    let mut names = GENRES;
    names.sort_unstable();
    let mut entries: Vec<GenreEntry> = names
        .into_iter()
        .map(|name| {
            let slots = titles(name, Order::Released, GenreSort::Leads);
            GenreEntry {
                name: name.to_string(),
                titles: slots.len() as u64,
                art: slots
                    .iter()
                    .filter(|slot| !slot.art.is_empty())
                    .take(TILE_CANDIDATES)
                    .map(|slot| (slot.library.clone(), slot.art.clone()))
                    .collect(),
            }
        })
        .collect();
    unrepeated(&mut entries);
    entries
}

/// The invented pool: every genre weighed as the catalog weighs it, the
/// one invented person over the works floor, every invented set with its
/// members, and the lists of the day.
pub fn pool(today: Date) -> Vec<Candidate> {
    let mut pool: Vec<Candidate> = GENRES
        .iter()
        .map(|name| {
            let mut weight = 0;
            for number in 1..=MOVIES {
                weight += weight_of(&movie_genres(number), name);
            }
            weight += SERIALS as u64 * weight_of(&serial_genres(), name);
            Candidate {
                query: Query::Genre {
                    name: name.to_string(),
                    order: Order::Released,
                    sort: GenreSort::default(),
                },
                name: name.to_string(),
                weight,
            }
        })
        .collect();
    pool.push(Candidate {
        query: Query::Person {
            library: FEATURES.into(),
            path: people::PROLIFIC.to_string(),
        },
        name: people::PROLIFIC_NAME.into(),
        weight: people::works(FEATURES, people::PROLIFIC).len() as u64,
    });
    for set in 1..=IN_SETS / PER_SET {
        pool.push(Candidate {
            query: Query::Set {
                library: FEATURES.into(),
                id: format!("set:sample:{set:02}"),
            },
            name: format!("The Specimen Cycle {set:02}"),
            weight: PER_SET as u64,
        });
    }
    pool.extend(listed(&mut Catalog, today));
    pool
}

/// Every invented film in the order its number gives, which the
/// anniversaries are read from.
pub fn films() -> Vec<Slot> {
    (1..=MOVIES)
        .map(|number| Slot::of(FEATURES, "movies", movie(number)))
        .collect()
}

/// The invented films this side liked more, by the scores each film's page
/// draws.
pub fn disputed(side: Side) -> Vec<Slot> {
    let films: Vec<Scored> = (1..=MOVIES)
        .filter_map(|number| {
            Some(Scored {
                library: FEATURES.into(),
                id: movie(number).id,
                scores: scores(number)?,
            })
        })
        .collect();
    liked_more(&films, side)
        .into_iter()
        .map(|film| Slot {
            scores: Some(film.scores),
            ..Slot::of(&film.library, "movies", movie(trailing(&film.id)))
        })
        .collect()
}

// One invented film's scores out of 100, or nothing where it lacks one.
fn scores(number: i64) -> Option<Scores> {
    let ratings = ratings(number);
    let of = |site: &str| {
        ratings
            .iter()
            .find(|(name, _)| name == site)
            .map(|(_, score)| *score)
    };
    Some(Scores {
        imdb: (of("imdb")? * 10.0).round() as i64,
        metacritic: of("metacritic")? as i64,
        tomatometer: of("tomatometerallcritics")? as i64,
    })
}

// What one title adds to a genre's weight: two where it leads with the
// genre, one where it trails with it, none otherwise.
fn weight_of(genres: &[String], name: &str) -> u64 {
    match genres.iter().position(|genre| genre == name) {
        Some(0) => 2,
        Some(_) => 1,
        None => 0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::pool::Kind;
    use crate::catalog::recency::WORKS_FLOOR;
    use crate::catalog::{Sort, Source};

    // A day no invented person was born on.
    const TODAY: Date = Date {
        year: 2026,
        month: 9,
        day: 3,
    };

    // The invented films hold only the year of their release, so none
    // reaches an anniversary, and their scores disagree both ways.
    #[test]
    fn the_pool_holds_both_disputes_and_no_anniversaries() {
        let lists: Vec<Query> = Catalog
            .pool(TODAY)
            .into_iter()
            .filter(|candidate| candidate.kind() == Kind::List)
            .map(|candidate| candidate.query)
            .collect();
        assert_eq!(
            lists,
            [Side::Viewers, Side::Critics].map(|side| Query::Disputed { side })
        );
        let slots = Catalog.wall(&lists[0]).slots;
        assert!(slots.iter().all(|slot| {
            let scores = slot.scores.expect("a disputed film carries its scores");
            scores.gap(Side::Viewers).is_some()
        }));
        assert!(
            Catalog
                .wall(&Query::Anniversaries { today: TODAY })
                .slots
                .is_empty()
        );
    }

    #[test]
    fn a_movies_genres_lead_by_its_number_and_never_repeat() {
        assert_eq!(movie_genres(1), ["Mystery", "Drama"]);
        assert_eq!(movie_genres(5), ["Drama", "Mystery"]);
        assert_eq!(movie_genres(6), ["Mystery"]);
        assert_eq!(movie_genres(12), ["Western"]);
    }

    #[test]
    fn a_genre_wall_leads_with_the_titles_whose_first_genre_it_is() {
        let mut catalog = Catalog;
        let answer = catalog.wall(&Query::Genre {
            name: "Western".into(),
            order: Order::Released,
            sort: GenreSort::Leads,
        });
        assert_eq!(answer.name, "Western");
        assert!(!answer.slots.is_empty());
        let ranks: Vec<usize> = answer
            .slots
            .iter()
            .map(|slot| {
                movie_genres(crate::sample::trailing(&slot.id))
                    .iter()
                    .position(|genre| genre == "Western")
                    .expect("every slot carries the genre")
            })
            .collect();
        assert!(ranks.windows(2).all(|pair| pair[0] <= pair[1]));
        assert_eq!(ranks[0], 0);
        assert_eq!(*ranks.last().unwrap(), 1);
        assert!(answer.slots.iter().all(|slot| slot.kind == "movies"));
    }

    #[test]
    fn drama_reads_the_serials_beside_the_movies_and_by_arrival_on_request() {
        let released = titles("Drama", Order::Released, GenreSort::Leads);
        assert!(released.iter().any(|slot| slot.kind == "series"));
        let leading: Vec<&Slot> = released
            .iter()
            .take_while(|slot| {
                slot.kind == "series"
                    || movie_genres(crate::sample::trailing(&slot.id))[0] == "Drama"
            })
            .collect();
        assert!(
            leading
                .windows(2)
                .all(|pair| pair[0].released >= pair[1].released)
        );
        let added = titles("Drama", Order::Added, GenreSort::Leads);
        assert_eq!(added.len(), released.len());
        assert_ne!(added[0].id, released[0].id);
        assert!(titles("Musical", Order::Released, GenreSort::Leads).is_empty());
    }

    #[test]
    fn a_genre_wall_answers_its_leading_title_and_release_orders() {
        let ids = |sort| -> Vec<String> {
            titles("Western", Order::Released, sort)
                .into_iter()
                .map(|slot| slot.id)
                .collect()
        };
        let leads = ids(GenreSort::Leads);
        let newest = ids(GenreSort::By(Sort::Newest));
        let oldest = ids(GenreSort::By(Sort::Oldest));
        let titled = ids(GenreSort::By(Sort::Title));
        assert_eq!(leads.len(), newest.len());
        assert_ne!(leads, newest);

        let released = |id: &str| movie(crate::sample::trailing(id)).released;
        assert!(
            newest
                .windows(2)
                .all(|pair| released(&pair[0]) >= released(&pair[1]))
        );
        assert!(
            oldest
                .windows(2)
                .all(|pair| released(&pair[0]) <= released(&pair[1]))
        );
        let titles = |id: &str| movie(crate::sample::trailing(id)).title.to_lowercase();
        assert!(
            titled
                .windows(2)
                .all(|pair| titles(&pair[0]) <= titles(&pair[1]))
        );
    }

    #[test]
    fn the_pool_holds_every_genre_the_prolific_writer_and_every_set() {
        let pool = Catalog.pool(TODAY);
        let genres: Vec<&str> = pool
            .iter()
            .filter(|candidate| candidate.kind() == Kind::Genre)
            .map(|candidate| candidate.name.as_str())
            .collect();
        assert_eq!(genres, GENRES);
        assert!(pool.iter().all(|candidate| candidate.weight > 0));

        let people: Vec<&Candidate> = pool
            .iter()
            .filter(|candidate| candidate.kind() == Kind::Person)
            .collect();
        assert_eq!(people.len(), 1);
        assert_eq!(people[0].name, people::PROLIFIC_NAME);
        assert!(people[0].weight > WORKS_FLOOR);
        assert_eq!(
            Catalog.wall(&people[0].query).slots.len() as u64,
            people[0].weight
        );

        let sets: Vec<&Candidate> = pool
            .iter()
            .filter(|candidate| candidate.kind() == Kind::Set)
            .collect();
        assert_eq!(sets.len() as i64, IN_SETS / PER_SET);
        assert_eq!(sets[0].name, "The Specimen Cycle 01");
        assert_eq!(Catalog.wall(&sets[0].query).name, sets[0].name);
    }

    #[test]
    fn every_invented_genre_carries_its_count_and_a_mosaic_of_its_own_posters() {
        let entries = Catalog.genres();
        let names: Vec<&str> = entries.iter().map(|entry| entry.name.as_str()).collect();
        let mut sorted = GENRES;
        sorted.sort_unstable();
        assert_eq!(names, sorted);
        assert!(
            entries
                .iter()
                .all(|entry| entry.art.len() == crate::catalog::TILES)
        );
        assert!(
            entries
                .iter()
                .flat_map(|entry| &entry.art)
                .all(
                    |(library, art)| (library == FEATURES || library == SERIALS_LIBRARY)
                        && !art.is_empty()
                )
        );
        let western = entries
            .iter()
            .find(|entry| entry.name == "Western")
            .expect("the sample invents Western");
        assert_eq!(
            western.titles,
            titles("Western", Order::Released, GenreSort::Leads).len() as u64
        );
        assert!(western.art.iter().all(|(library, _)| library == FEATURES));
    }

    #[test]
    fn a_genres_weight_counts_a_leading_title_twice() {
        let western = Catalog
            .pool(TODAY)
            .into_iter()
            .find(|candidate| candidate.name == "Western")
            .expect("the pool holds Western");
        let leading = (1..=MOVIES)
            .filter(|number| movie_genres(*number)[0] == "Western")
            .count() as u64;
        let carrying = titles("Western", Order::Released, GenreSort::Leads).len() as u64;
        assert_eq!(western.weight, carrying + leading);
    }
}
