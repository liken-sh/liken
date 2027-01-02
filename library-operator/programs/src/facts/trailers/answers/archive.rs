//! The Internet Archive finds the items of its collection of trailers by words. People name the
//! items, so a name has more words than the title, and some items are whole films.

use std::sync::LazyLock;
use std::thread;
use std::time::Duration;

use regex_lite::Regex;
use volume::ledger::Trailer;

use super::{Asked, scored};
use crate::facts::SELF;
use crate::facts::trailers::list::File;
use crate::facts::trailers::names::{self, Kind, folded, pattern};
use crate::facts::trailers::score::Match;
use crate::providers::Failed;
use crate::providers::archive::{Archive, BLOCK, Item, ItemFile};

/// A longer video is a whole film.
const LONGEST: Duration = Duration::from_secs(8 * 60);

/// An item that can be a trailer.
struct Candidate {
    trailer: Trailer,
    /// Whether its name says what it is. The files of the others say whether it is a whole film.
    says_its_kind: bool,
}

pub fn trailers(client: &Archive, asked: &Asked) -> Result<Vec<Trailer>, Failed> {
    if asked.title.is_empty() {
        return Ok(Vec::new());
    }
    let items = client.search(asked.title)?;
    let candidates: Vec<Candidate> = items
        .iter()
        .filter_map(|item| candidate(item, asked))
        .collect();
    let videos = videos_of(client, &candidates);
    checked(candidates, videos)
}

fn candidate(item: &Item, asked: &Asked) -> Option<Candidate> {
    let name = &item.title.0;
    let said = Kind::said_by(name);
    // Everything in this collection is a trailer unless its name says another kind.
    let kind = said.unwrap_or(Kind::Trailer);
    if !kind.is_recorded() {
        return None;
    }
    let found = Match::of(
        folded(&title_in(name)) == folded(asked.title),
        year_of(item),
        asked.year,
    );
    let trailer = Trailer {
        path: SELF.to_owned(),
        provider: BLOCK.name.to_owned(),
        site: BLOCK.name.to_owned(),
        key: item.identifier.clone(),
        url: Archive::page_of(&item.identifier),
        name: name.clone(),
        published: day_of(item),
        ..Trailer::default()
    };
    let trailer = scored(trailer, kind, found, asked, false)?;
    Some(Candidate {
        trailer,
        says_its_kind: said.is_some(),
    })
}

/// The video files of each candidate whose name doesn't say what it is, and none for the others.
/// They are asked for at once, because one answer takes seconds.
fn videos_of(
    client: &Archive,
    candidates: &[Candidate],
) -> Vec<Option<Result<Vec<ItemFile>, Failed>>> {
    thread::scope(|threads| {
        let asks: Vec<_> = candidates
            .iter()
            .map(|one| {
                (!one.says_its_kind).then(|| threads.spawn(|| client.videos(&one.trailer.key)))
            })
            .collect();
        asks.into_iter()
            .map(|ask| ask.and_then(|ask| ask.join().ok()))
            .collect()
    })
}

/// The candidates that are no whole film. An error at one item costs that item, and an error at each
/// of them is the error of the answer.
fn checked(
    candidates: Vec<Candidate>,
    videos: Vec<Option<Result<Vec<ItemFile>, Failed>>>,
) -> Result<Vec<Trailer>, Failed> {
    let mut trailers = Vec::new();
    let (mut answered, mut failure) = (false, None);
    for (candidate, videos) in candidates.into_iter().zip(videos) {
        let mut trailer = candidate.trailer;
        match videos {
            None => trailers.push(trailer),
            Some(Err(failed)) => _ = failure.get_or_insert(failed),
            Some(Ok(videos)) => {
                answered = true;
                if !videos.is_empty() && length_of(&videos) <= LONGEST {
                    trailer.resolution = videos
                        .iter()
                        .filter_map(|file| whole(&file.height.0))
                        .fold(0, i64::max);
                    trailers.push(trailer);
                }
            }
        }
    }
    match failure {
        Some(failed) if !answered => Err(failed),
        _ => Ok(trailers),
    }
}

/// The length of the shortest video: an item can have a trailer and its film. It is zero where no
/// file says it.
fn length_of(videos: &[ItemFile]) -> Duration {
    let lengths = videos.iter().filter_map(ItemFile::duration);
    lengths
        .filter(|length| !length.is_zero())
        .min()
        .unwrap_or_default()
}

fn whole(text: &str) -> Option<i64> {
    text.trim().parse().ok()
}

static YEAR: LazyLock<Regex> = LazyLock::new(|| pattern(r"[(|](\d{4})[)|]"));
static QUOTED: LazyLock<Regex> = LazyLock::new(|| pattern(r#""([^"]+)""#));
static BRACKET: LazyLock<Regex> = LazyLock::new(|| pattern(r"\[[^\]]*\]"));
/// What people write beside a title. It says what the file is, and not which title it is of.
static WORDS: LazyLock<Regex> = LazyLock::new(|| {
    pattern(r"(?i)\b(trailer|theatrical|movie|restoration|official|hd|720p|1080p|4k|webrip)\b")
});

/// The title in the name of an item: what is in quotes, because the words around it are then a
/// director or a studio, or else what is before the year, without the words about the file.
pub(in crate::facts::trailers) fn title_in(name: &str) -> String {
    if let Some(quoted) = QUOTED.captures(name).and_then(|found| found.get(1)) {
        return quoted.as_str().to_owned();
    }
    let name = name.split(" | ").next().unwrap_or_default();
    let name = YEAR.find(name).map_or(name, |year| &name[..year.start()]);
    WORDS
        .replace_all(&BRACKET.replace_all(name, " "), " ")
        .into_owned()
}

/// The year in a name such as `Late Harbor Call (1940)`.
pub(in crate::facts::trailers) fn year_in(name: &str) -> Option<i64> {
    YEAR.captures(name)?.get(1)?.as_str().parse().ok()
}

fn stated_year(item: &Item) -> Option<i64> {
    whole(&item.year.0).filter(|year| *year > 0)
}

fn year_of(item: &Item) -> i64 {
    stated_year(item)
        .or_else(|| year_in(&item.title.0))
        .unwrap_or(0)
}

/// The day of an item, or the first one of its year.
fn day_of(item: &Item) -> String {
    match (names::day(&item.date.0), stated_year(item)) {
        ("", Some(year)) => format!("{year}-01-01"),
        (day, _) => day.to_owned(),
    }
}

pub fn files(client: &Archive, key: &str) -> Result<Vec<File>, Failed> {
    let file = |file: &ItemFile| File {
        address: client.address_of(key, &file.name.0),
        height: whole(&file.height.0).unwrap_or(0),
        size: whole(&file.size.0).unwrap_or(0),
    };
    let videos = client.videos(key)?;
    Ok(videos
        .iter()
        .filter(|video| !video.name.0.is_empty())
        .map(file)
        .collect())
}
