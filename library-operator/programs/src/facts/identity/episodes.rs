//! Which of several series a folder is, by the names of its episodes.
//!
//! Many programs write the title of an episode after its number, as in
//! `Harbor Lights - S01E02 - The Keeper.mkv`.

use std::collections::BTreeMap;
use std::collections::btree_map::Entry;
use std::path::Path;

use volume::names::Kind;

use super::Work;
use super::name::plain;
use crate::providers::Failed;
use crate::providers::tmdb::{Episode, Tmdb};
use crate::walk::{names, series};

/// The most episodes that are compared. They are of one season, which is one request for each
/// series.
const MOST: usize = 12;

/// The fewest that have to match. One can be chance, such as an episode with the name "Pilot".
const FEWEST: usize = 2;

/// The number and the title of one episode, as the name of its file has them.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct Clue {
    pub season: i64,
    pub episode: i64,
    pub title: String,
}

/// The clues of the files in a folder, and none for a movie or a folder that can't be read.
pub(super) fn clues(work: &Work, folder: &Path) -> Vec<Clue> {
    if work.kind != Kind::Series {
        return Vec::new();
    }
    let files = series::episode_files(folder, &work.folders).unwrap_or_default();
    of_the_first_season(files.iter().filter_map(|file| clue(&file.name)).collect())
}

fn clue(name: &str) -> Option<Clue> {
    let name = names::strip_extension(name);
    let mark = names::episode_mark(name)?;
    let after = name[mark.place.end..].trim_start_matches([' ', '.', '_', '-']);
    let mut title = after.split(" - ").next().unwrap_or_default();
    while let Some(shorter) = without_tag(title) {
        title = shorter;
    }
    let title = title.trim();
    (!title.is_empty()).then(|| Clue {
        season: mark.season,
        episode: mark.episodes.first().copied().unwrap_or_default(),
        title: title.to_owned(),
    })
}

/// A title without a group in brackets or parentheses at its end, which is the quality or the
/// release group.
fn without_tag(title: &str) -> Option<&str> {
    let (open, close) = if title.ends_with(']') {
        ('[', ']')
    } else {
        ('(', ')')
    };
    let inside = title.strip_suffix(close)?;
    let after_the_last = inside.rfind(close).map_or(0, |place| place + 1);
    let start = after_the_last + inside[after_the_last..].find(open)?;
    Some(title[..start].trim_end_matches([' ', '\t', '\n', '\r', '\u{c}']))
}

/// The first season, without the specials where there is another one, because their names say the
/// least.
fn of_the_first_season(clues: Vec<Clue>) -> Vec<Clue> {
    let seasons = clues.iter().map(|clue| clue.season);
    let first = seasons
        .clone()
        .filter(|season| *season > 0)
        .min()
        .or_else(|| seasons.min());
    let mut of_it: Vec<Clue> = clues
        .iter()
        .filter(|clue| Some(clue.season) == first)
        .cloned()
        .collect();
    of_it.sort_by_key(|clue| clue.episode);
    of_it.truncate(MOST);
    of_it
}

/// Whether a series of TMDb has the episodes of the folder: two of them at least, and half.
pub(super) fn are_of(tmdb: &Tmdb, kind: Kind, id: i64, clues: &[Clue]) -> Result<bool, Failed> {
    if kind != Kind::Series || clues.is_empty() {
        return Ok(false);
    }
    let mut seasons: BTreeMap<i64, BTreeMap<i64, String>> = BTreeMap::new();
    let mut matches = 0;
    for clue in clues {
        let names = match seasons.entry(clue.season) {
            Entry::Occupied(asked) => asked.into_mut(),
            Entry::Vacant(season) => {
                let episodes = tmdb.season(id, clue.season)?;
                let name = |episode: &Episode| (episode.number, plain(&episode.name));
                season.insert(episodes.iter().map(name).collect())
            }
        };
        let wanted = plain(&clue.title);
        matches += usize::from(!wanted.is_empty() && names.get(&clue.episode) == Some(&wanted));
    }
    Ok(matches >= FEWEST && matches * 2 >= clues.len())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_title_of_an_episode_is_between_its_number_and_the_tags() {
        for (name, want) in [
            (
                "Harbor Lights - S01E02 - The Keeper.mkv",
                Some((1, 2, "The Keeper")),
            ),
            (
                "Harbor Lights - S01E02E03 - The Keeper [1080p][x265].mkv",
                Some((1, 2, "The Keeper")),
            ),
            (
                "Harbor Lights - S01E02 - The Keeper (1080p) - GROUP.mkv",
                Some((1, 2, "The Keeper")),
            ),
            ("harbor.lights.s02e10.Fog.mkv", Some((2, 10, "Fog"))),
            ("Harbor Lights - S01E02.mkv", None),
            ("Harbor Lights - S01E02 - [1080p].mkv", None),
            ("Harbor Lights.mkv", None),
        ] {
            let want = want.map(|(season, episode, title)| Clue {
                season,
                episode,
                title: title.to_owned(),
            });
            assert_eq!(clue(name), want, "{name}");
        }
    }

    #[test]
    fn the_first_season_is_compared_and_not_the_specials() {
        let clue = |season, episode| Clue {
            season,
            episode,
            title: "Fog".to_owned(),
        };
        let held = vec![clue(0, 1), clue(2, 2), clue(2, 1), clue(3, 1)];
        assert_eq!(of_the_first_season(held), [clue(2, 1), clue(2, 2)]);
        assert_eq!(of_the_first_season(vec![clue(0, 1)]), [clue(0, 1)]);
        assert_eq!(of_the_first_season(vec![]), []);
    }

    #[test]
    fn every_recorded_file_gives_the_same_clue() {
        for recorded in crate::facts::recorded::names().files {
            let want = (!recorded.title.is_empty()).then(|| Clue {
                season: recorded.season,
                episode: recorded.episode,
                title: recorded.title.clone(),
            });
            assert_eq!(clue(&recorded.name), want, "{:?}", recorded.name);
        }
    }
}
