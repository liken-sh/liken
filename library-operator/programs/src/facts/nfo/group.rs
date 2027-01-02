//! The elements of an `.nfo` file that one fact writes, and whether another program wrote them.

use std::path::Path;

use nfo::Group;

use super::answer::Answer;
use crate::catalog::fact::Fact;

/// The fact as the crate of the `.nfo` files names it.
fn of_the_file(fact: Fact) -> Result<nfo::Fact, String> {
    nfo::Fact::named(fact.name()).ok_or_else(|| format!("{} writes no element", fact.name()))
}

pub fn group_of(fact: Fact) -> Result<Group, String> {
    of_the_file(fact).map(nfo::Fact::group)
}

pub fn elements_of(fact: Fact, answer: &Answer) -> Vec<String> {
    match of_the_file(fact) {
        Ok(nfo::Fact::Overview) => nfo::overview_elements(&answer.overview),
        Ok(nfo::Fact::Tagline) => vec![nfo::text_element("tagline", &answer.tagline)],
        Ok(nfo::Fact::Certification) => vec![nfo::text_element("mpaa", &answer.certification)],
        Ok(nfo::Fact::Rating(site)) => answer
            .rating
            .iter()
            .map(|rating| nfo::rating_element(site, rating.value, rating.votes))
            .collect(),
        Ok(nfo::Fact::Credits) => {
            let credits = &answer.credits;
            let names = |people: &[crate::providers::credited::CreditedPerson]| -> Vec<String> {
                people.iter().map(|person| person.name.clone()).collect()
            };
            nfo::credits_elements(
                &actors_of(answer),
                &names(&credits.directors),
                &names(&credits.writers),
            )
        }
        Err(_) => Vec::new(),
    }
}

fn actors_of(answer: &Answer) -> Vec<nfo::Actor> {
    let actor = |actor: &crate::providers::credited::CreditedActor| nfo::Actor {
        name: actor.name.clone(),
        role: actor.role.clone(),
        order: actor.order,
        thumb: actor.thumb.clone(),
    };
    answer.credits.cast.iter().map(actor).collect()
}

/// Whether the elements are now others than those that this fact wrote.
///
/// The ledger has their hash. A fact that has no entry there wrote nothing yet, and it writes over
/// what the file has. Elements that are gone are nobody's: Radarr deletes the file when it gets a
/// better video, and every fact that wrote into the old one would stop there for good.
pub fn held_by_another(
    folder: &Path,
    fact: Fact,
    entry: &str,
    document: &[u8],
) -> Result<bool, String> {
    let ledger = volume::read_ledger(folder, fact.name()).map_err(|error| error.to_string())?;
    let Some(wrote) = ledger
        .item_at(entry)
        .map(|item| item.wrote.as_str())
        .filter(|wrote| !wrote.is_empty())
    else {
        return Ok(false);
    };
    let hash = |group: &Group| nfo::group_hash(document, group).map_err(|error| error.to_string());
    match hash(&group_of(fact)?)? {
        None => Ok(false),
        Some(held) if held == wrote => Ok(false),
        // The hash of an older overview has the tagline too.
        Some(_) if fact == Fact::Overview => {
            Ok(hash(&nfo::overview_group_with_tagline())?.as_deref() != Some(wrote))
        }
        Some(_) => Ok(true),
    }
}

/// Whether the answer differs from what the file has. The rating of IMDb has its own comparison,
/// because its number of votes changes every month. The credits are compared because their other
/// files are written in any case. The other facts always write.
pub fn needs_write(fact: Fact, document: &[u8], answer: &Answer) -> bool {
    match fact {
        Fact::RatingImdb => answer
            .rating
            .is_some_and(|rating| nfo::rating_changed(document, rating.value)),
        Fact::Credits => {
            let crew = nfo::crew(document);
            let credits = &answer.credits;
            let same_people =
                |names: &[String], people: &[crate::providers::credited::CreditedPerson]| {
                    names.iter().eq(people.iter().map(|person| &person.name))
                };
            let cast = nfo::cast(document);
            let same_cast = cast.len() == credits.cast.len()
                && cast.iter().zip(&credits.cast).all(|(held, actor)| {
                    (&held.name, &held.role, &held.thumb)
                        == (&actor.name, &actor.role, &actor.thumb)
                });
            !(same_cast
                && same_people(&crew.directors, &credits.directors)
                && same_people(&crew.writers, &credits.writers))
        }
        _ => true,
    }
}
