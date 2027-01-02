//! The files of the credits beside the `.nfo` file: the ledger, which names every person's entry in
//! `.contributors/`, and `billing.yaml`, which has everybody that the providers credit.

use std::path::Path;
use std::sync::Arc;

use volume::ledger::Credit;
use volume::{Billing, Ids};

use crate::catalog::fact::{Fact, result};
use crate::facts::Work;
use crate::facts::contributors::store;
use crate::facts::work::SELF;
use crate::opaque::opaque_id;
use crate::providers::credited::{CreditedActor, CreditedPerson, TitleCredits};

const BILLING: &str = "billing.yaml";

/// The people of the `.nfo` file stay where no provider named anybody. They are not added to those
/// of a provider: Jellyfin writes a producer as an actor whose role is `Producer`, and a character
/// can have that name too.
pub fn keep_people(credits: &mut TitleCredits, document: &[u8]) {
    if !(credits.cast.is_empty() && credits.directors.is_empty() && credits.writers.is_empty()) {
        return;
    }
    let actor = |actor: nfo::Actor| CreditedActor {
        name: actor.name,
        role: actor.role,
        order: actor.order,
        thumb: actor.thumb,
        ids: Ids::default(),
    };
    let people = |names: Vec<String>| -> Vec<CreditedPerson> {
        names
            .into_iter()
            .map(|name| CreditedPerson {
                name,
                ids: Ids::default(),
            })
            .collect()
    };
    let crew = nfo::crew(document);
    credits.cast = nfo::cast(document).into_iter().map(actor).collect();
    credits.directors = people(crew.directors);
    credits.writers = people(crew.writers);
}

/// Writes the credits of a title into its ledger, with an entry in `.contributors/` for each person,
/// and the billing. The order is the key of a credit, so the crew comes after the cast.
pub fn write(work: &Arc<Work>, folder: &Path, credits: &TitleCredits) {
    let mut entries: Vec<Credit> = Vec::new();
    for actor in &credits.cast {
        entries.push(Credit {
            name: actor.name.clone(),
            part: "actor".to_owned(),
            role: actor.role.clone(),
            order: actor.order,
            contributor: store::path_of(work, &actor.person()),
        });
    }
    for (part, people) in [
        ("director", &credits.directors),
        ("writer", &credits.writers),
    ] {
        for person in people {
            entries.push(Credit {
                name: person.name.clone(),
                part: part.to_owned(),
                role: String::new(),
                order: i64::try_from(entries.len()).unwrap_or(i64::MAX),
                contributor: store::path_of(work, person),
            });
        }
    }
    let written = work
        .volume
        .update_ledger(folder, Fact::Credits.name(), |ledger| {
            ledger.credits = entries.clone()
        });
    if let Err(error) = written {
        work.say(&format!(
            "could not write the credits at {}: {error}",
            work.named(folder)
        ));
    }
    // Only TMDb names the whole crew. Without one, the file keeps the crew of an earlier answer.
    if credits.billing.is_empty() {
        return;
    }
    let billing = Billing {
        billing: credits.billing.clone(),
    }
    .to_yaml();
    let directory = folder.join(volume::names::LIKEN);
    let written = work.volume.update_into(&directory, BILLING, |_| {
        Ok(Some(billing.clone().into_bytes()))
    });
    if let Err(error) = written {
        work.say(&format!(
            "could not write the billing at {}: {error}",
            work.named(folder)
        ));
    }
}

/// Moves the credits that name an entry of `.contributors/` which a merge removed. This fact is the
/// only writer of the credits, so the merge leaves them to it.
pub fn move_all(work: &Arc<Work>) -> Result<(), String> {
    let ids = work.gap(Fact::CreditsMove)?;
    let mut moved = 0;
    for id in &ids {
        work.ending.check()?;
        let Some(title) = work.title(id)?.filter(|title| work.in_scope(&title.path)) else {
            continue;
        };
        let folder = work.folder(&title.path);
        let result = move_of_a_title(work, &title.id, &folder);
        work.attempt(&folder, Fact::CreditsMove, SELF, result);
        moved += usize::from(result == result::FOUND);
    }
    work.say(&format!(
        "moved the credits of {moved} of the {} titles that named a merged entry",
        ids.len()
    ));
    Ok(())
}

fn move_of_a_title(work: &Arc<Work>, id: &str, folder: &Path) -> &'static str {
    let mut credits = match volume::read_ledger(folder, Fact::Credits.name()) {
        Ok(ledger) => ledger.credits,
        Err(error) => {
            work.say(&format!(
                "could not read the credits of {}: {error}",
                opaque_id(id)
            ));
            return result::ERROR;
        }
    };
    let mut changed = false;
    for credit in credits
        .iter_mut()
        .filter(|credit| !credit.contributor.is_empty())
    {
        // An entry whose record of the merge names no other one on the volume keeps its path.
        let stays = store::entry_that_stays(work, &credit.contributor);
        if let Some(stays) = stays.filter(|stays| !stays.is_empty() && *stays != credit.contributor)
        {
            credit.contributor = stays;
            changed = true;
        }
    }
    if !changed {
        return result::NOTHING;
    }
    let written = work
        .volume
        .update_ledger(folder, Fact::Credits.name(), |ledger| {
            ledger.credits = credits.clone()
        });
    if let Err(error) = written {
        work.say(&format!(
            "could not write the credits of {}: {error}",
            opaque_id(id)
        ));
        return result::ERROR;
    }
    result::FOUND
}
