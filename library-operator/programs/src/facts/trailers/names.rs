//! What the name of a video says: the title that it belongs to, the year, the kind of video, and
//! the height of its picture.

use std::sync::LazyLock;

use regex_lite::Regex;

use crate::letters::{is_digit, is_letter};

/// What a video is. A screen sorts by it, and the score reads it.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    Trailer,
    Teaser,
    Spot,
    Clip,
    Other,
}

impl Kind {
    pub fn name(self) -> &'static str {
        match self {
            Kind::Trailer => "trailer",
            Kind::Teaser => "teaser",
            Kind::Spot => "spot",
            Kind::Clip => "clip",
            Kind::Other => "other",
        }
    }

    /// Whether the fact records such a video.
    pub fn is_recorded(self) -> bool {
        !matches!(self, Kind::Clip | Kind::Other)
    }

    /// The kind that the words of a name say, or none. Song, music, and spot come first, because a
    /// "Trailer Song" is no trailer and a "TV Spot" is a kind of its own.
    pub fn said_by(words: &str) -> Option<Kind> {
        const WORDS: [(&str, Kind); 6] = [
            ("song", Kind::Other),
            ("music", Kind::Other),
            ("spot", Kind::Spot),
            ("teaser", Kind::Teaser),
            ("clip", Kind::Clip),
            ("trailer", Kind::Trailer),
        ];
        let words = nfo::case::lower(words);
        WORDS
            .iter()
            .find(|(word, _)| words.contains(word))
            .map(|(_, kind)| *kind)
    }
}

/// What a trailer channel says in a name such as `KESTREL: PART THREE (2026) - IMAX Trailer [4K]`.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Named<'a> {
    pub title: &'a str,
    /// 0 where the name has none.
    pub year: i64,
    pub kind: Kind,
}

static YEAR: LazyLock<Regex> = LazyLock::new(|| pattern(r"\((\d{4})\)"));
static TAG: LazyLock<Regex> = LazyLock::new(|| pattern(r"\[([^\]]*)\]"));

/// A pattern of this program. A test uses each one.
pub(super) fn pattern(text: &str) -> Regex {
    Regex::new(text).unwrap_or_else(|error| panic!("{text}: {error}"))
}

/// Reads a name. The title is everything before its last year, and the words after that say the
/// kind. A name without a year is all title, and the whole name says the kind.
pub fn read(name: &str) -> Named<'_> {
    let (title, year, rest) = match YEAR.captures_iter(name).last() {
        Some(found) => {
            let (whole, [digits]) = found.extract();
            let start = found.get(0).map_or(0, |found| found.start());
            (
                &name[..start],
                digits.parse().unwrap_or(0),
                &name[start + whole.len()..],
            )
        }
        None => (name, 0, name),
    };
    Named {
        title: title.trim(),
        year,
        kind: Kind::said_by(rest).unwrap_or(Kind::Other),
    }
}

/// The height in lines that a tag such as `[4K Ultra HD]` or `[1080p]` says, or 0. 4K and 1080 come
/// before HD, because a tag can name both for one height.
pub fn height(name: &str) -> i64 {
    const HEIGHTS: [(&str, i64); 8] = [
        ("4k", 2160),
        ("2160", 2160),
        ("1080", 1080),
        ("full hd", 1080),
        ("720", 720),
        ("hd", 720),
        ("480", 480),
        ("sd", 480),
    ];
    let of_a_tag = |tag: &str| {
        let tag = nfo::case::lower(tag);
        HEIGHTS
            .iter()
            .find(|(word, _)| tag.contains(word))
            .map(|(_, height)| *height)
    };
    TAG.captures_iter(name)
        .find_map(|found| of_a_tag(found.get(1)?.as_str()))
        .unwrap_or(0)
}

/// A title as a comparison reads it: its letters and digits in lower case, with `&` as `and`. So
/// `KESTREL: PART THREE` is `Kestrel - Part Three`.
pub fn folded(title: &str) -> String {
    let title = nfo::case::lower(&title.replace('&', "and"));
    title
        .chars()
        .filter(|letter| is_letter(*letter) || is_digit(*letter))
        .collect()
}

/// The day of a time such as `2026-03-18T15:00:00Z`, or nothing for a shorter text.
pub fn day(time: &str) -> &str {
    time.get(.."2026-03-18".len()).unwrap_or_default()
}

/// The characters that a file's name keeps beside letters and digits.
const KEPT: &str = " -.()[]";

/// The most characters of a file's name, without its ending.
const LONGEST: usize = 80;

/// The name of the file of a trailer, without its ending. The walk skips a name that starts with a
/// dot, so there is none at the start.
pub fn of_the_file(name: &str) -> String {
    let kept = |letter: char| is_letter(letter) || is_digit(letter) || KEPT.contains(letter);
    let spaced: String = name
        .chars()
        .map(|letter| if kept(letter) { letter } else { ' ' })
        .collect();
    let words: Vec<_> = spaced.split_whitespace().collect();
    let safe: String = words.join(" ").chars().take(LONGEST).collect();
    match safe.trim_matches([' ', '.']) {
        "" => "trailer".to_owned(),
        safe => safe.to_owned(),
    }
}
