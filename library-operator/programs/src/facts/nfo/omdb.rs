//! The answers of OMDb.

use nfo::Overview;

use super::answer::{Answer, Rating};
use super::line::{Answerer, Asked, Unanswered};
use crate::catalog::fact::Fact;
use crate::providers::omdb::{self, BLOCK, Omdb};
use crate::providers::{Access, Account, Block};

pub struct Answers(Omdb);

impl Answers {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self(Omdb::new(access, account))
    }
}

impl From<omdb::Unanswered> for Unanswered {
    fn from(unanswered: omdb::Unanswered) -> Self {
        match unanswered {
            omdb::Unanswered::Spent => Self::Spent,
            omdb::Unanswered::Failed(failed) => failed.into(),
        }
    }
}

impl Answerer for Answers {
    fn block(&self) -> &'static Block {
        &BLOCK
    }

    fn answer(&self, fact: Fact, asked: &Asked) -> Result<Option<Answer>, Unanswered> {
        let imdb = asked.id("imdb");
        if imdb.is_empty() {
            return Ok(None);
        }
        let Some(title) = self.0.title(imdb)? else {
            return Ok(None);
        };
        let score = |value| Rating { value, votes: 0 };
        let mut answer = Answer::default();
        match fact {
            Fact::Overview => {
                answer.overview = Overview {
                    plot: title.plot().to_owned(),
                    genres: title.genres(),
                    premiered: title.premiered(),
                    runtime_minutes: title.runtime_minutes(),
                    ..Overview::default()
                };
            }
            Fact::Certification => answer.certification = title.certification().to_owned(),
            Fact::RatingImdb => {
                answer.rating = title.imdb().map(|(value, votes)| Rating { value, votes })
            }
            Fact::RatingRottenTomatoes => answer.rating = title.rotten_tomatoes().map(score),
            Fact::RatingMetacritic => answer.rating = title.metacritic().map(score),
            _ => return Ok(None),
        }
        Ok(answer.answers(fact).then_some(answer))
    }
}
