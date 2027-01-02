//! The answers of TVmaze, which has series alone.

use std::collections::HashMap;
use std::sync::{Mutex, PoisonError};

use nfo::Overview;
use volume::Ids;
use volume::names::Kind;

use super::answer::Answer;
use super::line::{Answerer, Asked, Unanswered};
use super::markup;
use crate::catalog::fact::Fact;
use crate::providers::credited::CreditedActor;
use crate::providers::tvmaze::{BLOCK, CastMember, Show, TvMaze};
use crate::providers::{Access, Account, Block, Failed};

/// The job of who created a series. TVmaze has another one for who adapted it.
const CREATOR: &str = "Creator";

pub struct Answers {
    client: TvMaze,
    /// The show of each id that was looked up, and none for an id that TVmaze doesn't have.
    shows: Mutex<HashMap<String, Option<Show>>>,
}

impl Answers {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            client: TvMaze::new(access, account),
            shows: Mutex::default(),
        }
    }

    /// Nearly every provider names the id at IMDb, so it is the first to look for.
    fn show(&self, asked: &Asked) -> Result<Option<Show>, Failed> {
        for (provider, scheme) in [("imdb", "imdb"), ("tvdb", "thetvdb")] {
            let id = asked.id(provider);
            if id.is_empty() {
                continue;
            }
            if let Some(show) = self.lookup(scheme, id)? {
                return Ok(Some(show));
            }
        }
        Ok(None)
    }

    fn lookup(&self, scheme: &str, id: &str) -> Result<Option<Show>, Failed> {
        let key = format!("{scheme}={id}");
        let mut shows = self.shows.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(show) = shows.get(&key) {
            return Ok(show.clone());
        }
        let show = self.client.lookup(scheme, id)?;
        shows.insert(key, show.clone());
        Ok(show)
    }

    fn creators(&self, show: i64) -> Result<Vec<String>, Failed> {
        let mut creators: Vec<String> = Vec::new();
        for member in self.client.crew(show)? {
            let name = member.person.name.trim();
            if member.kind == CREATOR
                && !name.is_empty()
                && !creators.iter().any(|held| held == name)
            {
                creators.push(name.to_owned());
            }
        }
        Ok(creators)
    }
}

/// Who broadcasts the show is its studio. A show of a streaming service has a web channel.
fn studios(show: &Show) -> Vec<String> {
    let networks = [&show.network, &show.web_channel].into_iter().flatten();
    let name = networks
        .map(|network| network.name.trim())
        .find(|name| !name.is_empty());
    name.map(str::to_owned).into_iter().collect()
}

fn cast(members: Vec<CastMember>) -> Vec<CreditedActor> {
    let actor = |(order, member): (i64, CastMember)| CreditedActor {
        name: member.person.name.trim().to_owned(),
        role: member.character.name.trim().to_owned(),
        order,
        thumb: member.person.image.original.trim().to_owned(),
        ids: Ids::default(),
    };
    (0..).zip(members).map(actor).collect()
}

impl Answerer for Answers {
    fn block(&self) -> &'static Block {
        &BLOCK
    }

    fn answer(&self, fact: Fact, asked: &Asked) -> Result<Option<Answer>, Unanswered> {
        if asked.kind != Kind::Series || !self.serves(fact) {
            return Ok(None);
        }
        let Some(show) = self.show(asked)? else {
            return Ok(None);
        };
        let mut answer = Answer::default();
        if fact == Fact::Credits {
            answer.credits.cast = cast(self.client.cast(show.id)?);
            return Ok((!answer.credits.cast.is_empty()).then_some(answer));
        }
        answer.overview = Overview {
            plot: markup::paragraphs(&show.summary),
            studios: studios(&show),
            creators: self.creators(show.id)?,
            premiered: show.premiered.trim().to_owned(),
            runtime_minutes: if show.runtime > 0 {
                show.runtime
            } else {
                show.average_runtime.max(0)
            },
            genres: show.genres,
        };
        Ok(answer.answers(fact).then_some(answer))
    }
}
