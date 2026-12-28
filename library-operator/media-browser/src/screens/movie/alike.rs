// The More like this strip of a movie's page: the films of the catalog
// that share a director or a lead actor with this one, for a film that
// has no set strip and no franchise strip to lead a person on from it.
//
// The order puts what the people at the screen can still watch first:
// the films nobody at the screen has finished, then the rest. Inside
// each run the film with the higher score comes first, and the higher
// IMDb rating breaks a tie. The strip holds at most `MOST` films: at
// 1920 px a strip shows about eight posters, so twelve scroll by about
// half a screen, and the films past them score lower or were seen.
//
// Each card leads with the people the film shares with the page's film,
// because nothing else on the page says why the film is there. The poster
// carries the title, and a card with no poster draws the title in its
// place.

use std::collections::HashMap;

use iced_winit::core::font::Weight;

use crate::catalog::{Alike, Reach, Work};
use crate::look::{self, Typeface};
use crate::screens::{Item, Spelling, fitted_strip};
use crate::views::wall::POSTER;
use crate::views::{strip, text};

/// The heading over the strip. It names no reason, because each film is
/// in the strip for its own, which its card names.
pub const HEADING: &str = "More like this";

/// The most films the strip draws.
pub const MOST: usize = 12;

/// The strip: every candidate the read answered, and the films it draws,
/// in the order above.
#[derive(Debug)]
pub struct Like {
    candidates: Vec<Alike>,
    /// The films the strip draws.
    pub members: Vec<Item>,
    // The weight the names on the cards draw in.
    weight: Weight,
}

impl Like {
    /// The strip of these candidates, in the order of an audience that
    /// has finished none of them, or nothing where the read answered
    /// none.
    pub fn of(candidates: Vec<Alike>) -> Option<Self> {
        if candidates.is_empty() {
            return None;
        }
        let mut like = Self {
            candidates,
            members: Vec::new(),
            weight: Weight::Normal,
        };
        like.order(&HashMap::new());
        Some(like)
    }

    /// Order the candidates again for how far the people at the screen
    /// got in each, and draw the first `MOST` of them.
    pub fn order(&mut self, reach: &HashMap<Work, Reach>) {
        let finished = |alike: &Alike| {
            reach
                .get(&(alike.slot.library.clone(), alike.slot.id.clone()))
                .is_some_and(|reach| reach.people.iter().any(|(_, share)| *share >= 1.0))
        };
        self.candidates.sort_by(|one, other| {
            finished(one)
                .cmp(&finished(other))
                .then_with(|| other.score.cmp(&one.score))
                .then_with(|| other.rating.total_cmp(&one.rating))
                .then_with(|| one.slot.id.cmp(&other.slot.id))
        });
        let weight = self.weight;
        let drawn = self.candidates.iter().take(MOST);
        self.members = drawn.map(|alike| card(alike, weight)).collect();
        fitted_strip(&mut self.members);
    }

    /// Name the people on each card again for the weight the names draw in,
    /// because a semibold line can hold one name fewer. The films and what they
    /// carry stay as they are.
    pub fn weigh(&mut self, weight: Weight) {
        if weight == self.weight {
            return;
        }
        self.weight = weight;
        for (item, alike) in self.members.iter_mut().zip(&self.candidates) {
            if !alike.shared.is_empty() {
                item.caption = shared(alike, weight);
            }
        }
        fitted_strip(&mut self.members);
    }
}

// One film as its card: the facts every card carries, under the names of
// the people it shares.
fn card(alike: &Alike, weight: Weight) -> Item {
    let mut item = Item::spelled(alike.slot.clone(), Spelling::Facts);
    if !alike.shared.is_empty() {
        item.caption = shared(alike, weight);
        item.tagline = false;
    }
    item
}

// The names of the people one film shares, in the band under its poster.
fn shared(alike: &Alike, weight: Weight) -> String {
    let face = Typeface::upright(look::CAPTION, weight);
    named(&alike.shared, face, strip::caption_width(POSTER))
}

// As many of the names as the band holds whole, in their order. The first
// name stands even where the band is too short for it, and the card then
// cuts it.
fn named(names: &[String], face: Typeface, band: f32) -> String {
    (1..=names.len())
        .rev()
        .map(|count| names[..count].join(", "))
        .find(|line| text::measured(line, face) <= band)
        .unwrap_or_else(|| names[0].clone())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::{Slot, Title};

    fn alike(id: &str, score: i64, rating: f64) -> Alike {
        Alike {
            slot: Slot::of(
                "screening/films",
                "movies",
                Title {
                    id: id.into(),
                    title: format!("Film {id}"),
                    ..Title::default()
                },
            ),
            score,
            rating,
            shared: vec!["A Shared Name".into()],
        }
    }

    fn ids(like: &Like) -> Vec<&str> {
        like.members.iter().map(|item| item.id.as_str()).collect()
    }

    // One person's share of each film, as the progress read answers it.
    fn reached(shares: &[(&str, &str, f32)]) -> HashMap<Work, Reach> {
        let mut reach: HashMap<Work, Reach> = HashMap::new();
        for (id, person, share) in shares {
            reach
                .entry(("screening/films".to_string(), id.to_string()))
                .or_default()
                .people
                .push((person.to_string(), *share));
        }
        reach
    }

    #[test]
    fn no_candidate_draws_no_strip() {
        assert!(Like::of(Vec::new()).is_none());
    }

    #[test]
    fn the_higher_score_leads_and_the_rating_breaks_a_tie() {
        let like = Like::of(vec![
            alike("low", 2, 9.0),
            alike("high", 6, 5.0),
            alike("rated", 3, 8.0),
            alike("unrated", 3, 6.0),
        ])
        .expect("four candidates");
        assert_eq!(ids(&like), ["high", "rated", "unrated", "low"]);
    }

    // A film anyone at the screen finished follows every film nobody
    // finished, whatever its score. A film only started stays in front.
    #[test]
    fn a_film_someone_at_the_screen_finished_goes_after_the_rest() {
        let mut like = Like::of(vec![
            alike("best", 6, 8.0),
            alike("started", 4, 7.0),
            alike("fresh", 2, 7.0),
        ])
        .expect("three candidates");
        like.order(&reached(&[
            ("best", "person-b", 1.0),
            ("best", "person-a", 0.2),
            ("started", "person-a", 0.5),
        ]));
        assert_eq!(ids(&like), ["started", "fresh", "best"]);
    }

    #[test]
    fn the_strip_draws_the_first_twelve() {
        let like = Like::of(
            (0..20)
                .map(|number| alike(&format!("{number:02}"), 20 - number, 0.0))
                .collect(),
        )
        .expect("twenty candidates");
        assert_eq!(like.members.len(), MOST);
        assert_eq!(like.members[0].id, "00");
        assert_eq!(like.members[MOST - 1].id, "11");
    }

    // One card of a film with a tagline that shares these people.
    fn sharing(names: &[&str]) -> Item {
        let mut film = alike("one", 5, 7.0);
        film.slot.tagline = "One of a kind.".into();
        film.slot.released = "1987".into();
        film.shared = names.iter().map(|name| name.to_string()).collect();
        Like::of(vec![film])
            .expect("one candidate")
            .members
            .remove(0)
    }

    #[test]
    fn a_card_leads_with_the_people_it_shares_and_keeps_its_title_as_its_name() {
        let item = sharing(&["Ada Lin", "Bo Oke"]);
        assert_eq!(item.fitted, "Ada Lin, Bo Oke");
        assert_eq!(item.under, "1987");
        assert_eq!(item.name, "Film one");
        assert!(!item.tagline);
    }

    #[test]
    fn a_name_the_card_has_no_room_for_is_dropped_whole() {
        let long = "Wilhelmina Wainwright";
        let item = sharing(&["Ada Lin", "Bo Oke", long]);
        assert_eq!(item.fitted, "Ada Lin, Bo Oke");
        let item = sharing(&["Ada Lin", long]);
        assert_eq!(item.fitted, "Ada Lin");
    }

    #[test]
    fn a_first_name_too_long_for_the_card_is_cut_short() {
        let item = sharing(&["Wilhelmina Wainwright-Warrington", "Ada Lin"]);
        assert!(item.fitted.starts_with("Wilhelmina W"), "{}", item.fitted);
        assert!(item.fitted.ends_with('\u{2026}'), "{}", item.fitted);
    }

    #[test]
    fn a_card_that_names_nobody_keeps_the_card_of_every_strip() {
        let item = sharing(&[]);
        assert_eq!(item.fitted, "One of a kind.");
        assert!(item.tagline);
    }

    #[test]
    fn a_card_carries_the_facts_spelling() {
        let like = Like::of(vec![alike("one", 2, 0.0)]).expect("one candidate");
        assert_eq!(like.members[0].kind, "movies");
        assert_eq!(like.members[0].library, "screening/films");
    }

    // A name that fills the band after the first one to the last few pixels in
    // the regular face.
    fn filling() -> String {
        let face = Typeface::regular(look::CAPTION);
        let band = strip::caption_width(POSTER);
        let fits = |name: &String| text::measured(&format!("Ada Lin, {name}"), face) <= band;
        (0..)
            .map(|more| format!("Bo {}", "i".repeat(more)))
            .take_while(fits)
            .last()
            .expect("a short name fits")
    }

    // The semibold card has no room for the second name, and the card names both
    // again on a dark page.
    #[test]
    fn a_card_names_whole_people_in_the_weight_it_draws_in() {
        let mut film = alike("one", 5, 7.0);
        film.shared = vec!["Ada Lin".into(), filling()];
        let both = film.shared.join(", ");
        let mut like = Like::of(vec![film]).expect("one candidate");
        let cases = [
            (Weight::Normal, both.as_str()),
            (Weight::Semibold, "Ada Lin"),
            (Weight::Normal, both.as_str()),
        ];
        for (weight, names) in cases {
            like.weigh(weight);
            assert_eq!(like.members[0].caption, names, "{weight:?}");
            assert_eq!(like.members[0].fitted, names, "{weight:?}");
        }
    }
}
