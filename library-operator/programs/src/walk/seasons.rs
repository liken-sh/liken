//! Which show a season is on each provider. Some providers have an anthology as one series, and
//! others as a show for each season. A person says so in the `season.nfo` of the season, and the
//! facts that ask about a season or an episode ask for that show.

use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;

use nfo::Show;
use volume::names::skip_name;

use super::listing::{self, Listing, name_of};
use super::names::season_of_a_folder;
use crate::catalog::fact::Fact;

const FILE: &str = "season.nfo";
/// What the name of a picture of the specials starts with. Another season has `season02-`.
pub const SPECIALS: &str = "season-specials-";

/// The show that a season is on each provider that its `season.nfo` names.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Shows(BTreeMap<String, Show>);

impl Shows {
    /// The id and the season to ask a provider for. The two go together: the first season of the
    /// provider's show is not the first season of the series.
    pub fn on(&self, provider: &str, id: &str, season: i64) -> (String, i64) {
        match self.0.get(provider) {
            Some(show) => (show.id.clone(), show.season),
            None => (id.to_owned(), season),
        }
    }

    /// The shows as one text, which an attempt keeps. An attempt with another one is open again.
    pub fn signature(&self) -> String {
        let shows = self
            .0
            .iter()
            .map(|(provider, show)| format!("{provider}:{}:{}", show.id, show.season));
        shows.collect::<Vec<_>>().join(",")
    }
}

/// A folder of a season.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct SeasonFolder {
    pub name: String,
    pub season: i64,
    pub shows: Shows,
    /// Why an element of its `season.nfo` names no show.
    pub skipped: Vec<String>,
}

/// The seasons of a series whose folder is listed.
pub(super) fn listed(
    series: &Path,
    listing: &Listing,
    ignored: &BTreeSet<String>,
) -> Result<Vec<SeasonFolder>, String> {
    let mut folders = Vec::new();
    for entry in &listing.entries {
        let name = &entry.name;
        if !entry.is_folder() || skip_name(name) || ignored.contains(name) {
            continue;
        }
        if let Some(season) = season_of_a_folder(name) {
            let (shows, skipped) = shows_in(&series.join(name), season)?;
            folders.push(SeasonFolder {
                name: name.clone(),
                season,
                shows,
                skipped,
            });
        }
    }
    Ok(folders)
}

fn shows_in(folder: &Path, season: i64) -> Result<(Shows, Vec<String>), String> {
    let document = listing::read(&folder.join(FILE)).map_err(|error| error.to_string())?;
    let (shows, skipped) = document
        .map(|document| nfo::read_season_shows(&document, season))
        .unwrap_or_default();
    Ok((Shows(shows), skipped))
}

/// The path of the `season.nfo` in a folder.
pub(super) fn file_in(folder: &str) -> String {
    format!("{folder}/{FILE}")
}

/// The shows of the folder that an episode is in. One that is no folder of a season has none.
pub fn of_folder(folder: &Path) -> Result<Shows, String> {
    match season_of_a_folder(&name_of(folder)) {
        Some(season) => Ok(shows_in(folder, season)?.0),
        None => Ok(Shows::default()),
    }
}

/// The shows of one season of a series. Of two folders for one season, such as `Season 2` and
/// `Season 02`, it is the first that names a show.
pub fn of_series(series: &Path, season: i64, ignored: &BTreeSet<String>) -> Result<Shows, String> {
    let listing = listing::list(series).map_err(|error| error.to_string())?;
    let of_the_season =
        |folder: &SeasonFolder| folder.season == season && !folder.shows.0.is_empty();
    let found = listed(series, &listing, ignored)?
        .into_iter()
        .find(of_the_season);
    Ok(found.map(|folder| folder.shows).unwrap_or_default())
}

/// The shows that the facts of one folder have to ask for, as their signatures.
#[derive(Clone, Debug, Default, PartialEq)]
pub(super) struct Signatures {
    /// Of the folder itself, for its episodes.
    pub folder: String,
    /// Of each season, for the pictures of seasons in the folder of a series.
    pub seasons: BTreeMap<i64, String>,
}

impl Signatures {
    pub fn of_a_series(folders: &[SeasonFolder]) -> Self {
        let mut seasons = BTreeMap::<i64, String>::new();
        for folder in folders {
            let held = seasons.entry(folder.season).or_default();
            if !folder.shows.0.is_empty() {
                *held = folder.shows.signature();
            }
        }
        Self {
            folder: String::new(),
            seasons,
        }
    }

    /// The signature for an entry in the ledger of a fact.
    pub fn of(&self, fact: Fact, entry: &str) -> &str {
        match fact {
            Fact::EpisodeThumb | Fact::Marks => &self.folder,
            Fact::SeasonPoster | Fact::SeasonBanner => season_of_a_picture(entry)
                .and_then(|season| self.seasons.get(&season))
                .map_or("", String::as_str),
            _ => "",
        }
    }
}

/// Whether the fact asks a provider about a season or an episode.
pub(super) fn asks_for_a_season(fact: Fact) -> bool {
    matches!(
        fact,
        Fact::EpisodeThumb | Fact::SeasonPoster | Fact::SeasonBanner | Fact::Marks
    )
}

/// The season in the name of a picture, such as `season02-poster.jpg`.
fn season_of_a_picture(name: &str) -> Option<i64> {
    if name.starts_with(SPECIALS) {
        return Some(0);
    }
    let (season, _) = name.strip_prefix("season")?.split_once('-')?;
    let is_number =
        matches!(season.len(), 1 | 2) && season.bytes().all(|digit| digit.is_ascii_digit());
    is_number.then(|| season.parse().ok()).flatten()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn series(files: &[(&str, &str)]) -> tempfile::TempDir {
        let root = tempfile::tempdir().unwrap();
        for (path, text) in files {
            let path = root.path().join(path);
            std::fs::create_dir_all(path.parent().unwrap()).unwrap();
            std::fs::write(path, text).unwrap();
        }
        root
    }

    fn show(elements: &str) -> String {
        format!("<season>{elements}</season>")
    }

    #[test]
    fn a_season_asks_for_the_show_that_its_file_names() {
        let root = series(&[
            ("Season 2/season.nfo", &show("<uniqueid>9</uniqueid>")),
            (
                "Season 02/season.nfo",
                &show(
                    r#"<showid type="tvmaze">7</showid><showid type="tmdb" season="1">225</showid>"#,
                ),
            ),
            (
                "Extras/season.nfo",
                &show(r#"<showid type="tmdb">1</showid>"#),
            ),
        ]);
        let of = |season| of_series(root.path(), season, &BTreeSet::new()).unwrap();

        assert_eq!(of(2).signature(), "tmdb:225:1,tvmaze:7:2");
        assert_eq!(of(2).on("tmdb", "800", 2), ("225".to_owned(), 1));
        assert_eq!(of(2).on("tvdb", "800", 2), ("800".to_owned(), 2));
        assert_eq!(
            (of(1), of_folder(&root.path().join("Extras")).unwrap()),
            (Shows::default(), Shows::default())
        );
        assert_eq!(of_folder(&root.path().join("Season 02")).unwrap(), of(2));
        let without = of_series(root.path(), 2, &BTreeSet::from(["Season 02".to_owned()])).unwrap();
        assert_eq!(without, Shows::default());
    }

    #[test]
    fn a_picture_is_of_the_season_in_its_name() {
        let signatures = Signatures {
            folder: "tmdb:1:1".to_owned(),
            seasons: BTreeMap::from([(0, "tmdb:9:0".to_owned()), (2, "tmdb:2:1".to_owned())]),
        };
        for (fact, entry, signature) in [
            (Fact::SeasonPoster, "season02-poster.jpg", "tmdb:2:1"),
            (Fact::SeasonBanner, "season-specials-banner.jpg", "tmdb:9:0"),
            (Fact::SeasonPoster, "season03-poster.jpg", ""),
            (Fact::SeasonPoster, "poster.jpg", ""),
            (Fact::EpisodeThumb, "Show S01E01.mkv", "tmdb:1:1"),
            (Fact::Poster, "season02-poster.jpg", ""),
        ] {
            assert_eq!(signatures.of(fact, entry), signature, "{fact:?} {entry}");
        }
    }
}
