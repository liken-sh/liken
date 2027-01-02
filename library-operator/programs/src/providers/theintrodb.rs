//! TheIntroDB, which has every span that somebody sent for a movie or an episode. A key is not
//! needed, and with one the requests can be closer together.

use std::time::Duration;

use serde::Deserialize;
use volume::ledger::Mark;

use super::answer::or_default;
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;
use crate::http::{Key, Secret};
use crate::marks::question::{Answer, Question};
use crate::marks::{CREDITS, INTRO, PREVIEW, RECAP};

/// TheIntroDB allows 30 requests in 10 seconds without a key.
pub const BLOCK: Block = Block {
    name: "theintrodb",
    base: "https://api.theintrodb.org",
    pace: Duration::from_millis(350),
    key: NeedsKey::Optional,
    endpoint: false,
    facts: &[Fact::Marks],
    fallback: &[],
};

const WITH_A_KEY: Block = Block {
    pace: Duration::from_millis(90),
    ..BLOCK
};

pub struct TheIntroDb {
    requests: Requests,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Media {
    #[serde(deserialize_with = "or_default")]
    intro: Vec<Answer>,
    #[serde(deserialize_with = "or_default")]
    recap: Vec<Answer>,
    #[serde(deserialize_with = "or_default")]
    credits: Vec<Answer>,
    #[serde(deserialize_with = "or_default")]
    preview: Vec<Answer>,
}

impl TheIntroDb {
    pub fn new(access: &Access, account: &Account) -> Self {
        let requests = if account.key.is_empty() {
            access.requests(account, None, Vec::new())
        } else {
            let account = Account {
                block: &WITH_A_KEY,
                ..account.clone()
            };
            access.requests(
                &account,
                Some(Key::Header(
                    "authorization",
                    "Bearer ",
                    Secret::new(account.key.as_str()),
                )),
                Vec::new(),
            )
        };
        Self { requests }
    }

    pub fn marks(&self, question: &Question) -> Result<Vec<Mark>, Failed> {
        let Some((name, id, season)) = id_of(question) else {
            return Ok(Vec::new());
        };
        let numbers =
            [season, question.episode, question.duration].map(|number| number.to_string());
        let [season, episode, duration] = &numbers;
        let mut parameters = vec![(name, id.as_str())];
        if !question.is_movie {
            parameters.extend([("season", season.as_str()), ("episode", episode)]);
        }
        if question.duration > 0 {
            parameters.push(("duration_ms", duration));
        }
        let media: Media = match self.requests.get("/v4/media", &parameters) {
            Err(failed) if failed.answered_with(404) => return Ok(Vec::new()),
            answered => answered?,
        };
        let kinds = [
            (INTRO, media.intro),
            (RECAP, media.recap),
            (CREDITS, media.credits),
            (PREVIEW, media.preview),
        ];
        let marks = kinds.into_iter().flat_map(|(kind, answers)| {
            answers
                .into_iter()
                .map(move |answer| answer.mark(kind, BLOCK.name))
        });
        Ok(marks.collect())
    }
}

/// The parameter of the id to ask with, the id, and the season there. Most episodes have the id of
/// TheTVDB in that database, and most movies that of TMDB.
fn id_of(question: &Question) -> Option<(&'static str, String, i64)> {
    let mut order = [
        ("tvdb", "tvdb_id"),
        ("tmdb", "tmdb_id"),
        ("imdb", "imdb_id"),
    ];
    if question.is_movie {
        order.swap(0, 1);
    }
    order.into_iter().find_map(|(provider, parameter)| {
        let (id, season) = question.on(provider);
        let id = match provider {
            "imdb" => id.starts_with("tt").then(|| id.to_owned()),
            _ => id
                .parse()
                .ok()
                .filter(|number: &i64| *number > 0)
                .map(|number| number.to_string()),
        };
        Some((parameter, id?, season))
    })
}
