//! The values in the texts of OMDb.

use super::Title;
use crate::providers::dates::day_of_omdb;

const ROTTEN_TOMATOES: &str = "Rotten Tomatoes";
const METACRITIC: &str = "Metacritic";
const IMDB: &str = "Internet Movie Database";

fn value(text: Option<&String>) -> &str {
    let text = text.map_or("", |text| text.trim());
    if text.eq_ignore_ascii_case("N/A") {
        ""
    } else {
        text
    }
}

// The form of each site is 9.2/10, 97%, or 76/100.
fn score(text: &str) -> Option<f64> {
    let text = text.strip_suffix('%').unwrap_or(text);
    let text = text.split_once('/').map_or(text, |(score, _)| score);
    text.trim()
        .parse()
        .ok()
        .filter(|score: &f64| *score > 0.0 && score.is_finite())
}

impl Title {
    /// OMDb answers 200 for a title that it doesn't have too, and says so in the body.
    pub(super) fn found(&self) -> bool {
        self.response
            .as_ref()
            .is_some_and(|response| !response.is_empty() && !response.eq_ignore_ascii_case("False"))
    }

    fn score_of(&self, site: &str) -> Option<f64> {
        let ratings = self.ratings.as_deref().unwrap_or_default();
        let rating = ratings
            .iter()
            .find(|rating| rating.source.as_deref() == Some(site))?;
        score(value(rating.value.as_ref()))
    }

    pub fn plot(&self) -> &str {
        value(self.plot.as_ref())
    }

    pub fn genres(&self) -> Vec<String> {
        let genres = value(self.genre.as_ref()).split(',').map(str::trim);
        genres
            .filter(|genre| !genre.is_empty())
            .map(str::to_owned)
            .collect()
    }

    /// The day of the release as `2011-05-06`, or an empty text.
    pub fn premiered(&self) -> String {
        day_of_omdb(value(self.released.as_ref())).unwrap_or_default()
    }

    /// The length, and 0 where OMDb names none.
    pub fn runtime_minutes(&self) -> i64 {
        let text = value(self.runtime.as_ref());
        let minutes = text
            .strip_suffix("min")
            .unwrap_or(text)
            .trim()
            .parse()
            .unwrap_or(0);
        i64::max(minutes, 0)
    }

    /// OMDb has two spellings for a title without a certification. TMDb answers `NR` for it, so a
    /// library has one spelling, whichever of them answered.
    pub fn certification(&self) -> &str {
        match value(self.rated.as_ref()) {
            rated
                if rated.eq_ignore_ascii_case("Not Rated")
                    || rated.eq_ignore_ascii_case("Unrated") =>
            {
                "NR"
            }
            rated => rated,
        }
    }

    /// The score on IMDb, which OMDb writes in two places, and the number of votes, or 0.
    pub fn imdb(&self) -> Option<(f64, i64)> {
        let score = score(value(self.imdb_rating.as_ref())).or_else(|| self.score_of(IMDB))?;
        let votes = value(self.imdb_votes.as_ref())
            .replace(',', "")
            .parse()
            .unwrap_or(0);
        Some((score, i64::max(votes, 0)))
    }

    pub fn rotten_tomatoes(&self) -> Option<f64> {
        self.score_of(ROTTEN_TOMATOES)
    }

    pub fn metacritic(&self) -> Option<f64> {
        score(value(self.metascore.as_ref())).or_else(|| self.score_of(METACRITIC))
    }
}
