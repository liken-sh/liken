//! The pictures beside a title: its poster, its backdrop, its logo, and the others that players
//! know, the poster and the banner of each season, and a still of each episode.
//!
//! A fact fetches a picture only where there is none, and writes the bytes as the provider sent
//! them. It never opens or replaces a picture of another program. It replaces one of its own in two
//! cases: the still of an episode whose video was replaced, and a picture of a season that now names
//! another show.

mod answers;
mod choice;
mod gap;
mod picture;

#[cfg(test)]
mod runs;
#[cfg(test)]
mod tests;

use std::path::Path;
use std::sync::Arc;

use volume::Time;
use volume::identity;
use volume::ledger::{Attempt, Item, Names};

use self::answers::{Asked, Line, Provider};
use self::choice::{Candidate, chosen};
use self::gap::{Gap, gaps};
use self::picture::{Picture, asks_by_season};
use super::{FactRun, Work};
use crate::catalog::fact::{Fact, result};
use crate::walk::seasons::{self, Shows};

pub const RUNS: &[FactRun] = &[
    FactRun {
        fact: Fact::Poster,
        run: |work| run(work, Fact::Poster),
    },
    FactRun {
        fact: Fact::Backdrop,
        run: |work| run(work, Fact::Backdrop),
    },
    FactRun {
        fact: Fact::Logo,
        run: |work| run(work, Fact::Logo),
    },
    FactRun {
        fact: Fact::Clearart,
        run: |work| run(work, Fact::Clearart),
    },
    FactRun {
        fact: Fact::Banner,
        run: |work| run(work, Fact::Banner),
    },
    FactRun {
        fact: Fact::Landscape,
        run: |work| run(work, Fact::Landscape),
    },
    FactRun {
        fact: Fact::Discart,
        run: |work| run(work, Fact::Discart),
    },
    FactRun {
        fact: Fact::SeasonPoster,
        run: |work| run(work, Fact::SeasonPoster),
    },
    FactRun {
        fact: Fact::SeasonBanner,
        run: |work| run(work, Fact::SeasonBanner),
    },
    FactRun {
        fact: Fact::EpisodeThumb,
        run: |work| run(work, Fact::EpisodeThumb),
    },
];

/// What the ledger has as the provider of a picture that was there already.
const EXISTING: &str = "existing";

fn run(work: &Arc<Work>, fact: Fact) -> Result<(), String> {
    let line = work.kept(|| Line::of(work));
    if line.is_empty() {
        let fact = fact.name();
        return Err(format!(
            "no provider key reached this container, and the {fact} fact cannot ask without one"
        ));
    }
    if !line.serves(fact) {
        return Ok(());
    }
    let picture = Picture::of(fact);
    let (mut written, mut inside, mut outside) = (0, 0, 0);
    for gap in gaps(work, fact)? {
        work.ending.check()?;
        if !work.in_scope(&gap.key) {
            outside += 1;
            continue;
        }
        inside += 1;
        written += usize::from(Place::of(work, picture, &gap).fill(&line));
    }
    let of_the_job = format!(
        "wrote {written} of the {inside} {} files the library had none of",
        fact.name()
    );
    work.say(&match outside {
        0 => of_the_job,
        _ => format!("{of_the_job}, and left {outside} outside this Job's folders"),
    });
    Ok(())
}

/// The place of one picture on the volume.
struct Place<'a> {
    work: &'a Work,
    picture: Picture,
    gap: &'a Gap,
    folder: std::path::PathBuf,
    target: std::path::PathBuf,
}

/// Which file at the place may be replaced.
struct Replaced {
    /// The fact wrote it at this time, for another show than the one the season names now.
    own: Option<Time>,
    /// A still from before this second is of an earlier video with the same path, and 0 for none.
    earlier: i64,
}

impl<'a> Place<'a> {
    fn of(work: &'a Work, picture: Picture, gap: &'a Gap) -> Self {
        let folder = work.folder(gap.folder());
        let target = folder.join(picture.file_of(gap));
        Self {
            work,
            picture,
            gap,
            folder,
            target,
        }
    }

    /// Writes the picture, and returns whether it did. An error is an attempt with that result, and
    /// the pass goes on.
    fn fill(&self, line: &Line) -> bool {
        let fact = self.picture.fact.name();
        let key = self.work.named(&self.gap.key);
        let failed = |show: &str, what: &str, error: &dyn std::fmt::Display| {
            self.work.say(&format!("could not {what}: {error}"));
            self.record(show, None, result::ERROR);
            false
        };
        let shows = match self.shows() {
            Ok(shows) => shows,
            Err(error) => return failed("", &format!("read the season mapping of {key}"), &error),
        };
        let show = shows.signature();
        let earlier = match self.earlier() {
            Ok(earlier) => earlier,
            Err(error) => return failed(&show, &format!("read the probe record of {key}"), &error),
        };
        let own = match self.written_for_another_show(&show) {
            Ok(own) => own,
            Err(error) => {
                return failed(&show, &format!("read the {fact} ledger of {key}"), &error);
            }
        };
        // A picture that came since the last walk is the answer, and asks nobody.
        match self.target.try_exists() {
            Err(error) => {
                return failed(
                    &show,
                    &format!("read {}", self.work.named(&self.target)),
                    &error,
                );
            }
            Ok(true) if own.is_none() && !identity::made_before(&self.target, earlier) => {
                self.record(&show, Some(EXISTING), result::FOUND);
                return false;
            }
            Ok(_) => {}
        }

        let ids = std::fs::read(self.work.nfo_file(&self.folder).0)
            .map(|document| nfo::ids(&document))
            .unwrap_or_default();
        let asked = Asked {
            kind: self.work.kind,
            picture: self.picture,
            gap: self.gap,
            ids: &ids,
            shows: &shows,
        };
        let (provider, candidates) = match line.ask(&asked) {
            Ok(answer) => answer.unzip(),
            Err(error) => return failed(&show, &format!("read the {fact} of {key}"), &error),
        };
        let candidates = candidates.unwrap_or_default();
        let Some((provider, candidate)) =
            provider.zip(chosen(&candidates, self.picture.languages()))
        else {
            self.work
                .say(&format!("no provider holds the {fact} of {key}"));
            self.record(&show, None, result::NOTHING);
            return false;
        };
        self.write(provider, candidate, &show, &Replaced { own, earlier })
    }

    fn write(
        &self,
        provider: &Provider,
        candidate: &Candidate,
        show: &str,
        replaced: &Replaced,
    ) -> bool {
        let failed = |line: String| {
            self.work.say(&line);
            self.record(show, None, result::ERROR);
            false
        };
        let bytes = match provider.file(&candidate.address) {
            Ok(bytes) => bytes,
            Err(error) => return failed(format!("could not read {}: {error}", candidate.address)),
        };
        let volume = &self.work.volume;
        let written = match replaced.own {
            Some(written) => volume.replace_own_file(&self.target, &bytes, written),
            None if self.picture.fact == Fact::EpisodeThumb => {
                volume.replace_earlier_file(&self.target, &bytes, replaced.earlier)
            }
            None => volume.create_once(&self.target, &bytes),
        };
        match written {
            Err(error) => failed(format!(
                "could not write {}: {error}",
                self.work.named(&self.target)
            )),
            Ok(false) => {
                self.record(show, Some(EXISTING), result::FOUND);
                false
            }
            Ok(true) => {
                let (fact, key) = (self.picture.fact.name(), self.work.named(&self.gap.key));
                self.work.say(&format!(
                    "wrote the {fact} of {key} from {}",
                    provider.name()
                ));
                self.record(show, Some(provider.name()), result::FOUND);
                true
            }
        }
    }

    /// The shows that a `season.nfo` names, for a picture that a provider has by its season.
    fn shows(&self) -> Result<Shows, String> {
        match self.picture.fact {
            Fact::EpisodeThumb => seasons::of_folder(&self.folder),
            fact if asks_by_season(fact) => {
                seasons::of_series(&self.folder, self.gap.season, &self.work.folders.ignore)
            }
            _ => Ok(Shows::default()),
        }
    }

    fn earlier(&self) -> Result<i64, volume::Error> {
        match self.picture.fact {
            Fact::EpisodeThumb => {
                identity::earlier_file_at(self.work.kind, &self.work.folder(&self.gap.key))
            }
            _ => Ok(0),
        }
    }

    fn written_for_another_show(&self, show: &str) -> Result<Option<Time>, volume::Error> {
        if !asks_by_season(self.picture.fact) {
            return Ok(None);
        }
        let ledger = volume::read_ledger(&self.folder, self.picture.fact.name())?;
        let of_another = |item: &&Item| {
            !item.written.is_zero() && !item.provider.is(EXISTING) && item.show != show
        };
        Ok(ledger
            .item_at(self.gap.entry())
            .filter(of_another)
            .map(|item| item.written))
    }

    /// Writes the entry of the picture and the attempt at once, so nobody reads the one without the
    /// other. There is no provider where there is no picture.
    ///
    /// A refresh asks again about the pictures that the fact wrote, and finds them there. Such an
    /// entry stays: with `existing` in it, the fact would never replace the picture when its season
    /// names another show.
    fn record(&self, show: &str, provider: Option<&str>, result: &str) {
        let (work, fact, entry) = (self.work, self.picture.fact, self.gap.entry());
        work.count(fact, result);
        let now = work.now();
        let written = work
            .volume
            .update_ledger(&self.folder, fact.name(), |ledger| {
                let provider =
                    provider.filter(|provider| *provider != EXISTING || !ledger.wrote_item(entry));
                if let Some(provider) = provider {
                    let fetched = provider != EXISTING;
                    ledger.note_item(Item {
                        path: entry.to_owned(),
                        provider: Names::one(provider),
                        written: if fetched { now } else { Time::default() },
                        show: if fetched {
                            show.to_owned()
                        } else {
                            String::new()
                        },
                        ..Item::default()
                    });
                }
                ledger.note_attempt(Attempt {
                    path: entry.to_owned(),
                    at: now,
                    result: result.to_owned(),
                    show: show.to_owned(),
                    ..Attempt::default()
                });
            });
        if let Err(error) = written {
            let entry = work.named(self.folder.join(Path::new(entry)));
            work.say(&format!(
                "could not record the {} attempt at {entry}: {error}",
                fact.name()
            ));
        }
        work.write_rows(fact, &self.folder, result == result::FOUND);
    }
}
