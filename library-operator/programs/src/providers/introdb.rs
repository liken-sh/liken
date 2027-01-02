//! IntroDB, which has one span of each kind for the movies and the episodes of IMDb. It needs no
//! account.

use std::time::Duration;

use serde::Deserialize;
use volume::ledger::Mark;

use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;
use crate::marks::question::{Answer, Question};
use crate::marks::{CREDITS, INTRO, POST_CREDITS, RECAP};

pub const BLOCK: Block = Block {
    name: "introdb",
    base: "https://api.introdb.app",
    pace: Duration::from_millis(250),
    key: NeedsKey::No,
    endpoint: false,
    facts: &[Fact::Marks],
    fallback: &[],
};

pub struct IntroDb {
    requests: Requests,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Segments {
    intro: Option<Answer>,
    recap: Option<Answer>,
    outro: Option<Answer>,
    post_credits: Option<Answer>,
}

impl IntroDb {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            requests: access.requests(account, None, Vec::new()),
        }
    }

    pub fn marks(&self, question: &Question) -> Result<Vec<Mark>, Failed> {
        let (id, season) = question.on("imdb");
        if id.is_empty() {
            return Ok(Vec::new());
        }
        let (season, episode) = (season.to_string(), question.episode.to_string());
        let parameters = if question.is_movie {
            vec![("imdb_id", id), ("is_movie", "true")]
        } else {
            vec![("imdb_id", id), ("season", &season), ("episode", &episode)]
        };
        let segments: Segments = match self.requests.get("/segments", &parameters) {
            Err(failed) if failed.answered_with(404) => return Ok(Vec::new()),
            answered => answered?,
        };
        let kinds = [
            (INTRO, segments.intro),
            (RECAP, segments.recap),
            (CREDITS, segments.outro),
            (POST_CREDITS, segments.post_credits),
        ];
        Ok(kinds
            .into_iter()
            .filter_map(|(kind, answer)| Some(answer?.mark(kind, BLOCK.name)))
            .collect())
    }
}
