//! What the providers answer for one title, and how their answers join.
//!
//! A single value, such as the plot, is that of the first provider in the order of the sources. A
//! set, such as the genres, has what every provider said, in the same order.

use nfo::Overview;
use volume::{BilledPerson, Ids};

use crate::catalog::fact::Fact;
use crate::providers::Block;
use crate::providers::credited::{CreditedActor, CreditedPerson, TitleCredits};

/// The score of one site.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Rating {
    pub value: f64,
    /// 0 where the provider names no number.
    pub votes: i64,
}

/// A provider fills the part of the fact that it was asked for.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Answer {
    pub overview: Overview,
    pub tagline: String,
    pub certification: String,
    pub rating: Option<Rating>,
    pub credits: TitleCredits,
}

impl Answer {
    /// Whether it has anything to write for a fact.
    pub fn answers(&self, fact: Fact) -> bool {
        match fact {
            Fact::Overview => self.overview != Overview::default(),
            Fact::Tagline => !self.tagline.is_empty(),
            Fact::Certification => !self.certification.is_empty(),
            // The ledger of the credits is written for an empty answer too. It then says that the
            // providers know nobody.
            Fact::Credits => true,
            _ => self.rating.is_some(),
        }
    }
}

/// Joins the answers, in the order of the sources, and returns the providers that gave any of it.
pub fn merged(fact: Fact, answers: Vec<(&'static Block, Answer)>) -> (Answer, Vec<&'static str>) {
    let mut all = Answer::default();
    let mut names: Vec<&'static str> = Vec::new();
    for (block, answer) in answers {
        let gave = match fact {
            Fact::Overview => add_overview(&mut all.overview, answer.overview),
            Fact::Tagline => first(&mut all.tagline, answer.tagline),
            Fact::Certification => first(&mut all.certification, answer.certification),
            Fact::Credits => {
                let covered = !names.is_empty() && block.fallback.contains(&fact);
                !covered && add_credits(&mut all.credits, answer.credits)
            }
            _ => {
                let gave = all.rating.is_none() && answer.rating.is_some();
                all.rating = all.rating.or(answer.rating);
                gave
            }
        };
        if gave && !names.contains(&block.name) {
            names.push(block.name);
        }
    }
    (all, names)
}

fn first(held: &mut String, other: String) -> bool {
    let gives = held.is_empty() && !other.is_empty();
    if gives {
        *held = other;
    }
    gives
}

fn add_overview(held: &mut Overview, other: Overview) -> bool {
    let mut gave = first(&mut held.plot, other.plot);
    gave |= first(&mut held.premiered, other.premiered);
    if held.runtime_minutes == 0 && other.runtime_minutes > 0 {
        held.runtime_minutes = other.runtime_minutes;
        gave = true;
    }
    gave |= add_names(&mut held.genres, nfo::canonical_genres(&other.genres));
    gave |= add_names(&mut held.studios, other.studios);
    gave | add_names(&mut held.creators, other.creators)
}

fn add_names(held: &mut Vec<String>, others: Vec<String>) -> bool {
    let before = held.len();
    for name in others.iter().map(|name| name.trim()) {
        if !name.is_empty() && !held.iter().any(|held| held == name) {
            held.push(name.to_owned());
        }
    }
    held.len() > before
}

fn add_credits(held: &mut TitleCredits, other: TitleCredits) -> bool {
    let mut gave = add_cast(&mut held.cast, other.cast);
    gave |= add_people(&mut held.directors, other.directors);
    gave |= add_people(&mut held.writers, other.writers);
    add_billing(&mut held.billing, other.billing);
    gave
}

/// Two providers make one list, so the place in it is the billing.
fn add_cast(held: &mut Vec<CreditedActor>, others: Vec<CreditedActor>) -> bool {
    let before = held.len();
    for mut actor in others {
        let name = actor.name.trim();
        if name.is_empty() || held.iter().any(|held| nfo::case::equal(&held.name, name)) {
            continue;
        }
        actor.name = name.to_owned();
        actor.order = i64::try_from(held.len()).unwrap_or(i64::MAX);
        held.push(actor);
    }
    held.len() > before
}

/// Somebody whom both lists name keeps the place, and gets the ids that only the second one has.
fn add_people(held: &mut Vec<CreditedPerson>, others: Vec<CreditedPerson>) -> bool {
    let before = held.len();
    for person in others {
        let name = person.name.trim();
        if name.is_empty() {
            continue;
        }
        match held
            .iter_mut()
            .find(|held| nfo::case::equal(&held.name, name))
        {
            Some(held) => add_ids(&mut held.ids, person.ids),
            None => held.push(CreditedPerson {
                name: name.to_owned(),
                ids: person.ids,
            }),
        }
    }
    held.len() > before
}

fn add_ids(held: &mut Ids, others: Ids) {
    for (scheme, id) in others.iter() {
        if held.get(scheme).is_none_or(|held| held.is_empty()) {
            held.insert(scheme.clone(), id.clone());
        }
    }
}

fn add_billing(held: &mut Vec<BilledPerson>, others: Vec<BilledPerson>) {
    for person in others {
        let person = BilledPerson {
            name: person.name.trim().to_owned(),
            department: person.department.trim().to_owned(),
            job: person.job.trim().to_owned(),
        };
        if !person.name.is_empty() && !held.contains(&person) {
            held.push(person);
        }
    }
}
