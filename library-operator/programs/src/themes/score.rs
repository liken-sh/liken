//! Which themes a title is in. Each sign gives points, and a title is in a theme at
//! [`THRESHOLD`]. No weak sign is enough alone: a plot that names Christmas gives 2, so the
//! dialogue, the keywords, or the date of the release has to agree.

use super::subgenres::Subgenre;
use super::vocabulary::{SEASONS, Season, Text};
use crate::catalog::titles::{ThemePoint, ThemeRow};
use crate::dialogue::evidence::{Evidence, best_spread};

/// The points that a title needs.
pub const THRESHOLD: i64 = 4;

/// The votes on IMDb that make a film of the summer a big one.
const SUMMER_VOTES: i64 = 250_000;

/// What the score of one movie, series, or episode reads.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Subject {
    pub item: String,
    /// The table that has the item: `movies`, `series`, or `episodes`.
    pub kind: &'static str,
    pub title: String,
    pub plot: String,
    pub tagline: String,
    pub released: String,
    pub genres: Vec<String>,
    pub tags: Vec<Tag>,
    pub imdb_votes: i64,
    /// The count of each text of its dialogue. The best one is used.
    pub dialogue: Vec<Evidence>,
    /// The running time of a film in seconds, and the one that its `.nfo` file states.
    pub seconds: i64,
    pub stated: i64,
    /// The longest of its videos, in seconds.
    pub measured: i64,
    /// What the thumbnails of each of its videos show.
    pub pictures: Vec<Pictures>,
}

/// A keyword of a title.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Tag {
    pub name: String,
    /// Whether Wikidata has the title in the class of this name, which says more than a keyword.
    pub class: bool,
}

/// What the thumbnails of a video show.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Pictures {
    /// How many are light enough to say something, and how many of those have no color.
    pub lit: i64,
    pub colorless: i64,
    /// The length of the video.
    pub seconds: i64,
}

/// The rows of the themes that the title is in: those of the calendar, and then the household's
/// subgenres, each in its own order.
pub fn themes_of(subject: &Subject, subgenres: &[Subgenre]) -> Vec<ThemeRow> {
    let texts = Texts::of(subject);
    let row = |theme: &str, name: &str, season, evidence: Vec<ThemePoint>| ThemeRow {
        item: subject.item.clone(),
        theme: theme.to_owned(),
        kind: subject.kind,
        name: name.to_owned(),
        season,
        score: evidence.iter().map(|point| point.points).sum(),
        evidence,
    };
    let seasons = SEASONS
        .iter()
        .map(|season| row(season.theme, season.name, true, texts.points(season)))
        .filter(|row| row.score >= THRESHOLD);
    let household = subgenres.iter().filter_map(|genre| {
        Some(row(
            &genre.theme,
            &genre.name,
            false,
            vec![genre.point(subject)?],
        ))
    });
    seasons.chain(household).collect()
}

/// A subject with its texts as the phrases are looked for in them.
struct Texts<'a> {
    subject: &'a Subject,
    title: Text<'a>,
    plot: Text<'a>,
    tagline: Text<'a>,
    tags: Vec<(&'a Tag, Text<'a>)>,
}

fn point(signal: &'static str, points: i64, detail: &str) -> ThemePoint {
    ThemePoint {
        signal,
        points,
        detail: detail.to_owned(),
    }
}

impl<'a> Texts<'a> {
    fn of(subject: &'a Subject) -> Self {
        Self {
            subject,
            title: Text::new(&subject.title),
            plot: Text::new(&subject.plot),
            tagline: Text::new(&subject.tagline),
            tags: subject
                .tags
                .iter()
                .map(|tag| (tag, Text::new(&tag.name)))
                .collect(),
        }
    }

    fn points(&self, season: &Season) -> Vec<ThemePoint> {
        if season.theme == "summer" {
            return self.points_of_summer(season);
        }
        let Subject { kind, released, .. } = self.subject;
        let title = season
            .phrase(&self.title)
            .map(|phrase| point("title", 4, phrase));
        let mut points: Vec<ThemePoint> = title
            .into_iter()
            .chain(self.points_of_the_texts(season))
            .collect();
        // The date says nothing alone: most of what December releases has nothing to do with
        // Christmas. An episode is shown in its season, so its date says more than a film's.
        if !points.is_empty() && is_in(season, released) {
            points.push(point(
                "released",
                if *kind == "episodes" { 2 } else { 1 },
                released,
            ));
        }
        if season.theme == "halloween" && self.main_genres().contains(&"Horror".to_owned()) {
            points.push(point("genre", 4, "Horror"));
        }
        points
    }

    fn points_of_the_texts(&self, season: &Season) -> Vec<ThemePoint> {
        let first = |fits: &dyn Fn(&Tag, &Text) -> bool| {
            self.tags
                .iter()
                .find(|(tag, text)| !tag.name.is_empty() && fits(tag, text))
                .map(|(tag, _)| tag.name.as_str())
        };
        let class =
            first(&|tag, text| !season.is_object(text) && tag.class && season.is_keyword(text));
        let keyword =
            first(&|tag, text| !season.is_object(text) && !tag.class && season.is_keyword(text));
        let object = first(&|_, text| season.is_object(text));
        let spread = best_spread(&self.subject.dialogue, season.theme);
        let lines = format!("{} lines in {} tenths", spread.lines, spread.tenths);
        [
            class.map(|name| point("class", 4, name)),
            keyword
                .map(|name| point("keyword", 3, name))
                .or_else(|| object.map(|name| point("keyword", 1, name))),
            season
                .phrase(&self.plot)
                .map(|phrase| point("plot", 2, phrase)),
            season
                .phrase(&self.tagline)
                .map(|phrase| point("tagline", 2, phrase)),
            (spread.points() > 0).then(|| point("dialogue", spread.points(), &lines)),
        ]
        .into_iter()
        .flatten()
        .collect()
    }

    /// Summer has no holiday to name, so the first sign is the release: a film of a certain kind
    /// that came out in the summer. Only films are in it, and no documentary.
    fn points_of_summer(&self, season: &Season) -> Vec<ThemePoint> {
        let Subject {
            kind,
            released,
            genres,
            imdb_votes,
            ..
        } = self.subject;
        if *kind != "movies" || genres.iter().any(|genre| genre == "Documentary") {
            return Vec::new();
        }
        let big =
            |genre: &&String| ["Action", "Adventure", "Science Fiction"].contains(&genre.as_str());
        let of_the_film = [
            is_in(season, released).then(|| point("released", 2, released)),
            self.main_genres()
                .iter()
                .find(big)
                .map(|genre| point("genre", 1, genre)),
            (*imdb_votes >= SUMMER_VOTES).then(|| point("votes", 1, &imdb_votes.to_string())),
        ];
        let of_the_texts = self
            .points_of_the_texts(season)
            .into_iter()
            .filter(|point| point.signal != "tagline");
        of_the_film
            .into_iter()
            .flatten()
            .chain(of_the_texts)
            .collect()
    }

    /// The first two genres say what a title is, and a later one what it touches.
    fn main_genres(&self) -> &[String] {
        let genres = &self.subject.genres;
        &genres[..genres.len().min(2)]
    }
}

/// Whether a whole date is in the season, both of whose ends are in it. A season whose end is
/// before its start goes over the new year.
fn is_in(season: &Season, released: &str) -> bool {
    let Some(day) = released.as_bytes().get(5..10) else {
        return false;
    };
    let (from, to) = (season.from.as_bytes(), season.to.as_bytes());
    if from <= to {
        from <= day && day <= to
    } else {
        day >= from || day <= to
    }
}

/// The fewest pictures that say something of a film, which are five minutes of it.
const FEWEST_PICTURES: i64 = 30;
/// The share of pictures without a color, in percent, that makes a film one in black and white. In
/// a test library of 1,600 films, each one in black and white had 88 or more, and each one in
/// color 71 or less.
const BLACK_AND_WHITE: i64 = 80;
/// A film under an hour is no choice for an evening.
const FEATURE: i64 = 60 * 60;

impl Subject {
    /// The share of pictures without a color, for a film in black and white. A film that also has a
    /// version in color is one, because a person can play the other version. A documentary isn't,
    /// because its film is often from an archive.
    pub(super) fn black_and_white(&self) -> Option<i64> {
        // A file without the running time still has the lengths of its videos.
        let longest = self
            .pictures
            .iter()
            .map(|video| video.seconds)
            .fold(self.seconds, i64::max);
        if longest < FEATURE || self.genres.iter().any(|genre| genre == "Documentary") {
            return None;
        }
        let share = |video: &Pictures| {
            (video.lit >= FEWEST_PICTURES).then(|| 100 * video.colorless / video.lit)
        };
        self.pictures
            .iter()
            .filter_map(share)
            .find(|share| *share >= BLACK_AND_WHITE)
    }

    /// How long a film is, in whole minutes. It is the longer of the stated time and the longest
    /// video, because a file that is cut off and a stated time that is wrong would each make a
    /// short film of a long one. The seconds of the last minute don't count, because a stated time
    /// has none.
    pub(super) fn minutes(&self) -> Option<i64> {
        let seconds = self.stated.max(self.measured);
        (self.kind == "movies" && seconds > 0).then_some(seconds / 60)
    }
}

#[cfg(test)]
mod tests;
