//! `franchise.yaml`: the films and the series of one story, in the order of the
//! story. People write it, and the repository of each is public. The schema is
//! `docs/static/franchise.schema.json`, and a file that breaks one of its rules
//! is refused whole.

use std::collections::BTreeMap;
use std::ops::RangeInclusive;

use crate::error::Error;
use crate::yaml::{self, Field, Unknown, record};

const FILE: &str = "franchise.yaml";

record! {
    Franchise {
        name: String = "name",
        sources: Vec<String> = "sources",
        calendar: Option<Calendar> = "calendar",
        /// The universe of every entry that names none.
        universe: String = "universe",
        eras: Vec<Era> = "eras",
        order: Vec<Entry> = "order",
        /// Links to pictures by their kind, one of [`ART`]. The repository has no
        /// pictures, because they belong to who published them.
        art: BTreeMap<String, String> = "art",
    }
}

record! {
    /// The clock of the story. Every time of the file is in this unit, and counts
    /// from the event in `zero`.
    Calendar {
        /// `years` or `days`.
        unit: String = "unit",
        zero: String = "zero",
        before: String = "before",
        after: String = "after",
    }
}

record! {
    /// A named part of the timeline. Two of them can overlap.
    Era {
        name: String = "name",
        from: Option<f64> = "from",
        to: Option<f64> = "to",
    }
}

record! {
    /// When an entry happens in the story.
    Span {
        from: Option<f64> = "from",
        to: Option<f64> = "to",
    }
}

record! {
    /// One film or one series, by the id of a provider, such as `tmdb:1001`.
    Entry {
        movie: String = "movie",
        series: String = "series",
        title: String = "title",
        /// The date of the release: a year, a year and a month, or a day.
        released: String = "released",
        time: Option<Span> = "time",
        universes: Vec<String> = "universes",
        note: String = "note",
        /// The parts of a series that belong here. None is the whole series.
        seasons: Vec<Season> = "seasons",
    }
}

record! {
    Season {
        season: Option<i64> = "season",
        /// Episodes as `S01E02`, and ranges of them as `S01E02-S01E05`. None is the
        /// whole season.
        episodes: Vec<String> = "episodes",
        time: Option<Span> = "time",
        note: String = "note",
    }
}

/// The kinds of pictures that a file can link to, with Kodi's names.
pub const ART: [&str; 5] = ["poster", "fanart", "landscape", "logo", "banner"];
/// A link goes out of the cluster, so it is never plain HTTP.
const SCHEME: &str = "https://";

impl Franchise {
    /// Reads a file, and refuses one that the schema refuses.
    pub fn parse(bytes: &[u8]) -> Result<Self, Error> {
        let mut unknown = Unknown::new();
        let read = yaml::parse_with_aliases(bytes).and_then(|node| match node {
            Some(node) => Self::read_or_null(&node, &mut unknown),
            None => Ok(Self::default()),
        });
        let franchise = read.map_err(|fault| Error::Yaml {
            file: FILE.to_owned(),
            line: fault.line,
            message: fault.message,
        })?;
        if let Some(field) = unknown.first() {
            return Err(Error::Refused(format!("there is no field {field:?}")));
        }
        franchise.check().map_err(Error::Refused)?;
        Ok(franchise)
    }

    fn check(&self) -> Result<(), String> {
        wants(!self.name.is_empty(), "it has no name")?;
        wants(!self.order.is_empty(), "its order has no entry")?;
        match &self.calendar {
            Some(calendar) => wants(
                ["years", "days"].contains(&calendar.unit.as_str()),
                "the unit of its calendar is neither years nor days",
            )?,
            None => wants(self.eras.is_empty(), "it has eras and no calendar")?,
        }
        for (kind, link) in &self.art {
            wants(
                ART.contains(&kind.as_str()),
                "its art has a kind that there is not",
            )?;
            wants(
                link.starts_with(SCHEME),
                "a link of its art is not https://",
            )?;
        }
        for era in &self.eras {
            wants(!era.name.is_empty(), "an era has no name")?;
            wants(
                era.from.is_some() && era.to.is_some(),
                "an era has no start or no end",
            )?;
        }
        self.order
            .iter()
            .zip(1..)
            .try_for_each(|(entry, position)| {
                entry
                    .check()
                    .map_err(|why| format!("entry {position}: {why}"))
            })
    }
}

fn wants(held: bool, why: &str) -> Result<(), String> {
    if held { Ok(()) } else { Err(why.to_owned()) }
}

impl Span {
    fn check(span: Option<&Self>) -> Result<(), String> {
        let is_whole = span.is_none_or(|span| span.from.is_some() && span.to.is_some());
        wants(is_whole, "a time has no start or no end")
    }
}

impl Entry {
    /// The id of the provider, whichever of the two it is.
    pub fn reference(&self) -> &str {
        if self.movie.is_empty() {
            &self.series
        } else {
            &self.movie
        }
    }

    /// The year of the release, and 0 without a date.
    pub fn release_year(&self) -> i64 {
        self.released.get(..4).map_or(0, number)
    }

    fn check(&self) -> Result<(), String> {
        wants(
            self.movie.is_empty() != self.series.is_empty(),
            "it is not one film or one series",
        )?;
        wants(
            self.movie.is_empty() || self.seasons.is_empty(),
            "a film has no seasons",
        )?;
        wants(
            is_reference(self.reference()),
            "its id is not a provider and an id",
        )?;
        wants(
            self.universes.iter().all(|universe| !universe.is_empty()),
            "a universe has no name",
        )?;
        wants(
            self.released.is_empty() || is_date(&self.released),
            "its release is not a date",
        )?;
        Span::check(self.time.as_ref())?;
        self.seasons.iter().try_for_each(Season::check)
    }
}

/// Whether a text is the id of a provider, as `tmdb:1001`.
fn is_reference(text: &str) -> bool {
    text.split_once(':').is_some_and(|(provider, id)| {
        !provider.is_empty()
            && provider
                .bytes()
                .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
            && !id.is_empty()
            && id
                .bytes()
                .all(|c| c.is_ascii_alphanumeric() || b"_-".contains(&c))
    })
}

/// Whether a text is a year, a year and a month, or a day. It does not know how
/// long each month is.
fn is_date(text: &str) -> bool {
    let parts: Vec<&str> = text.split('-').collect();
    let has = |part: &str, digits| part.len() == digits && is_digits(part);
    let (year, rest) = (parts[0], &parts[1..]);
    has(year, 4)
        && rest.len() <= 2
        && rest
            .iter()
            .zip([12, 31])
            .all(|(part, most)| has(part, 2) && (1..=most).contains(&number(part)))
}

fn is_digits(text: &str) -> bool {
    text.bytes().all(|c| c.is_ascii_digit())
}

/// The number of some digits. One that is too large is the largest one.
fn number(digits: &str) -> i64 {
    match digits.trim_start_matches('0') {
        "" => 0,
        digits => digits.parse().unwrap_or(i64::MAX),
    }
}

impl Season {
    fn check(&self) -> Result<(), String> {
        wants(
            self.season.is_some_and(|season| season >= 0),
            "a season has no number",
        )?;
        Span::check(self.time.as_ref())?;
        self.episodes.iter().try_for_each(|code| {
            wants(
                episodes(code).is_some(),
                "an episode is not SnnEnn or SnnEnn-SnnEnn",
            )
        })
    }
}

/// The season and the episodes of a code. A range has one season, and does not
/// run backwards.
pub fn episodes(code: &str) -> Option<(i64, RangeInclusive<i64>)> {
    let (first, last) = code.split_once('-').unwrap_or((code, code));
    let ((season, first), (same, last)) = (episode(first)?, episode(last)?);
    (season == same && first <= last).then_some((season, first..=last))
}

fn episode(code: &str) -> Option<(i64, i64)> {
    let (season, episode) = code.strip_prefix('S')?.split_once('E')?;
    let holds = |digits: &str| digits.len() >= 2 && is_digits(digits);
    (holds(season) && holds(episode)).then(|| (number(season), number(episode)))
}

#[cfg(test)]
mod tests {
    use super::*;

    const ENTRY: &str = "name: Kestrel\norder:\n  - movie: tmdb:1101\n";

    fn refused(text: &str) -> String {
        Franchise::parse(text.as_bytes()).unwrap_err().to_string()
    }

    #[test]
    fn a_file_has_its_entries_in_order() {
        let text = "name: Kestrel\ncalendar: { unit: years, zero: the Founding }\neras:\n  - &first { name: First, from: -3, to: 2.5 }\n  - { <<: *first, name: Second }\norder:\n  - { movie: tmdb:1101, released: 1999-06-18, time: { from: -3, to: -3 } }\n  - { series: tvdb:81, seasons: [{ season: 0 }, { season: 2, episodes: [S02E01-S02E03] }] }\n";
        let franchise = Franchise::parse(text.as_bytes()).unwrap();
        let eras = franchise
            .eras
            .iter()
            .map(|era| (era.name.as_str(), era.from, era.to));
        let same = (Some(-3.0), Some(2.5));
        assert_eq!(
            eras.collect::<Vec<_>>(),
            [("First", same.0, same.1), ("Second", same.0, same.1)]
        );
        let entries = franchise.order.iter();
        let entries: Vec<_> = entries
            .map(|entry| (entry.reference(), entry.release_year()))
            .collect();
        assert_eq!(entries, [("tmdb:1101", 1999), ("tvdb:81", 0)]);
        assert_eq!(franchise.order[1].seasons[1].season, Some(2));
    }

    #[test]
    fn a_file_that_breaks_a_rule_is_refused_with_the_reason() {
        for (added, why) in [
            ("studio: one", "there is no field \"studio\""),
            (
                "eras: [{ name: First, from: 1, to: 2 }]",
                "it has eras and no calendar",
            ),
            ("calendar: { unit: weeks }", "neither years nor days"),
            ("art: { poster: 'http://art.test/p' }", "is not https://"),
            (
                "art: { thumb: 'https://art.test/p' }",
                "a kind that there is not",
            ),
        ] {
            let error = refused(&format!("{ENTRY}{added}\n"));
            assert!(error.contains(why), "{error}");
        }
        for (entry, why) in [
            (
                "{ movie: tmdb:1, series: tvdb:1 }",
                "not one film or one series",
            ),
            (
                "{ movie: tmdb:1, seasons: [{ season: 1 }] }",
                "a film has no seasons",
            ),
            ("{ movie: 1101 }", "not a provider and an id"),
            ("{ movie: tmdb:1, released: 1999-13 }", "not a date"),
            ("{ movie: tmdb:1, time: { from: 1 } }", "no start or no end"),
            (
                "{ series: tvdb:1, seasons: [{ note: a }] }",
                "a season has no number",
            ),
            (
                "{ series: tvdb:1, seasons: [{ season: 1, episodes: [S1E1] }] }",
                "is not SnnEnn",
            ),
        ] {
            let error = refused(&format!(
                "name: Kestrel\norder:\n  - movie: tmdb:1\n  - {entry}\n"
            ));
            assert!(
                error.contains("entry 2: ") && error.contains(why),
                "{error}"
            );
        }
        assert!(refused("").contains("it has no name"));
        assert!(refused("name: [").contains("franchise.yaml"));
        assert!(refused("name: a\nuniverse: b\u{7}\n").contains("line 2"));
    }

    #[test]
    fn an_episode_code_is_one_season_and_goes_forward() {
        for (code, held) in [
            ("S01E02", Some((1, 2..=2))),
            ("S01E02-S01E05", Some((1, 2..=5))),
            ("S01E02-S02E05", None),
            ("S01E05-S01E02", None),
            ("s01e02", None),
            ("S01", None),
        ] {
            assert_eq!(episodes(code), held, "{code}");
        }
    }

    #[test]
    fn a_small_file_can_not_become_a_large_one() {
        let lists =
            (1..9).map(|n| format!("a{n}: &a{n} [{}]\n", format!("*a{},", n - 1).repeat(10)));
        let text = format!("a0: &a0 [x]\n{}", lists.collect::<String>());
        assert!(refused(&text).contains("too many values"));
        assert!(refused("name: &a [*a]\n").contains("alias"));
        assert!(refused("name: a\n<<: 1\n").contains("a merge"));
    }
}
