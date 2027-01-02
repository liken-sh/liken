//! The answers of TMDb.

use nfo::Overview;
use volume::names::Kind;

use super::answer::{Answer, Rating};
use super::line::{Answerer, Asked, Unanswered};
use crate::catalog::fact::Fact;
use crate::facts::keywords::merge::one_line;
use crate::providers::tmdb::{BLOCK, Tmdb};
use crate::providers::{Access, Account, Block};

/// The certification is that of one country, because each has its own.
const COUNTRY: &str = "US";

pub struct Answers(Tmdb);

impl Answers {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self(Tmdb::new(access, account))
    }

    fn overview(&self, kind: Kind, id: i64) -> Result<Overview, Unanswered> {
        let details = self.0.details(kind, id)?;
        Ok(Overview {
            plot: details.overview.trim().to_owned(),
            genres: details.genres(),
            studios: details.studios(),
            creators: details.creators(),
            premiered: details.premiered().trim().to_owned(),
            runtime_minutes: details.runtime_minutes().max(0),
        })
    }

    /// TMDb answers 404 for a title that it deleted, such as one that it had twice. So the title
    /// has no tagline, and the fact does not ask again each day.
    fn tagline(&self, kind: Kind, id: i64) -> Result<String, Unanswered> {
        match self.0.details(kind, id) {
            Err(failed) if failed.answered_with(404) => Ok(String::new()),
            details => Ok(one_line(&details?.tagline)),
        }
    }
}

impl Answerer for Answers {
    fn block(&self) -> &'static Block {
        &BLOCK
    }

    fn answer(&self, fact: Fact, asked: &Asked) -> Result<Option<Answer>, Unanswered> {
        let id = asked.ids.get("tmdb").and_then(|id| id.parse::<i64>().ok());
        let Some(id) = id.filter(|id| *id > 0) else {
            return Ok(None);
        };
        let kind = asked.kind;
        let mut answer = Answer::default();
        match fact {
            Fact::Overview => answer.overview = self.overview(kind, id)?,
            Fact::Tagline => answer.tagline = self.tagline(kind, id)?,
            Fact::Certification => {
                answer.certification = self.0.certification(kind, id, COUNTRY)?
            }
            Fact::RatingTmdb => {
                let details = self.0.details(kind, id)?;
                // Nobody voted for a title with a score of 0.
                answer.rating = (details.vote_average > 0.0).then_some(Rating {
                    value: details.vote_average,
                    votes: details.vote_count,
                });
            }
            Fact::Credits => {
                answer.credits = self.0.credits(kind, id)?;
                let credits = &answer.credits;
                if credits.cast.is_empty()
                    && credits.directors.is_empty()
                    && credits.writers.is_empty()
                {
                    return Ok(None);
                }
            }
            _ => return Ok(None),
        }
        Ok(answer.answers(fact).then_some(answer))
    }
}
