//! The read of the folder of a series and of its seasons.

use std::collections::{BTreeMap, BTreeSet};
use std::path::{Path, PathBuf};

use volume::Kind;
use volume::names::extras_folder_name;

use super::classes::{Place, class_of, without_extension};
use super::ledgers::Folder;
use super::listing::{self, name_of};
use super::names::{
    episode_mark, provider_ids, season_of_a_folder, strip_extension, title_and_year,
};
use super::pictures::{beside_a_title, beside_an_episode};
use super::reading::{Arrived, Reading, earlier};
use super::seasons::{self, Signatures};
use super::{Folders, titles};
use crate::catalog::files::FileItem;
use crate::catalog::identity::{Scope, episode_id, folder_key, item_id, slug, sort_key};
use crate::catalog::items::{EpisodeBody, EpisodeRow, Header, SeriesBody, SeriesRow, aliases_of};
use crate::themes::score::Subject;

const FILE: &str = "tvshow.nfo";

/// A video with one episode or several.
#[derive(Clone, Debug, PartialEq)]
pub struct EpisodeFile {
    /// The folder of the season, or that of the series.
    pub folder: PathBuf,
    pub name: String,
}

/// The videos in the folder of a series and in those of its seasons. A folder of extras is only one
/// when it has a video, as in the walk of its files.
pub fn episode_files(series: &Path, folders: &Folders) -> Result<Vec<EpisodeFile>, String> {
    let mut reading = Reading::of(folders);
    let files = reading.episode_files(series);
    if reading.rows.read_error {
        Err("could not read each folder of the series".to_owned())
    } else {
        Ok(files)
    }
}

/// The names in one folder that the episodes of its videos lead to.
#[derive(Default)]
struct Episodes {
    /// The episodes of each video, by its name without the extension.
    by_base: BTreeMap<String, Vec<String>>,
    /// The first episode of each video, by its name.
    by_name: BTreeMap<String, String>,
}

impl Episodes {
    /// The items of another file in the folder: the episodes of the video whose name it starts with,
    /// or the series.
    fn items_of(&self, name: &str, series: &str) -> Vec<String> {
        let base = without_extension(name);
        let videos = self
            .by_base
            .iter()
            .filter(|(video, _)| !video.is_empty() && base.starts_with(video.as_str()));
        videos
            .max_by_key(|(video, _)| video.len())
            .map_or_else(|| vec![series.to_owned()], |(_, items)| items.clone())
    }
}

impl Reading<'_> {
    pub(super) fn series(&mut self, folder: &Path) {
        let name = name_of(folder);
        let Ok(document) = listing::read(&folder.join(FILE)) else {
            // Without its identity, a title would have a second id.
            self.rows.read_error = true;
            return;
        };
        let read = document
            .as_deref()
            .and_then(|document| nfo::read_series(document).ok())
            .filter(|series| !series.title.is_empty());
        let is_from_the_file = read.is_some();
        let mut series = read.unwrap_or_default();
        let by_name = provider_ids(&name);
        let is_identified = if is_from_the_file {
            series.ids = titles::with_ids_of_the_name(series.ids, by_name);
            true
        } else {
            let (title, year) = title_and_year(&name);
            series.title = title;
            (series.year, series.released, series.ids) = (year, titles::released_in(year), by_name);
            year > 0 || !series.ids.is_empty()
        };
        let title = if is_identified && !series.title.is_empty() {
            series.title.clone()
        } else {
            name.clone()
        };

        let key = folder_key(&name);
        let id = item_id(Scope::Series, &series.ids, &key);
        let listing = self.list(folder);
        let (art, arts) = beside_a_title(&listing);
        let place = |picture: &str| self.folders.relative(&folder.join(picture));
        let mut header = Header {
            id: id.clone(),
            kind: Kind::Series.name().to_owned(),
            path: self.folders.relative(folder),
            sort_key: sort_key(&title).to_owned(),
            slug: slug(&title, series.year),
            title: title.clone(),
            released: series.released.clone(),
            added: 0,
            art: art.map(place).unwrap_or_default(),
            arts: arts.into_iter().map(place).collect(),
            duration: 0,
            nfo_facts: nfo::fact_list(&series.answered),
        };
        self.subjects.push(Subject {
            item: id.clone(),
            kind: "series",
            title: title.clone(),
            plot: series.plot.clone(),
            tagline: series.tagline.clone(),
            released: series.released.clone(),
            genres: series.genres.clone(),
            tags: titles::tags(&series.tags),
            imdb_votes: series.imdb_votes,
            ..Subject::default()
        });
        self.rows
            .genres
            .extend(crate::catalog::titles::genre_rows(&id, &series.genres));
        self.rows
            .aliases
            .extend(aliases_of(Scope::Series, &series.ids, &key, &id));

        let seasons = seasons::listed(folder, &listing, &self.folders.ignore);
        let seasons = self.or_note(seasons);
        for season in &seasons {
            let file = format!("{}/{}", header.path, seasons::file_in(&season.name));
            let skipped = season
                .skipped
                .iter()
                .map(|reason| (file.clone(), reason.clone()));
            self.rows.reopened.skipped_shows.extend(skipped);
        }
        let alternates = self.ledgers(&Folder {
            shows: Signatures::of_a_series(&seasons),
            nfo_is_empty: titles::holds_no_answer(&header.nfo_facts, document.as_deref()),
            has_no_id: series.ids.is_empty(),
            ..Folder::of_a_title(folder, &id)
        });
        self.count_title(folder, is_identified);

        let episodes = self.episodes(folder, &id);
        header.added = self
            .rows
            .episodes
            .iter()
            .fold(0, |added, episode| earlier(added, episode.header.added));
        self.files_of_a_series(folder, &id, &episodes, &seasons);
        self.rows.series.push(SeriesRow {
            body: SeriesBody {
                plot: series.plot,
                tagline: series.tagline,
                cast: titles::cast(series.cast),
                creators: series.creators,
                studios: series.studios,
                genres: series.genres,
                alternate_titles: titles::other_titles(alternates, &title),
                provider_ids: series.ids,
                country: series.country,
                content_rating: series.content_rating,
                ratings: titles::ratings(series.ratings),
            },
            header,
        });
        self.sweep(folder);
    }

    fn episode_files(&mut self, series: &Path) -> Vec<EpisodeFile> {
        let in_folder = |folder: &Path, names: Vec<String>| {
            names
                .into_iter()
                .map(|name| EpisodeFile {
                    folder: folder.to_owned(),
                    name,
                })
                .collect::<Vec<_>>()
        };
        let mut files = in_folder(series, self.videos(series));
        for name in self.folders_below(series) {
            if extras_folder_name(&name).is_none() {
                let season = series.join(&name);
                files.extend(in_folder(&season, self.videos(&season)));
            }
        }
        files
    }

    fn folders_below(&mut self, folder: &Path) -> Vec<String> {
        let listing = self.list(folder);
        let folders = listing
            .entries
            .iter()
            .filter(|entry| entry.is_folder() && !self.folders.skips(&entry.name));
        folders.map(|entry| entry.name.clone()).collect()
    }

    /// The rows of every episode. It returns the episodes by their folder.
    fn episodes(&mut self, folder: &Path, series: &str) -> BTreeMap<PathBuf, Episodes> {
        let files = self.episode_files(folder);
        let mut episodes = BTreeMap::<PathBuf, Episodes>::new();
        for of_a_folder in files.chunk_by(|one, next| one.folder == next.folder) {
            let folder = &of_a_folder[0].folder;
            let names: Vec<String> = of_a_folder.iter().map(|file| file.name.clone()).collect();
            let arrivals = self.arrivals(folder, &names);
            for name in names {
                let arrived = arrivals.get(&name).copied().unwrap_or_default();
                let ids = self.episode(folder, &name, series, arrived);
                if let Some(first) = ids.first() {
                    let held = episodes.entry(folder.clone()).or_default();
                    held.by_name.insert(name.clone(), first.clone());
                    held.by_base
                        .insert(without_extension(&name).to_owned(), ids);
                }
            }
        }
        episodes
    }

    /// The rows of one video with episodes. It returns their ids.
    fn episode(
        &mut self,
        folder: &Path,
        name: &str,
        series: &str,
        arrived: Arrived,
    ) -> Vec<String> {
        let Ok(document) = listing::read(&folder.join(format!("{}.nfo", strip_extension(name))))
        else {
            self.rows.read_error = true;
            return Vec::new();
        };
        let blocks = document
            .and_then(|document| nfo::read_episodes(&document).ok())
            .unwrap_or_default();
        let parts = episodes_in(folder, name, blocks);
        let count = parts.len() as i64;
        let stream = parts
            .first()
            .map(|first| first.stream.clone())
            .filter(nfo::Stream::present);
        let picture = beside_an_episode(folder, name);
        let picture = self
            .or_note(picture)
            .map(|picture| self.folders.relative(&folder.join(picture)));
        let path = self.folders.relative(&folder.join(name));

        let mut links = Vec::new();
        let mut rows = Vec::new();
        for (part, episode) in (1..).zip(parts) {
            if episode.episode <= 0 {
                continue;
            }
            let id = episode_id(series, episode.season, episode.episode);
            let title = if episode.title.is_empty() {
                format!("S{:02}E{:02}", episode.season, episode.episode)
            } else {
                episode.title
            };
            self.subjects.push(Subject {
                item: id.clone(),
                kind: "episodes",
                title: title.clone(),
                plot: episode.plot.clone(),
                released: episode.released.clone(),
                ..Subject::default()
            });
            self.rows
                .aliases
                .extend(aliases_of(Scope::Episode, &episode.ids, "", &id));
            links.push(FileItem {
                item: id.clone(),
                part,
                parts: count,
            });
            rows.push(EpisodeRow {
                header: Header {
                    id,
                    kind: Kind::Series.name().to_owned(),
                    path: path.clone(),
                    sort_key: sort_key(&title).to_owned(),
                    slug: slug(&title, 0),
                    title,
                    released: episode.released,
                    added: arrived.added,
                    art: picture.clone().unwrap_or_default(),
                    arts: picture.clone().into_iter().collect(),
                    duration: episode.duration,
                    nfo_facts: nfo::fact_list(&episode.answered),
                },
                body: EpisodeBody {
                    plot: episode.plot,
                    directors: episode.directors,
                    writers: episode.writers,
                    cast: titles::cast(episode.cast),
                    provider_ids: episode.ids,
                    ratings: titles::ratings(episode.ratings),
                },
                series: series.to_owned(),
                season: episode.season,
                episode: episode.episode,
            });
        }
        let ids: Vec<String> = links.iter().map(|link| link.item.clone()).collect();
        if ids.is_empty() {
            return ids;
        }
        let place = Place {
            season: true,
            ..Place::title(Kind::Series)
        };
        if let Some(mut file) = self.file(folder, name, class_of(name, place), place, stream) {
            if file.duration_ms > 0 {
                // Nothing says how long each episode of a file is, so each has the same part of it.
                let each = file.duration_ms / 1000 / count;
                rows.iter_mut().for_each(|row| row.header.duration = each);
            }
            file.arrived = arrived.noted;
            file.items = links;
            self.rows.files.push(file);
        }
        self.rows.episodes.extend(rows);
        ids
    }

    fn files_of_a_series(
        &mut self,
        folder: &Path,
        series: &str,
        episodes: &BTreeMap<PathBuf, Episodes>,
        seasons: &[seasons::SeasonFolder],
    ) {
        let held = |folder: &Path| -> BTreeSet<String> {
            episodes
                .get(folder)
                .map(|episodes| episodes.by_name.keys().cloned().collect())
                .unwrap_or_default()
        };
        let below = self.files(folder, Place::title(Kind::Series), &held(folder), &|_| {
            vec![series.to_owned()]
        });
        let none = Episodes::default();
        for name in below
            .into_iter()
            .filter(|name| !self.folders.ignore.contains(name))
            .collect::<Vec<_>>()
        {
            let season = folder.join(&name);
            let extras = extras_folder_name(&name);
            let place = Place {
                season: extras.is_none(),
                extras,
                ..Place::title(Kind::Series)
            };
            let own = episodes.get(&season).unwrap_or(&none);
            self.files(&season, place, &held(&season), &|file| {
                own.items_of(file, series)
            });
            let shows = seasons
                .iter()
                .find(|season| season.name == name)
                .map(|season| season.shows.signature());
            self.ledgers(&Folder {
                items: Some(&own.by_name),
                shows: Signatures {
                    folder: shows.unwrap_or_default(),
                    ..Signatures::default()
                },
                ..Folder::of_a_title(&season, series)
            });
        }
    }
}

/// The episodes of a video. The name of the file says how many there are and which, and its `.nfo`
/// file has a block for each. Where the two differ about the first, the `.nfo` file is right,
/// because a person or a program wrote it for this file.
///
/// An episode without a block has only the details of the file, and never the title of another one.
fn episodes_in(folder: &Path, name: &str, mut blocks: Vec<nfo::Episode>) -> Vec<nfo::Episode> {
    // A block without a number keeps its place, so they are only put in order when each has one.
    if blocks.iter().all(|block| block.episode != 0) {
        blocks.sort_by_key(|block| block.episode);
    }
    let first = blocks.first().cloned().unwrap_or_default();
    let mark = episode_mark(name);
    let season = match first.season {
        0 => season_of_a_folder(&name_of(folder))
            .or(mark.as_ref().map(|mark| mark.season))
            .unwrap_or(0),
        season => season,
    };
    let mut numbers = mark.map_or_else(|| vec![first.episode], |mark| mark.episodes);
    if first.episode != 0
        && !numbers.contains(&first.episode)
        && let Some(number) = numbers.first_mut()
    {
        *number = first.episode;
    }
    let block_of = |at: usize, number: i64| {
        let named = blocks
            .iter()
            .find(|block| number != 0 && block.episode == number);
        named
            .or_else(|| blocks.get(at).filter(|block| block.episode == 0))
            .cloned()
            .unwrap_or_else(|| nfo::Episode {
                stream: first.stream.clone(),
                duration: first.stream.seconds(),
                ..nfo::Episode::default()
            })
    };
    let episodes = numbers.iter().enumerate();
    episodes
        .map(|(at, number)| nfo::Episode {
            season,
            episode: *number,
            ..block_of(at, *number)
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_name_and_the_blocks_say_together_which_episodes_a_video_has() {
        let block = |episode, title: &str| nfo::Episode {
            episode,
            title: title.to_owned(),
            ..Default::default()
        };
        let of = |folder: &str, name: &str, blocks: Vec<nfo::Episode>| -> Vec<(i64, i64, String)> {
            let episodes = episodes_in(Path::new(folder), name, blocks);
            episodes
                .into_iter()
                .map(|episode| (episode.season, episode.episode, episode.title))
                .collect()
        };
        let said = |season, episode, title: &str| (season, episode, title.to_owned());

        assert_eq!(
            of("Season 4", "Show s04e10-e11.mkv", vec![]),
            [said(4, 10, ""), said(4, 11, "")]
        );
        assert_eq!(
            of(
                "Season 4",
                "Show s04e10-e11.mkv",
                vec![block(11, "Later"), block(10, "First")]
            ),
            [said(4, 10, "First"), said(4, 11, "Later")]
        );
        assert_eq!(
            of("Season 4", "Show s04e10-e11.mkv", vec![block(10, "First")]),
            [said(4, 10, "First"), said(4, 11, "")]
        );
        assert_eq!(
            of(
                "Season 4",
                "Show s04e10-e11.mkv",
                vec![block(0, "First"), block(0, "Later")]
            ),
            [said(4, 10, "First"), said(4, 11, "Later")]
        );
        assert_eq!(
            of("Show", "Show s02e05.mkv", vec![block(7, "Moved")]),
            [said(2, 7, "Moved")]
        );
        assert_eq!(of("Specials", "Show s02e05.mkv", vec![]), [said(0, 5, "")]);
        assert_eq!(of("Show", "A Pilot.mkv", vec![]), [said(0, 0, "")]);
    }
}
