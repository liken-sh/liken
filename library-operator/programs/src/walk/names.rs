//! What the name of a folder or a file says, in the forms of Jellyfin and the *arr programs: a
//! title, a year, a season and its episodes, the ids of providers, and the size of the picture.

use std::collections::BTreeMap;
use std::ops::Range;
use std::sync::LazyLock;

use nfo::case::{equal, lower};
use regex_lite::{Captures, Regex};

/// The extensions of the files that are videos.
pub const VIDEOS: [&str; 12] = [
    ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".webm", ".ts", ".m2ts", ".wmv", ".mpg", ".mpeg",
    ".flv",
];

// The patterns name only ASCII digits and spaces: [0-9] and not \d.
static YEAR: LazyLock<Regex> = LazyLock::new(|| pattern(r"\(([0-9]{4})\)|\[([0-9]{4})\]"));
// `ſ` is an `s` in another case, and the crate knows the cases of ASCII only.
static SEASON: LazyLock<Regex> =
    LazyLock::new(|| pattern(r"(?i)^[sſ]ea[sſ]on[\t\n\f\r ]*0*([0-9]+)$"));
static ID: LazyLock<Regex> =
    LazyLock::new(|| pattern(r"(?i)\[(tmdb|imdb|tvdb)id-([^\]\t\n\f\r ]+)\]"));
static EPISODE: LazyLock<Regex> = LazyLock::new(|| {
    pattern(
        r"(?i)[sſ]([0-9]{1,3})[ ._-]?e([0-9]{1,3})(?:(?:[ ._-]?e|-)([0-9]{1,3}))?|([0-9]{1,2})x([0-9]{1,3})",
    )
});

#[allow(
    clippy::unwrap_used,
    reason = "the patterns are constants, and a test uses each"
)]
fn pattern(text: &str) -> Regex {
    Regex::new(text).unwrap()
}

/// The words that end the title in the name of a release: a source, a codec, or a format.
const RELEASE: [&str; 42] = [
    "bluray",
    "brrip",
    "bdrip",
    "webrip",
    "web",
    "webdl",
    "hdtv",
    "dvdrip",
    "dvd",
    "remux",
    "hdrip",
    "cam",
    "hdcam",
    "bdremux",
    "uhd",
    "x264",
    "x265",
    "h264",
    "h265",
    "hevc",
    "avc",
    "xvid",
    "divx",
    "av1",
    "dts",
    "ac3",
    "aac",
    "ddp",
    "truehd",
    "atmos",
    "flac",
    "eac3",
    "hdr",
    "hdr10",
    "dv",
    "10bit",
    "8bit",
    "proper",
    "repack",
    "extended",
    "remastered",
    "imax",
];

/// The words that do so with a dash and the name of a group after them, as in `x264-GROUP`.
const RELEASE_OF_A_GROUP: [&str; 10] = [
    "x264", "x265", "h264", "h265", "hevc", "web", "webdl", "bluray", "bdrip", "hdtv",
];

/// The title and the year of a folder or a file. A year of 0 says that the name has none. A year
/// in parentheses or brackets wins. Otherwise the title ends at the first word of a release, and the
/// year is the last word before that which can be one.
pub fn title_and_year(name: &str) -> (String, i64) {
    let name = ID.replace_all(strip_extension(name), " ");
    let name = name.trim();
    if let Some(year) = YEAR.find(name) {
        let digits = year.as_str().trim_matches(['(', ')', '[', ']']);
        return (
            single_spaced(&name[..year.start()]),
            digits.parse().unwrap_or_default(),
        );
    }
    let words: Vec<&str> = name
        .split(['.', '_', ' '])
        .filter(|word| !word.is_empty())
        .collect();
    let title = words
        .iter()
        .position(|word| is_of_a_release(word))
        .unwrap_or(words.len());
    // The first word is never the year, so a film that is named for a year keeps its title.
    let year = (1..title)
        .rev()
        .find_map(|at| Some((at, release_year(words[at])?)));
    let (end, year) = year.unwrap_or((title, 0));
    (single_spaced(&words[..end].join(" ")), year)
}

fn is_of_a_release(word: &str) -> bool {
    let word = lower(word);
    let group = word
        .split_once('-')
        .is_some_and(|(codec, _)| RELEASE_OF_A_GROUP.contains(&codec));
    RELEASE.contains(&word.as_str()) || word == "unrated" || group || is_resolution(&word)
}

// Such as 720p or 1080i.
fn is_resolution(word: &str) -> bool {
    word.strip_suffix(['p', 'i']).is_some_and(|lines| {
        matches!(lines.len(), 3 | 4) && lines.bytes().all(|digit| digit.is_ascii_digit())
    })
}

/// Whether a film can have come out in this year.
pub fn is_plausible_year(year: i64) -> bool {
    (1900..=2099).contains(&year)
}

fn release_year(word: &str) -> Option<i64> {
    let year = word.parse().ok().filter(|year| is_plausible_year(*year))?;
    (word.len() == 4).then_some(year)
}

fn single_spaced(title: &str) -> String {
    title.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// The name without the extension of a video. The name of a folder has none and stays.
pub fn strip_extension(name: &str) -> &str {
    let extension = extension(name);
    if VIDEOS.contains(&lower(extension).as_str()) {
        return &name[..name.len() - extension.len()];
    }
    name
}

/// The last dot and what follows it, or nothing.
pub fn extension(name: &str) -> &str {
    let file = name.rfind('/').map_or(0, |at| at + 1);
    name[file..].rfind('.').map_or("", |at| &name[file + at..])
}

/// The ids of providers in a name, as in `[tmdbid-1001]`. The first of a provider counts.
pub fn provider_ids(name: &str) -> BTreeMap<String, String> {
    let mut ids = BTreeMap::new();
    for found in ID.captures_iter(name) {
        ids.entry(lower(&found[1]))
            .or_insert_with(|| found[2].to_owned());
    }
    ids
}

/// The number of the season of a folder. Specials are season 0, as in Jellyfin and Kodi.
pub fn season_of_a_folder(name: &str) -> Option<i64> {
    if equal(name.trim(), "specials") {
        return Some(0);
    }
    SEASON.captures(name).map(|found| number(&found[1]))
}

/// The digits as a number. A number that is too large is the largest one.
fn number(digits: &str) -> i64 {
    digits.parse().unwrap_or(i64::MAX)
}

/// What a name such as `s02e05`, `s02e05-e06`, or `2x05` says.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct EpisodeMark {
    pub season: i64,
    pub episodes: Vec<i64>,
    /// Where it is in the name.
    pub place: Range<usize>,
}

pub fn episode_mark(name: &str) -> Option<EpisodeMark> {
    let found = EPISODE.captures(name)?;
    let place = found.get(0)?.range();
    let of = |season: usize, episode: usize| {
        Some((
            number(found.get(season)?.as_str()),
            number(found.get(episode)?.as_str()),
        ))
    };
    let (season, episodes) = match of(1, 2) {
        Some((season, first)) => (season, episodes_from(name, first, &found)),
        None => of(4, 5).map(|(season, episode)| (season, vec![episode]))?,
    };
    Some(EpisodeMark {
        season,
        episodes,
        place,
    })
}

/// A file with more episodes than this is a pack, or its number is something else.
const MOST_EPISODES: i64 = 4;

/// The episodes of a range. The second number counts only where it ends the mark, comes after the
/// first, and makes a short range. Otherwise `s01e05-1080p` would have a hundred episodes.
fn episodes_from(name: &str, first: i64, found: &Captures) -> Vec<i64> {
    let last = found.get(3).filter(|last| {
        !name
            .as_bytes()
            .get(last.end())
            .is_some_and(u8::is_ascii_alphanumeric)
    });
    let last = last.map_or(first, |last| number(last.as_str()));
    if last <= first || last - first + 1 > MOST_EPISODES {
        return vec![first];
    }
    (first..=last).collect()
}

/// The width and the height of the picture that a name such as `1080p` stands for, and 0 for none.
pub fn picture_size(name: &str) -> (i64, i64) {
    let name = lower(name);
    let holds = |marks: &[&str]| marks.iter().any(|mark| name.contains(mark));
    if holds(&["2160p", "4k"]) {
        (3840, 2160)
    } else if holds(&["1080p", "1080i"]) {
        (1920, 1080)
    } else if holds(&["720p"]) {
        (1280, 720)
    } else if holds(&["480p"]) {
        (854, 480)
    } else {
        (0, 0)
    }
}

/// The container of a file, such as `mkv`, from its extension.
pub fn container_of(name: &str) -> String {
    lower(extension(name)).trim_start_matches('.').to_owned()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::identity::{folder_key, slug, sort_key};
    use serde::Deserialize;

    #[derive(Debug, Deserialize, PartialEq)]
    #[serde(rename_all = "camelCase")]
    struct Said {
        name: String,
        title: String,
        year: i64,
        ids: Option<BTreeMap<String, String>>,
        season: Option<i64>,
        marked_season: Option<i64>,
        episodes: Option<Vec<i64>>,
        width: i64,
        height: i64,
        container: String,
        sort_key: String,
        slug: String,
        #[serde(rename = "slugOf1982")]
        slug_of_1982: String,
        folder_key: String,
    }

    #[test]
    fn every_recorded_name_says_the_same() {
        let recorded: Vec<Said> =
            serde_json::from_str(include_str!("../../testdata/names/names.json")).unwrap();
        for said in recorded {
            let name = said.name.clone();
            let (title, year) = title_and_year(&name);
            let mark = episode_mark(&name);
            let (width, height) = picture_size(&name);
            let now = Said {
                title,
                year,
                ids: Some(provider_ids(&name)).filter(|ids| !ids.is_empty()),
                season: season_of_a_folder(&name),
                marked_season: mark.as_ref().map(|mark| mark.season),
                episodes: mark.map(|mark| mark.episodes),
                width,
                height,
                container: container_of(&name),
                sort_key: sort_key(&name).to_owned(),
                slug: slug(&name, 0),
                slug_of_1982: slug(&name, 1982),
                folder_key: folder_key(&name),
                name,
            };
            assert_eq!(now, said);
        }
    }

    #[test]
    fn a_mark_says_where_it_is() {
        assert_eq!(
            episode_mark("Show - s02e05-e06 - Harbor").map(|mark| mark.place),
            Some(7..17)
        );
        assert_eq!(episode_mark("Show"), None);
    }

    #[test]
    fn an_extension_is_of_the_file_and_not_of_its_folder() {
        for (path, found) in [
            ("a.b/c", ""),
            ("a.b/c.mkv", ".mkv"),
            (".nfo", ".nfo"),
            ("a.", "."),
        ] {
            assert_eq!(extension(path), found, "{path}");
        }
    }
}
