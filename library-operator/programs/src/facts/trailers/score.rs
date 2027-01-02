//! How sure the fact is that a video is a trailer of a title, from 0 to 100, and why. A screen takes
//! the first one.

use super::names::Kind;

/// What an answer of a provider proves about the title.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Match {
    /// The provider was asked with the title's own id.
    ById,
    /// The video has the name of the title, and the same year or none.
    ByName {
        same_year: bool,
    },
    Other,
}

impl Match {
    /// Compares the names as `names::folded` has them. A year of 0 is none.
    pub fn of(same_name: bool, stated: i64, year: i64) -> Self {
        match same_name {
            true if stated == year => Match::ByName { same_year: true },
            true if stated == 0 => Match::ByName { same_year: false },
            _ => Match::Other,
        }
    }
}

/// What the score of a video reads.
pub struct Video<'a> {
    pub kind: Kind,
    pub language: &'a str,
    /// Whether TMDb says that someone else than the studio published it. No other provider says so.
    pub unofficial: bool,
}

/// The least that a video of the title has, whatever it loses.
const LOWEST: i64 = 1;

/// Scores a video. It is none for one of another title. The languages are those of the household.
pub fn score(video: &Video, found: Match, languages: &[String]) -> Option<(i64, String)> {
    let (start, why) = match found {
        Match::ById => (100, "keyed by the tmdb id"),
        Match::ByName { same_year: true } => (90, "title and year match"),
        Match::ByName { same_year: false } => (60, "title matches, no year known"),
        Match::Other => return None,
    };
    let of_the_kind = match video.kind {
        Kind::Trailer => 0,
        Kind::Teaser => -10,
        Kind::Spot => -30,
        Kind::Clip => -40,
        Kind::Other => -50,
    };
    let (of_the_language, language) = match video.language {
        "" => (-5, "no language".to_owned()),
        language
            if languages
                .iter()
                .any(|wanted| same_language(wanted, language)) =>
        {
            (0, language.to_owned())
        }
        language => (-30, format!("language {language} not preferred")),
    };
    let mut score = start + of_the_kind + of_the_language;
    let mut reason = format!("{why}; {}; {language}", video.kind.name());
    if video.unofficial {
        score -= 10;
        reason.push_str("; unofficial");
    }
    Some((score.max(LOWEST), reason))
}

/// Whether two tags are of one language. A wish for en-US takes a video marked en.
fn same_language(one: &str, other: &str) -> bool {
    let primary = |tag: &str| nfo::case::lower(tag.split('-').next().unwrap_or_default());
    primary(one) == primary(other)
}
