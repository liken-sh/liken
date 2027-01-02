//! The ratings of the titles and the episodes of the gap.
//!
//! Few episodes have an id at IMDb in their `.nfo` file. `title.episode` has the id of each episode
//! by its series, its season, and its number, so that file is read first where one is missing.

use std::collections::{HashMap, HashSet};
use std::path::Path;
use std::sync::Arc;
use std::time::SystemTime;

use sqlite_client::rusqlite::types::Value;
use volume::Time;

use super::{Rows, ids_at_imdb, time_or_none, took};
use crate::catalog::fact::Fact;
use crate::facts::Work;
use crate::facts::nfo::answer::Rating;
use crate::providers::imdb::{Datasets, TITLE_EPISODE, TITLE_RATINGS};

/// A title or an episode of the gap.
#[derive(Clone, Default)]
struct Target {
    /// Empty where nobody knows it.
    imdb: String,
    episode: Option<Episode>,
}

#[derive(Clone, Default)]
struct Episode {
    title: String,
    /// The file, relative to the root of the library. Empty for one that left the catalog.
    path: String,
    /// The id of its series at IMDb.
    series: String,
    season: i64,
    number: i64,
}

impl Episode {
    /// As the three columns of `title.episode` have it, with a slash between them.
    fn place(&self) -> String {
        format!("{}/{}/{}", self.series, self.season, self.number)
    }
}

/// One episode of the gap, and what the datasets have for it.
pub struct RatedEpisode {
    pub id: String,
    pub title: String,
    pub path: String,
    pub imdb: String,
    pub rating: Option<Rating>,
    /// When IMDb changed the file of the ratings.
    pub modified: Time,
}

#[derive(Default)]
pub struct Ratings {
    targets: HashMap<String, Target>,
    /// By the id at IMDb.
    ratings: HashMap<String, Rating>,
    modified: Option<SystemTime>,
}

impl Ratings {
    pub fn rating(&self, imdb: &str) -> Option<Rating> {
        self.ratings.get(imdb).copied()
    }

    pub fn modified(&self) -> Time {
        time_or_none(self.modified)
    }

    pub fn episode(&self, id: &str) -> Option<RatedEpisode> {
        let target = self.targets.get(id)?;
        let episode = target.episode.as_ref()?;
        Some(RatedEpisode {
            id: id.to_owned(),
            title: episode.title.clone(),
            path: episode.path.clone(),
            imdb: target.imdb.clone(),
            rating: self.rating(&target.imdb),
            modified: self.modified(),
        })
    }

    fn unplaced(&mut self) -> impl Iterator<Item = (&mut String, &Episode)> {
        self.targets.values_mut().filter_map(|target| {
            let episode = target
                .episode
                .as_ref()
                .filter(|episode| !episode.series.is_empty())?;
            target
                .imdb
                .is_empty()
                .then_some((&mut target.imdb, episode))
        })
    }

    fn read_places(&mut self, work: &Work, datasets: &Datasets) -> Result<(), String> {
        let series: HashSet<Vec<u8>> = self
            .unplaced()
            .map(|(_, episode)| episode.series.clone().into_bytes())
            .collect();
        if series.is_empty() {
            return Ok(());
        }
        let wanted: HashSet<Vec<u8>> = self
            .unplaced()
            .map(|(_, episode)| episode.place().into_bytes())
            .collect();
        let began = work.clock.running();
        let (mut places, mut place) = (HashMap::new(), Vec::new());
        datasets.read(TITLE_EPISODE, &mut |row| {
            let of = row.cell(1);
            if !series.contains(of) {
                return;
            }
            place.clear();
            place.extend_from_slice(of);
            for column in [2, 3] {
                place.push(b'/');
                place.extend_from_slice(row.cell(column));
            }
            if wanted.contains(&place) {
                places.insert(place.clone(), row.text(0).into_owned());
            }
        })?;
        let mut found = 0;
        for (imdb, episode) in self.unplaced() {
            if let Some(id) = places
                .get(episode.place().as_bytes())
                .filter(|id| !id.is_empty())
            {
                imdb.clone_from(id);
                found += 1;
            }
        }
        work.say(&format!(
            "read {TITLE_EPISODE} in {} and found the IMDb id of {found} episodes",
            took(work, began)
        ));
        Ok(())
    }

    fn read_ratings(&mut self, work: &Work, datasets: &Datasets) -> Result<(), String> {
        let ids = self
            .targets
            .values()
            .filter(|target| !target.imdb.is_empty());
        let wanted: HashSet<Vec<u8>> = ids.map(|target| target.imdb.clone().into_bytes()).collect();
        if wanted.is_empty() {
            return Ok(());
        }
        let began = work.clock.running();
        let ratings = &mut self.ratings;
        self.modified = datasets.read(TITLE_RATINGS, &mut |row| {
            if wanted.contains(row.cell(0))
                && let Ok(value) = row.text(1).parse()
            {
                let votes = row.text(2).parse().unwrap_or(0);
                ratings.insert(row.text(0).into_owned(), Rating { value, votes });
            }
        })?;
        work.say(&format!(
            "read {TITLE_RATINGS} in {} and kept {} of the {} ratings the gap asks for",
            took(work, began),
            self.ratings.len(),
            wanted.len()
        ));
        Ok(())
    }
}

/// The id that an earlier run wrote into the ledger of an episode.
fn id_in_the_ledger(work: &Work, path: &str) -> String {
    let video = work.folder(path);
    let (folder, file) = (
        video.parent().unwrap_or(Path::new("")),
        video.file_name().unwrap_or_default(),
    );
    let ledger = volume::read_ledger(folder, Fact::RatingImdb.name()).unwrap_or_default();
    let item = ledger.item_at(&file.to_string_lossy());
    item.and_then(|item| item.id.get("imdb"))
        .cloned()
        .unwrap_or_default()
}

fn episodes_of(
    work: &Work,
    targets: &mut HashMap<String, Target>,
    ids: &HashMap<String, String>,
) -> Result<(), String> {
    let read = work.catalog.read(|connection| {
        let mut statement = connection.prepare_cached(
            "SELECT id, path, title, series, season, episode FROM episodes WHERE library = ?",
        )?;
        let mut rows = statement.query([&work.library])?;
        while let Some(row) = rows.next()? {
            let id: String = row.get(0)?;
            let Some(target) = targets.get_mut(&id) else {
                continue;
            };
            let series: String = row.get(3)?;
            // A column without a number is a 0.
            let number = |column| match row.get(column) {
                Ok(Value::Integer(number)) => number,
                _ => 0,
            };
            target.episode = Some(Episode {
                path: row.get(1)?,
                title: row.get(2)?,
                series: ids.get(&series).cloned().unwrap_or_default(),
                season: number(4),
                number: number(5),
            });
        }
        Ok(())
    });
    read.map_err(|error| format!("reading the episodes of {}: {error}", work.library))
}

#[cfg(test)]
impl Ratings {
    pub fn of_an_episode(
        modified: SystemTime,
        id: &str,
        (title, path, imdb): (&str, &str, &str),
        rating: Option<Rating>,
    ) -> Self {
        let episode = Episode {
            title: title.to_owned(),
            path: path.to_owned(),
            ..Episode::default()
        };
        let target = Target {
            imdb: imdb.to_owned(),
            episode: Some(episode),
        };
        Self {
            targets: HashMap::from([(id.to_owned(), target)]),
            ratings: rating
                .map(|rating| (imdb.to_owned(), rating))
                .into_iter()
                .collect(),
            modified: Some(modified),
        }
    }
}

impl Rows for Ratings {
    const FACT: Fact = Fact::RatingImdb;
    const LEAVES: &'static str = "rating.imdb gap";

    fn wanted(work: &Work, ids: &[String]) -> Result<Self, String> {
        if ids.is_empty() {
            return Ok(Self::default());
        }
        let at_imdb = ids_at_imdb(work)?;
        let target = |id: &String| {
            let target = Target {
                imdb: at_imdb.get(id).cloned().unwrap_or_default(),
                episode: None,
            };
            (id.clone(), target)
        };
        let mut targets: HashMap<String, Target> = ids.iter().map(target).collect();
        episodes_of(work, &mut targets, &at_imdb)?;
        for target in targets.values_mut().filter(|target| target.imdb.is_empty()) {
            if let Some(episode) = target
                .episode
                .as_ref()
                .filter(|episode| !episode.path.is_empty())
            {
                target.imdb = id_in_the_ledger(work, &episode.path);
            }
        }
        Ok(Self {
            targets,
            ..Self::default()
        })
    }

    fn is_empty(&self) -> bool {
        self.targets.is_empty()
    }

    fn covers(&self, id: &str) -> bool {
        self.targets.contains_key(id)
    }

    fn read(&mut self, work: &Arc<Work>, datasets: &Datasets) -> Result<(), String> {
        self.read_places(work, datasets)?;
        self.read_ratings(work, datasets)
    }

    fn add(&mut self, other: Self) {
        self.targets.extend(other.targets);
        self.ratings.extend(other.ratings);
        self.modified = other.modified.or(self.modified);
    }
}
