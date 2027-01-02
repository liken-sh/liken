//! The rating of an episode, which goes into the episode's own `.nfo` file. Its ledger is the one
//! of the folder that the episode is in, with an entry for each file.

use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::sync::Arc;

use volume::ledger::{self, Attempt};

use super::answer::{Answer, Rating};
use super::group;
use super::title::{Filled, names_of};
use crate::catalog::fact::{Fact, result};
use crate::catalog::items::{CastMember, EpisodeBody, json};
use crate::catalog::table::Statement;
use crate::catalog::titles::AttemptRow;
use crate::cells;
use crate::facts::Work;
use crate::facts::imdb::{self, RatedEpisode};
use crate::opaque::opaque_id;

const FACT: Fact = Fact::RatingImdb;

/// The `.nfo` file beside a video.
fn nfo_beside(video: &Path) -> PathBuf {
    let name = video.file_name().unwrap_or_default().to_string_lossy();
    let extension = volume::names::extension(&name);
    video.with_file_name(format!("{}.nfo", &name[..name.len() - extension.len()]))
}

struct Filling<'a> {
    work: &'a Arc<Work>,
    episode: &'a RatedEpisode,
    folder: PathBuf,
    /// The name of the video, which is the entry in the ledger.
    file: String,
    path: PathBuf,
}

/// Fills one episode of the gap. It is left for the next run where the datasets could not be read.
pub fn fill(work: &Arc<Work>, id: &str) -> Filled {
    let Some(episode) = imdb::episode(work, id)
        .filter(|episode| !episode.path.is_empty() && work.in_scope(&episode.path))
    else {
        return Filled::LEFT;
    };
    let video = work.folder(&episode.path);
    let filling = Filling {
        work,
        episode: &episode,
        folder: video.parent().unwrap_or(&work.root).to_owned(),
        file: video
            .file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .into_owned(),
        path: nfo_beside(&video),
    };
    filling.fill()
}

impl Filling<'_> {
    fn document(&self, held: Option<&[u8]>) -> Vec<u8> {
        match held.filter(|held| nfo::has_root_element(held)) {
            Some(held) => held.to_owned(),
            None => nfo::minimal(nfo::ROOT_EPISODE, &self.episode.title),
        }
    }

    fn end(&self, result: &'static str) -> Filled {
        self.record(result, None);
        Filled::with(result)
    }

    fn failed(&self, did: &str, error: impl std::fmt::Display) -> Filled {
        self.work.say(&format!(
            "could not {did} the {} of {}: {error}",
            FACT.name(),
            opaque_id(&self.episode.id)
        ));
        self.end(result::ERROR)
    }

    fn fill(&self) -> Filled {
        let (fact, id) = (FACT.name(), opaque_id(&self.episode.id));
        let document = match fs::read(&self.path) {
            Ok(document) => self.document(Some(&document)),
            Err(error) if error.kind() == ErrorKind::NotFound => self.document(None),
            Err(error) => {
                self.work
                    .say(&format!("could not read the .nfo file of {id}: {error}"));
                return self.end(result::ERROR);
            }
        };
        match group::held_by_another(&self.folder, FACT, &self.file, &document) {
            Ok(false) => (),
            Ok(true) => {
                self.work.say(&format!(
                    "another writer holds the {fact} of {id}, so this run left it"
                ));
                return self.end(result::FIGHT);
            }
            Err(error) => return self.failed("read", error),
        }
        let Some(rating) = self.episode.rating else {
            return self.end(result::NOTHING);
        };
        let (document, wrote) = match self.edit(rating) {
            Ok(edited) => edited,
            Err(error) => return self.failed("write", error),
        };
        let hash = group::group_of(FACT).and_then(|group| {
            nfo::group_hash(&document, &group).map_err(|error| error.to_string())
        });
        let hash = match hash {
            Ok(hash) => hash.unwrap_or_default(),
            Err(error) => return self.failed("read back", error),
        };
        self.work.say(&if wrote {
            format!("wrote the {fact} of {id} from imdb")
        } else {
            format!("the .nfo file of {id} already holds the {fact} from imdb")
        });
        self.record(result::FOUND, Some((hash, rating)));
        Filled {
            result: Some(result::FOUND),
            wrote,
        }
    }

    /// Returns what the file holds now, and whether it changed.
    fn edit(&self, rating: Rating) -> Result<(Vec<u8>, bool), String> {
        let group = group::group_of(FACT)?;
        let answer = Answer {
            rating: Some(rating),
            ..Answer::default()
        };
        let mut unchanged = None;
        let held = self.work.volume.update(&self.path, |fresh| {
            let document = self.document(fresh);
            unchanged = None;
            if !group::needs_write(FACT, &document, &answer) {
                unchanged = Some(document);
                return Ok(None);
            }
            let elements = group::elements_of(FACT, &answer);
            nfo::edit_group(&document, &group, &elements)
                .map(Some)
                .map_err(volume::Error::other)
        });
        let held = held.map_err(|error| error.to_string())?;
        Ok(match unchanged {
            Some(document) => (document, false),
            None => (held.unwrap_or_default(), true),
        })
    }

    /// Notes the attempt and what was written, in one write. The entry keeps the id at IMDb, so a
    /// later run does not read `title.episode` again for this episode.
    fn record(&self, result: &'static str, written: Option<(String, Rating)>) {
        let (work, episode) = (self.work, self.episode);
        work.count(FACT, result);
        let now = work.now();
        let names = names_of(if result == result::FOUND {
            &["imdb"]
        } else {
            &[]
        });
        let noted = work
            .volume
            .update_ledger(&self.folder, FACT.name(), |ledger| {
                let mut item = ledger.item_at(&self.file).cloned().unwrap_or_default();
                item.path = self.file.clone();
                if !episode.imdb.is_empty() {
                    item.id = volume::Ids::from([("imdb", episode.imdb.as_str())]);
                }
                if let Some((hash, rating)) = written.as_ref().filter(|(hash, _)| !hash.is_empty())
                {
                    item.provider = names.clone();
                    item.wrote = hash.clone();
                    item.written = now;
                    item.rating = Some(ledger::Rating {
                        value: rating.value,
                        votes: rating.votes,
                    });
                }
                if !item.id.is_empty() || !item.wrote.is_empty() {
                    ledger.note_item(item);
                }
                ledger.note_attempt(Attempt {
                    path: self.file.clone(),
                    at: now,
                    result: result.to_owned(),
                    provider: names.clone(),
                    dataset_modified: episode.modified,
                    ..Attempt::default()
                });
            });
        let (fact, id) = (FACT.name(), opaque_id(&episode.id));
        if let Err(error) = noted {
            work.say(&format!(
                "could not record the {fact} attempt at {id}: {error}"
            ));
        }
        if result == result::FOUND
            && let Err(error) = self.write_body()
        {
            work.say(&format!("could not write the {fact} rows of {id}: {error}"));
        }
        self.write_attempt();
    }

    /// Writes the columns of this episode alone. The rows of the series' folder would need a read
    /// of every episode, for each one.
    fn write_body(&self) -> Result<(), String> {
        let document = fs::read(&self.path).map_err(|error| error.to_string())?;
        let episodes = nfo::read_episodes(&document).map_err(|error| error.to_string())?;
        let Some(read) = episodes.into_iter().next() else {
            return Ok(());
        };
        let answered = nfo::fact_list(&read.answered);
        let cast = read
            .cast
            .into_iter()
            .map(|actor| CastMember {
                name: actor.name,
                role: actor.role,
            })
            .collect();
        let body = EpisodeBody {
            plot: read.plot,
            directors: read.directors,
            writers: read.writers,
            cast,
            provider_ids: read.ids,
            ratings: read.ratings,
        };
        // The card of an episode shows no rating of the content, and no tagline.
        let written = self.work.catalog.apply(&[Statement::new(
            "UPDATE episodes SET body = ?, nfo_facts = ?, content_rating = '', tagline = '' WHERE library = ? AND id = ?",
            cells![json(&body), answered, self.work.library.clone(), self.episode.id.clone()],
        )]);
        written.map(drop).map_err(|error| error.to_string())
    }

    fn write_attempt(&self) {
        let (work, fact) = (self.work, FACT.name());
        let ledger = match volume::read_ledger(&self.folder, fact) {
            Ok(ledger) => ledger,
            Err(error) => {
                let folder = work.named(&self.folder);
                return work.say(&format!(
                    "could not read the {fact} ledger at {folder}: {error}"
                ));
            }
        };
        let attempts = ledger
            .attempts
            .iter()
            .filter(|attempt| attempt.path == self.file);
        let rows: Vec<AttemptRow> = attempts
            .map(|attempt| AttemptRow {
                item: self.episode.id.clone(),
                fact: fact.to_owned(),
                at: attempt.at.unix(),
                result: attempt.result.clone(),
                provider: attempt.provider.join(","),
                dataset_modified: match attempt.dataset_modified {
                    time if time.is_zero() => 0,
                    time => time.unix(),
                },
            })
            .collect();
        if let Err(error) = work.write_attempts(&rows) {
            let id = opaque_id(&self.episode.id);
            work.say(&format!(
                "could not write the {fact} attempt row of {id}: {error}"
            ));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_file_is_beside_the_video() {
        for (video, file) in [
            ("a/Winter S01E01.mkv", "a/Winter S01E01.nfo"),
            ("a/b.c/d", "a/b.c/d.nfo"),
        ] {
            assert_eq!(nfo_beside(Path::new(video)), Path::new(file));
        }
    }
}
