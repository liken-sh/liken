//! The scores that sites gave a title, in the `ratings` element.

use std::collections::BTreeMap;

use crate::case;
use crate::facts::Site;
use crate::fields::{RatingFields, Wanted};
use crate::numbers;
use crate::tokens::Tokens;

/// The score of a title by the name that the document has for the site, in
/// lower case. Each score is on that site's own scale.
pub type Ratings = BTreeMap<String, f64>;

impl RatingFields {
    fn score(&self) -> Option<f64> {
        numbers::decimal(self.value.trim())
    }
}

pub(crate) fn rating_named(ratings: &[RatingFields], site: Site) -> Option<&RatingFields> {
    ratings
        .iter()
        .find(|rating| case::equal(rating.name.trim(), site.name()))
}

// A site with no score, or with a score of zero, didn't rate the title.
pub(crate) fn scores(ratings: &[RatingFields]) -> Ratings {
    let mut scores = Ratings::new();
    for rating in ratings {
        let name = case::lower(rating.name.trim());
        if let Some(score) = rating
            .score()
            .filter(|score| *score > 0.0 || score.is_nan())
            && !name.is_empty()
        {
            scores.insert(name, score);
        }
    }
    scores
}

/// The one number that a wall of titles is sorted by: the score on IMDb, or on
/// TMDb where IMDb has none. It has one decimal, as the screen shows it, so two
/// titles that show the same score are equal.
pub fn wall_rating(ratings: &Ratings) -> Option<f64> {
    [Site::Imdb, Site::Tmdb]
        .iter()
        .filter_map(|site| ratings.get(site.name()))
        .find(|score| **score > 0.0)
        .map(|score| tenths(*score) / 10.0)
}

/// Whether the document holds another score on IMDb than this one, at the one
/// decimal that IMDb states. The number of votes doesn't count: it changes each
/// month for almost every title, and the whole library would be written again.
pub fn rating_changed(document: &[u8], value: f64) -> bool {
    let wanted = Wanted {
        root: None,
        elements: &["ratings"],
    };
    let Ok(fields) = wanted.read(&mut Tokens::new(document)) else {
        return true;
    };
    rating_named(&fields.ratings, Site::Imdb)
        .and_then(RatingFields::score)
        .is_none_or(|held| tenths(held) != tenths(value))
}

fn tenths(score: f64) -> f64 {
    (score * 10.0).round()
}
