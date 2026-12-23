// Where focus goes when a page the reader answered takes the place of the
// one on the screen. Both pages can be of different days, because a page can
// stay open past midnight, so a row is the same row whatever day it is of.

use super::{Block, Row, Strip};
use crate::screens::Item;

impl Strip {
    /// Take the focus that this row had on the page before: the same title
    /// where the row still has it, the slot that ends the row where focus was
    /// on that, and the same place in the row otherwise. `here` is whether
    /// the row has the page's focus. A row that has not, and is at its first
    /// card, stays at its first card: nobody chose the title there.
    pub(super) fn refocus(&mut self, held: &Self, here: bool) {
        if !here && held.focus == 0 {
            return;
        }
        let place = match held.items.get(held.focus) {
            Some(item) => self.holds(item),
            None => self.last.is_some().then_some(self.items.len()),
        };
        self.focus = place
            .unwrap_or(held.focus)
            .min(self.count().saturating_sub(1));
    }

    // Where the row has this title. A recency row folds a show to one card,
    // which has the id of its newest episode, so there the show is the title.
    fn holds(&self, held: &Item) -> Option<usize> {
        let show = |item: &Item| match &item.episode {
            Some(place) if self.row.recency() => Some(place.series.clone()),
            _ => None,
        };
        let shown = show(held);
        self.items.iter().position(|item| {
            item.library == held.library
                && ((&item.kind, &item.id) == (&held.kind, &held.id)
                    || (shown.is_some() && show(item) == shown))
        })
    }
}

/// The block that takes focus from the one at `from` in the rows the page
/// had: the same row where it is still there and holds anything, and the
/// nearest row that is and does where it is not, the one below before the one
/// above. Nothing where no such row stayed.
pub(super) fn landing(rows: &[Row], from: usize, blocks: &[Block]) -> Option<usize> {
    let stands = |row: &Row| {
        blocks
            .iter()
            .position(|block| !block.is_empty() && block.row().same(row))
    };
    if let Some(index) = rows.get(from).and_then(stands) {
        return Some(index);
    }
    (1..rows.len())
        .flat_map(|away| [from.checked_add(away), from.checked_sub(away)])
        .flatten()
        .find_map(|index| rows.get(index).and_then(stands))
}

#[cfg(test)]
mod tests {
    use super::super::*;
    use crate::catalog::theme::Theme as Topic;
    use crate::catalog::{Fold, GenreSort, InSeries, Order, Query, Room, SeasonSort, Slot};
    use crate::screens::Item;

    const TODAY: Date = Date {
        year: 2026,
        month: 12,
        day: 26,
    };
    const TOMORROW: Date = Date { day: 27, ..TODAY };

    fn released(today: Date) -> Query {
        Query::Released {
            fold: Fold::Shows {
                today: today.seconds(),
            },
        }
    }

    fn added(today: Date) -> Query {
        Query::Added {
            fold: Fold::Shows {
                today: today.seconds(),
            },
        }
    }

    fn christmas() -> Topic {
        Topic {
            slug: "christmas".into(),
            name: "Christmas".into(),
        }
    }

    fn season(today: Date) -> Query {
        Query::Season {
            theme: christmas(),
            sort: SeasonSort::Picked(today),
        }
    }

    fn episodes(today: Date) -> Query {
        Query::SeasonEpisodes {
            theme: christmas(),
            picked: Some(today),
        }
    }

    fn in_memoriam(today: Date) -> Query {
        Query::InMemoriam { today }
    }

    fn anniversaries(today: Date) -> Query {
        Query::Anniversaries { today }
    }

    fn genre(name: &str) -> Query {
        Query::Genre {
            name: name.into(),
            order: Order::Released,
            sort: GenreSort::default(),
        }
    }

    fn film(id: &str) -> Slot {
        Slot {
            library: "screening/features".into(),
            kind: "movies".into(),
            id: id.into(),
            ..Slot::default()
        }
    }

    fn episode(id: &str, series: &str) -> Slot {
        Slot {
            library: "screening/serials".into(),
            kind: "episodes".into(),
            id: id.into(),
            episode: Some(InSeries {
                series: series.into(),
                ..InSeries::default()
            }),
            ..Slot::default()
        }
    }

    fn strip(query: Query, slots: Vec<Slot>) -> Block {
        let items = slots
            .into_iter()
            .map(|slot| Item::of(&query, slot))
            .collect();
        Block::Strip(Strip {
            items,
            ..Strip::new(Row::Query(query))
        })
    }

    fn films(query: Query, ids: &[&str]) -> Block {
        strip(query, ids.iter().map(|id| film(id)).collect())
    }

    fn page(blocks: Vec<Block>) -> Page {
        Page {
            date: TODAY,
            room: Room::default(),
            viewers: Vec::new(),
            blocks,
        }
    }

    // A home page of these blocks, with focus on this block and this card.
    fn home(blocks: Vec<Block>, focus: (usize, usize)) -> Home {
        let mut home = Home::open(&mut crate::sample::Catalog, &[], &[]);
        home.apply(page(blocks));
        home.focus = focus.0;
        let Block::Strip(strip) = &mut home.blocks[focus.0] else {
            panic!("the banner holds no card");
        };
        strip.focus = focus.1;
        home
    }

    // The block and the card that hold focus, by the card's id.
    fn at(home: &Home) -> (usize, &str) {
        let strip = home.blocks[home.focus].strip().expect("a strip has focus");
        let id = strip.focused().map(|item| item.id.as_str());
        (home.focus, id.unwrap_or("see all"))
    }

    fn see_all(block: Block) -> Block {
        let Block::Strip(strip) = block else {
            return block;
        };
        Block::Strip(Strip {
            last: Some(Last {
                words: "See all".into(),
                library: String::new(),
                art: String::new(),
            }),
            ..strip
        })
    }

    #[test]
    fn focus_follows_the_title_and_falls_back_to_its_place() {
        let cases = [
            (vec!["new", "a", "b", "c"], "b"),
            (vec!["b", "a"], "b"),
            (vec!["a", "new", "c"], "new"),
            (vec!["new"], "new"),
        ];
        for (ids, want) in cases {
            let mut home = home(vec![films(genre("Western"), &["a", "b", "c"])], (0, 1));
            home.apply(page(vec![films(genre("Western"), &ids)]));
            assert_eq!(at(&home), (0, want), "{ids:?}");
        }
    }

    // Nobody moved in the row above, so it starts at its first card however
    // its titles change.
    #[test]
    fn a_row_nobody_moved_in_starts_at_its_first_card() {
        let day = |arrivals: &[&str]| {
            vec![
                films(added(TODAY), arrivals),
                films(genre("Western"), &["w", "x"]),
            ]
        };
        let mut home = home(day(&["a", "b"]), (1, 1));
        home.apply(page(day(&["new", "a", "b"])));
        assert_eq!(at(&home), (1, "x"));
        assert_eq!(home.blocks[0].strip().expect("a strip").focus, 0);
    }

    #[test]
    fn focus_on_see_all_stays_on_it() {
        let mut home = home(vec![see_all(films(genre("Western"), &["a", "b"]))], (0, 2));
        home.apply(page(vec![see_all(films(
            genre("Western"),
            &["a", "b", "c"],
        ))]));
        assert_eq!(at(&home), (0, "see all"));
    }

    // A show is one card however many episodes it has, and the card has the
    // id of the newest. A new episode is a new id on the same card.
    #[test]
    fn focus_follows_a_folded_show_to_its_newest_episode() {
        let before = vec![film("a"), episode("e1", "show"), film("b")];
        let after = vec![episode("e2", "show"), film("a"), film("b")];
        let mut home = home(vec![strip(released(TODAY), before)], (0, 1));
        home.apply(page(vec![strip(released(TODAY), after)]));
        assert_eq!(at(&home), (0, "e2"));
    }

    // A season's episodes are not folded, so another episode of the series
    // is another card.
    #[test]
    fn focus_on_an_episode_that_went_keeps_its_place_and_not_its_series() {
        let before = vec![
            episode("e1", "show"),
            episode("e2", "show"),
            episode("e3", "other"),
        ];
        let after = vec![
            episode("e1", "show"),
            episode("e4", "other"),
            episode("e3", "other"),
        ];
        let mut home = home(vec![strip(episodes(TODAY), before)], (0, 1));
        home.apply(page(vec![strip(episodes(TODAY), after)]));
        assert_eq!(at(&home), (0, "e4"));
    }

    #[test]
    fn a_new_day_keeps_focus_on_the_strip_and_the_title() {
        for query in [
            in_memoriam,
            season,
            episodes,
            released,
            added,
            anniversaries,
        ] {
            let day = |today| {
                vec![
                    films(genre("Western"), &["w"]),
                    films(query(today), &["a", "b", "c"]),
                ]
            };
            let mut home = home(day(TODAY), (1, 2));
            home.apply(page(day(TOMORROW)));
            assert_eq!(at(&home), (1, "c"), "{:?}", query(TODAY));
        }
    }

    // Boxing Day turns to the 27th on an open page: the season is over, and
    // the day draws other strips.
    #[test]
    fn focus_leaves_a_strip_that_went_for_the_nearest_that_remains() {
        let before = || {
            vec![
                films(season(TODAY), &["s"]),
                films(episodes(TODAY), &["e"]),
                films(released(TODAY), &["r"]),
                films(added(TODAY), &["d"]),
                films(genre("Western"), &["w"]),
                films(genre("Drama"), &["m"]),
                films(anniversaries(TODAY), &["y"]),
            ]
        };
        let after = || {
            vec![
                films(released(TOMORROW), &["r"]),
                films(added(TOMORROW), &["d"]),
                films(genre("Silent"), &["l"]),
                films(anniversaries(TOMORROW), &["y"]),
            ]
        };
        let cases = [
            ("the season", 0, (0, "r")),
            ("its episodes", 1, (0, "r")),
            ("a strip under the arrivals", 4, (1, "d")),
            ("a strip over the anniversaries", 5, (3, "y")),
        ];
        for (name, focus, want) in cases {
            let mut home = home(before(), (focus, 0));
            home.apply(page(after()));
            assert_eq!(at(&home), want, "{name}");
        }
    }

    #[test]
    fn between_two_that_remain_focus_takes_the_one_below() {
        let day = |drawn: Option<Block>| {
            let mut blocks = vec![films(added(TODAY), &["d"])];
            blocks.extend(drawn);
            blocks.push(films(genre("Drama"), &["m"]));
            blocks
        };
        let mut home = home(day(Some(films(genre("Western"), &["w"]))), (1, 0));
        home.apply(page(day(None)));
        assert_eq!(at(&home), (1, "m"));
    }

    // Somebody has died, so the page has one more strip for a person, and the
    // one that has focus moves behind the arrivals.
    #[test]
    fn focus_follows_a_strip_to_another_place_on_the_page() {
        let own = |name: &str| Query::Remembered {
            library: "screening/features".into(),
            path: format!(".contributors/{name}"),
        };
        let before = vec![
            films(own("Ada Example"), &["a", "b", "c", "d"]),
            films(released(TODAY), &["r"]),
            films(added(TODAY), &["n"]),
        ];
        let after = vec![
            films(own("Bo Sample"), &["e", "f", "g", "h"]),
            films(released(TODAY), &["r"]),
            films(own("Ada Example"), &["a", "b", "c", "d"]),
            films(added(TODAY), &["n"]),
        ];
        let mut home = home(before, (0, 2));
        home.apply(page(after));
        assert_eq!(at(&home), (2, "c"));
    }

    // A strip that holds nothing goes behind the others of the day, and focus
    // does not go down there with it.
    #[test]
    fn focus_leaves_a_strip_that_emptied_for_the_nearest_one() {
        let mut home = home(
            vec![
                films(genre("Western"), &["w"]),
                films(genre("Drama"), &["m"]),
                films(anniversaries(TODAY), &["y"]),
                films(genre("Silent"), &["l"]),
            ],
            (1, 0),
        );
        home.apply(page(vec![
            films(genre("Western"), &["w"]),
            films(anniversaries(TODAY), &["y"]),
            films(genre("Silent"), &["l"]),
            films(genre("Drama"), &[]),
        ]));
        assert_eq!(at(&home), (1, "y"));
    }

    // A strip that stays and holds nothing is no place for focus either.
    #[test]
    fn focus_never_goes_to_an_empty_strip() {
        let mut home = home(
            vec![
                films(released(TODAY), &["r"]),
                films(genre("Western"), &["w"]),
                films(genre("Drama"), &["m"]),
            ],
            (1, 0),
        );
        home.apply(page(vec![
            films(released(TOMORROW), &["r"]),
            films(genre("Drama"), &[]),
        ]));
        assert_eq!(at(&home), (0, "r"));
    }
}
