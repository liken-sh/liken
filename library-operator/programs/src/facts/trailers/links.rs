//! The fact `trailer`: the list of the trailers that the providers have of a title.

use std::path::Path;
use std::sync::Arc;
use std::thread;

use volume::ledger::{Attempt, Names, Trailer};

use super::answers::{Asked, Provider, providers_of};
use super::{list, pool};
use crate::catalog::fact::{Fact, result};
use crate::facts::{SELF, Title, Work};
use crate::opaque::opaque_id;
use crate::providers::{Failed, archive, peertube, tmdb};

/// A search at a provider takes seconds, so four titles keep the clients at their pace.
const TITLES_AT_ONCE: usize = 4;

pub fn run(work: &Arc<Work>) -> Result<(), String> {
    let providers = providers_of(work, &[&tmdb::BLOCK, &peertube::BLOCK, &archive::BLOCK]);
    if providers.is_empty() {
        return Err(
            "no provider key reached this container, and the trailer fact cannot ask without one"
                .to_owned(),
        );
    }
    let counts = pool::each_title(work, Fact::Trailer, TITLES_AT_ONCE, |title| {
        Ok(one(work, &providers, title))
    })?;
    work.say(&format!(
        "named the trailers of {} of the {} titles the gap held",
        counts.found, counts.titles
    ));
    Ok(())
}

/// Writes the list of one title, and returns whether it has a trailer.
fn one(work: &Work, providers: &[Provider], title: &Title) -> bool {
    let folder = work.folder(&title.path);
    // The identity fact has written the ids into this file. A title without the file is still
    // found by its name.
    let ids = std::fs::read(work.nfo_file(&folder).0)
        .map(|document| nfo::ids(&document))
        .unwrap_or_default();
    let asked = Asked {
        kind: work.kind,
        tmdb: ids.get("tmdb").map_or("", String::as_str),
        title: &title.name,
        year: title.year,
        languages: &work.languages,
    };
    match ask(providers, &asked) {
        Err(failed) => {
            work.say(&format!(
                "could not read the trailers of {}: {failed}",
                opaque_id(&title.id)
            ));
            record(work, &folder, None, &[], result::ERROR);
            false
        }
        Ok((trailers, _)) if trailers.is_empty() => {
            record(work, &folder, Some(trailers), &[], result::NOTHING);
            false
        }
        Ok((trailers, answered)) => {
            record(
                work,
                &folder,
                Some(list::kept(trailers)),
                &answered,
                result::FOUND,
            );
            true
        }
    }
}

/// The trailers of every provider together, in the order of the providers, and the names of those
/// that had some. An error is one only where no other provider had a trailer.
fn ask(providers: &[Provider], asked: &Asked) -> Result<(Vec<Trailer>, Vec<&'static str>), Failed> {
    let answers: Vec<_> = thread::scope(|threads| {
        let asks: Vec<_> = providers
            .iter()
            .map(|provider| threads.spawn(|| provider.trailers(asked)))
            .collect();
        asks.into_iter().filter_map(|ask| ask.join().ok()).collect()
    });
    let (mut trailers, mut answered, mut failure) = (Vec::new(), Vec::new(), None);
    for (provider, answer) in providers.iter().zip(answers) {
        match answer {
            Err(failed) => _ = failure.get_or_insert(failed),
            Ok(found) if found.is_empty() => {}
            Ok(found) => {
                trailers.extend(found);
                answered.push(provider.name());
            }
        }
    }
    match failure {
        Some(failed) if trailers.is_empty() => Err(failed),
        _ => Ok((trailers, answered)),
    }
}

/// Writes the list and the attempt at once, so nobody reads a list without its attempt. No list
/// leaves the one that is there: a provider that is down doesn't say that the title has none.
fn record(
    work: &Work,
    folder: &Path,
    trailers: Option<Vec<Trailer>>,
    answered: &[&str],
    result: &str,
) {
    work.count(Fact::Trailer, result);
    let at = work.now();
    let written = work
        .volume
        .update_ledger(folder, Fact::Trailer.name(), |ledger| {
            if let Some(trailers) = &trailers {
                ledger.trailers.clone_from(trailers);
            }
            ledger.note_attempt(Attempt {
                path: SELF.to_owned(),
                at,
                result: result.to_owned(),
                provider: Names(answered.iter().map(ToString::to_string).collect()),
                ..Attempt::default()
            });
        });
    if let Err(error) = written {
        work.say(&format!(
            "could not record the trailer attempt at {}: {error}",
            work.named(folder)
        ));
    }
    work.write_rows(Fact::Trailer, folder, result == result::FOUND);
}
