// What viewers and critics each made of a film, and the rule that says
// they disagreed. Viewers are the IMDb score, because the catalog holds
// no other score that people who are not critics give. Critics are the
// mean of Metacritic's score and Rotten Tomatoes' share of good reviews.
// The mean only decides and orders, and no screen shows it, because the
// two sites measure different things.

/// The side that liked a film more than the other.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Side {
    Viewers,
    Critics,
}

/// One film's three scores, each out of 100. IMDb scores to a tenth of a
/// point out of 10, so its score out of 100 is whole too.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Scores {
    pub imdb: i64,
    pub metacritic: i64,
    pub tomatometer: i64,
}

// How far apart the two sides must be for a film to be one the viewers or
// the critics liked more, in points out of 100.
const VIEWERS_GAP: i64 = 25;
const CRITICS_GAP: i64 = 20;

// The least the side that liked a film must have scored it. Without it, a
// film both sides disliked is in the list because one disliked it less.
const VIEWERS_FLOOR: i64 = 65;
const CRITICS_FLOOR: i64 = 75;

impl Scores {
    /// How much more this side liked the film than the other, in half
    /// points out of 100, or nothing where the two did not disagree by
    /// enough or this side did not like it. Half points, because the mean
    /// of two whole scores can end in a half.
    pub fn gap(&self, side: Side) -> Option<i64> {
        let viewers = self.imdb * 2;
        let critics = self.metacritic + self.tomatometer;
        let (gap, least, liked, floor) = match side {
            Side::Viewers => (viewers - critics, VIEWERS_GAP, viewers, VIEWERS_FLOOR),
            Side::Critics => (critics - viewers, CRITICS_GAP, critics, CRITICS_FLOOR),
        };
        (gap >= least * 2 && liked >= floor * 2).then_some(gap)
    }

    /// The two scores a card shows: IMDb's out of 10 and Metacritic's out
    /// of 100, as `IMDb 7.6 · Critics 30`. Metacritic's name does not fit
    /// beside the other under a poster, and its score is the critics'.
    pub fn words(&self) -> String {
        format!(
            "IMDb {}.{} · Critics {}",
            self.imdb / 10,
            self.imdb % 10,
            self.metacritic
        )
    }
}

/// One film with its scores.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Scored {
    pub library: String,
    pub id: String,
    pub scores: Scores,
}

/// The films this side liked more, the widest disagreement first.
pub fn liked_more(films: &[Scored], side: Side) -> Vec<&Scored> {
    let mut found: Vec<(i64, &Scored)> = films
        .iter()
        .filter_map(|film| Some((film.scores.gap(side)?, film)))
        .collect();
    found.sort_by(|(gap, film), (other_gap, other)| {
        other_gap
            .cmp(gap)
            .then_with(|| film.library.cmp(&other.library))
            .then_with(|| film.id.cmp(&other.id))
    });
    found.into_iter().map(|(_, film)| film).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn scores(imdb: i64, metacritic: i64, tomatometer: i64) -> Scores {
        Scores {
            imdb,
            metacritic,
            tomatometer,
        }
    }

    #[test]
    fn a_side_liked_a_film_more_past_its_gap_and_its_floor() {
        let cases = [
            // The viewers are 25 over the critics' mean of 40.
            (scores(65, 30, 50), Some(50), None),
            (scores(65, 31, 50), None, None),
            (scores(64, 10, 10), None, None),
            // The critics' mean of 80 is 20 over the viewers.
            (scores(60, 70, 90), None, Some(40)),
            (scores(61, 70, 90), None, None),
            (scores(40, 70, 79), None, None),
            (scores(70, 70, 70), None, None),
        ];
        for (scores, viewers, critics) in cases {
            assert_eq!(scores.gap(Side::Viewers), viewers, "{scores:?}");
            assert_eq!(scores.gap(Side::Critics), critics, "{scores:?}");
        }
    }

    #[test]
    fn a_card_shows_the_viewers_score_and_then_the_critics() {
        assert_eq!(scores(76, 30, 34).words(), "IMDb 7.6 · Critics 30");
        assert_eq!(scores(100, 100, 9).words(), "IMDb 10.0 · Critics 100");
    }

    #[test]
    fn the_widest_disagreement_leads() {
        let film = |id: &str, scores| Scored {
            library: "screening/films".into(),
            id: id.into(),
            scores,
        };
        let films = [
            film("near", scores(70, 40, 50)),
            film("agreed", scores(70, 70, 70)),
            film("wide", scores(70, 20, 20)),
            film("critics", scores(50, 90, 90)),
        ];
        let ids = |side| -> Vec<&str> {
            liked_more(&films, side)
                .into_iter()
                .map(|film| film.id.as_str())
                .collect()
        };
        assert_eq!(ids(Side::Viewers), ["wide", "near"]);
        assert_eq!(ids(Side::Critics), ["critics"]);
    }
}
