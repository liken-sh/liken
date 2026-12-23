// What people recommended to each other: the words a screen asks with, what
// a source answers, and the rules that both sources and the held presses
// share. The progress store holds each press as pairs of a recommender and
// a recipient, and never says that a title was watched, so the rules here
// put the pairs beside the plays.

use std::collections::{BTreeMap, BTreeSet};

use super::{Reach, SeriesReach, Work};

/// The people a read of recommendations is made for: who is at the screen,
/// and every `Person` the browser knows. A name outside `known` is a person
/// the cluster no longer holds, and no answer has it.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Room {
    /// The people at the screen, as `Person` names.
    pub here: Vec<String>,
    /// Every person of the browser's list, the ones at the screen too.
    pub known: Vec<String>,
}

impl Room {
    /// Whether this person is at the screen.
    pub fn has(&self, person: &str) -> bool {
        self.here.iter().any(|name| name == person)
    }

    /// Whether the browser's list has this person.
    pub fn knows(&self, person: &str) -> bool {
        self.known.iter().any(|name| name == person)
    }

    /// The people who are not at the screen, in the order of the list. They
    /// are the ones a title can be recommended to.
    pub fn absent(&self) -> Vec<String> {
        self.known
            .iter()
            .filter(|person| !self.has(person))
            .cloned()
            .collect()
    }
}

/// Which of the two kinds of work a recommendation names. TMDb numbers
/// films and series apart, so the aliases alone do not say it.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
pub enum Kind {
    Movie,
    Series,
}

impl Kind {
    /// The word the store and the bus carry, which the catalog's aliases
    /// start with.
    pub fn word(self) -> &'static str {
        match self {
            Self::Movie => "movie",
            Self::Series => "series",
        }
    }
}

/// One row of the store: who recommended the work to whom, in which press.
/// A withdraw names each row it takes back.
#[derive(Debug, Clone, Default, PartialEq, Eq, PartialOrd, Ord)]
pub struct Pair {
    /// The name of the press that made it.
    pub recommendation: String,
    pub recommender: String,
    pub recipient: String,
}

/// One person this audience recommended a title to, with every row that says
/// so. Two people at the screen, or two presses, make two rows.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Given {
    /// The `Person` name of the recipient.
    pub person: String,
    pub pairs: Vec<Pair>,
}

/// What the page of one title says about recommendations.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Recommendations {
    /// Everyone who recommended the title to somebody at the screen, each
    /// once, the first to recommend first. It does not ask who watched it.
    pub by: Vec<String>,
    /// Everyone away from the screen that the people at the screen
    /// recommended the title to, by name.
    pub to: Vec<Given>,
}

/// How far one person got in one title, as the picker says it under a name.
#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub enum Got {
    /// No play, or one that a clear took back.
    #[default]
    Nothing,
    /// The share of the title they saw, above 0 and below 1.
    Share(f32),
    /// They finished it: the film, or every episode the library holds.
    Finished,
}

impl Got {
    /// How far this person got in a film.
    pub fn film(reach: Option<&Reach>, person: &str) -> Self {
        let Some(reach) = reach else {
            return Self::Nothing;
        };
        if reach.finish(person).is_some() {
            return Self::Finished;
        }
        let share = reach.people.iter().find(|(name, _)| name == person);
        Self::share(share.map(|(_, share)| *share))
    }

    /// How far this person got in a series, by the rules a series poster is
    /// drawn by.
    pub fn series(reach: Option<&SeriesReach>, person: &str) -> Self {
        let Some(reach) = reach else {
            return Self::Nothing;
        };
        if reach.finished(person) {
            return Self::Finished;
        }
        let alone = SeriesReach {
            people: reach
                .people
                .iter()
                .filter(|(name, _)| name == person)
                .cloned()
                .collect(),
            held: reach.held.clone(),
        };
        Self::share(alone.shared(&[person.to_string()]))
    }

    fn share(share: Option<f32>) -> Self {
        match share {
            Some(share) if share > 0.0 => Self::Share(share.min(0.99)),
            _ => Self::Nothing,
        }
    }
}

/// Whether a recommendation of a series is over for this person: they
/// finished one of its episodes. Continue watching has the series from then
/// on, and a new episode does not bring the recommendation back.
pub fn series_over(reach: Option<&SeriesReach>, person: &str) -> bool {
    reach.is_some_and(|reach| {
        reach
            .people
            .iter()
            .filter(|(name, _)| name == person)
            .any(|(_, shares)| shares.values().any(|share| *share >= 1.0))
    })
}

/// One pair that names somebody at the screen, with the second of its press.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Told {
    pub recommender: String,
    pub recipient: String,
    pub at: i64,
}

/// Whether the strip has a work with these pairs, before the question of
/// who watched it: everyone at the screen was given it. A person at the
/// screen who gave it to somebody else at the screen counts too, because
/// the film that one person recommended to another is the one to offer when
/// the two sit down together. Every pair here has its recipient at the
/// screen, so a recommendation to somebody elsewhere counts for nobody.
pub fn shared(room: &Room, told: &[Told]) -> bool {
    !told.is_empty()
        && room.here.iter().all(|person| {
            told.iter()
                .any(|pair| pair.recipient == *person || pair.recommender == *person)
        })
}

/// Everyone who recommended a work, each once: by their first press where
/// `oldest` is set, and by their latest press, newest first, where it is not.
/// The name breaks a tie, because two people recommend in one press.
pub fn recommenders(told: &[Told], oldest: bool) -> Vec<String> {
    let mut at: BTreeMap<&str, i64> = BTreeMap::new();
    for pair in told {
        let second = at.entry(&pair.recommender).or_insert(pair.at);
        *second = match oldest {
            true => pair.at.min(*second),
            false => pair.at.max(*second),
        };
    }
    let mut people: Vec<(&str, i64)> = at.into_iter().collect();
    people.sort_by_key(|(_, at)| match oldest {
        true => *at,
        false => -*at,
    });
    people
        .into_iter()
        .map(|(person, _)| person.to_string())
        .collect()
}

/// Rows as the people they were recommended to, by name.
pub fn given(pairs: impl IntoIterator<Item = Pair>) -> Vec<Given> {
    let mut people: BTreeMap<String, BTreeSet<Pair>> = BTreeMap::new();
    for pair in pairs {
        people
            .entry(pair.recipient.clone())
            .or_default()
            .insert(pair);
    }
    people
        .into_iter()
        .map(|(person, pairs)| Given {
            person,
            pairs: pairs.into_iter().collect(),
        })
        .collect()
}

/// One press on the Recommend mark that the browser sent, or is about to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Press {
    /// The name of the press, which is its topic and, for a recommendation,
    /// its row.
    pub name: String,
    /// The work's library and id in this catalog. The message does not carry
    /// them, because the store names a work by its aliases.
    pub work: Work,
    /// The `Player` whose screen the person pressed on.
    pub player: String,
    /// The Unix second of the press.
    pub at: i64,
    pub act: Act,
}

/// What a press does.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Act {
    Recommend {
        kind: Kind,
        from: Vec<String>,
        to: Vec<String>,
        aliases: BTreeMap<String, String>,
    },
    Withdraw {
        rows: Vec<Pair>,
    },
}

impl Press {
    /// The rows a recommendation writes. One that would name a person twice
    /// is not a recommendation.
    pub fn pairs(&self) -> Vec<Pair> {
        let Act::Recommend { from, to, .. } = &self.act else {
            return Vec::new();
        };
        from.iter()
            .flat_map(|recommender| to.iter().map(move |recipient| (recommender, recipient)))
            .filter(|(recommender, recipient)| recommender != recipient)
            .map(|(recommender, recipient)| Pair {
                recommendation: self.name.clone(),
                recommender: recommender.clone(),
                recipient: recipient.clone(),
            })
            .collect()
    }
}

/// The answer of a page with the presses the store does not have yet, so a
/// press shows at once. The withdraws go last, because a withdraw stands
/// over the press it names whichever of the two the store reads first.
pub fn over(
    mut answer: Recommendations,
    held: &[Press],
    library: &str,
    id: &str,
    room: &Room,
) -> Recommendations {
    let ours: Vec<&Press> = held
        .iter()
        .filter(|press| press.work.0 == library && press.work.1 == id)
        .collect();
    if ours.is_empty() {
        return answer;
    }
    let withdrawn: BTreeSet<&Pair> = ours
        .iter()
        .filter_map(|press| match &press.act {
            Act::Withdraw { rows } => Some(rows),
            Act::Recommend { .. } => None,
        })
        .flatten()
        .collect();
    let pairs = answer
        .to
        .into_iter()
        .flat_map(|given| given.pairs)
        .chain(ours.iter().flat_map(|press| press.pairs()))
        .filter(|pair| !withdrawn.contains(pair) && gave(room, pair));
    answer.to = given(pairs);
    answer
}

/// Whether a row is one of `Recommendations::to`: somebody at the screen
/// recommended the title to a person the browser knows, who is away.
pub fn gave(room: &Room, pair: &Pair) -> bool {
    room.has(&pair.recommender) && room.knows(&pair.recipient) && !room.has(&pair.recipient)
}

#[cfg(test)]
mod tests;
