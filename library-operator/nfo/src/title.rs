//! What the catalog takes from the `.nfo` file of a film, a series, and an
//! episode.

use crate::error::Error;
use crate::facts::{Fact, Site};
use crate::fields::{Fields, Wanted, trimmed};
use crate::genres::canonical_genres;
use crate::ids::{Ids, collected};
use crate::people::{CastMember, cast_members, writers};
use crate::ratings::{Ratings, rating_named, scores};
use crate::streams::{Stream, minutes};
use crate::tokens::Tokens;

/// What a film's `.nfo` file says.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Movie {
    pub title: String,
    /// 0 where the file has neither a year nor a date with one.
    pub year: i64,
    /// The date of the release as the file has it, or the year alone.
    pub released: String,
    pub ids: Ids,
    pub plot: String,
    pub tagline: String,
    pub cast: Vec<CastMember>,
    pub directors: Vec<String>,
    pub writers: Vec<String>,
    pub studios: Vec<String>,
    pub genres: Vec<String>,
    pub country: String,
    pub content_rating: String,
    pub ratings: Ratings,
    /// The name of the collection that the film is part of.
    pub set_name: String,
    /// The id of that collection on TMDb.
    pub set_tmdb_id: String,
    /// The running time in seconds: that of the video where the file has it,
    /// and the stated one otherwise.
    pub duration: i64,
    /// The running time in seconds that the `runtime` element states.
    pub stated: i64,
    pub stream: Stream,
    /// The tags as the file has them, with their white space.
    pub tags: Vec<String>,
    pub imdb_votes: i64,
    /// The facts that the file already has an answer for.
    pub answered: Vec<Fact>,
}

/// What a series' `.nfo` file says.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Series {
    pub title: String,
    pub year: i64,
    pub released: String,
    pub ids: Ids,
    pub plot: String,
    pub tagline: String,
    pub cast: Vec<CastMember>,
    pub creators: Vec<String>,
    pub studios: Vec<String>,
    pub genres: Vec<String>,
    pub country: String,
    pub content_rating: String,
    pub ratings: Ratings,
    pub tags: Vec<String>,
    pub imdb_votes: i64,
    pub answered: Vec<Fact>,
}

/// What one `episodedetails` element says.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Episode {
    pub title: String,
    pub season: i64,
    pub episode: i64,
    /// The date when it was on the air, or the date of its release.
    pub released: String,
    pub ids: Ids,
    pub plot: String,
    pub directors: Vec<String>,
    pub writers: Vec<String>,
    pub cast: Vec<CastMember>,
    pub ratings: Ratings,
    pub duration: i64,
    pub stream: Stream,
    pub answered: Vec<Fact>,
}

const MOVIE: Wanted = Wanted {
    root: Some("movie"),
    elements: &[
        "title",
        "year",
        "premiered",
        "runtime",
        "plot",
        "tagline",
        "genre",
        "studio",
        "director",
        "writer",
        "credits",
        "actor",
        "set",
        "country",
        "mpaa",
        "certification",
        "ratings",
        "tag",
        "uniqueid",
        "imdbid",
        "tmdbid",
        "tvdbid",
        "id",
        "fileinfo",
    ],
};

const SERIES: Wanted = Wanted {
    root: Some("tvshow"),
    elements: &[
        "title",
        "year",
        "premiered",
        "plot",
        "tagline",
        "genre",
        "studio",
        "creator",
        "actor",
        "country",
        "mpaa",
        "certification",
        "ratings",
        "tag",
        "uniqueid",
        "imdbid",
        "tmdbid",
        "tvdbid",
        "id",
    ],
};

const EPISODE: Wanted = Wanted {
    root: Some("episodedetails"),
    elements: &[
        "title",
        "season",
        "episode",
        "aired",
        "premiered",
        "plot",
        "runtime",
        "director",
        "writer",
        "credits",
        "actor",
        "uniqueid",
        "fileinfo",
        "ratings",
    ],
};

pub fn read_movie(document: &[u8]) -> Result<Movie, Error> {
    let fields = MOVIE.read(&mut Tokens::new(document))?;
    let (year, released) = release(&fields);
    let stream = Stream::first(&fields);
    let content_rating = content_rating(&fields);
    let tagline = last_tagline(&fields);
    let stated = minutes(fields.runtime);
    Ok(Movie {
        title: fields.title.trim().to_owned(),
        year,
        released,
        ids: collected(&fields),
        plot: fields.plot.trim().to_owned(),
        cast: cast_members(&fields.actors),
        directors: trimmed(&fields.directors),
        writers: writers(&fields),
        studios: trimmed(&fields.studios),
        genres: canonical_genres(&fields.genres),
        country: fields.country.trim().to_owned(),
        ratings: scores(&fields.ratings),
        set_name: match fields.set.name.trim() {
            "" => fields.set.text.trim().to_owned(),
            name => name.to_owned(),
        },
        set_tmdb_id: fields.set.tmdb_id.trim().to_owned(),
        duration: duration(&stream, stated),
        stated,
        stream,
        imdb_votes: imdb_votes(&fields),
        answered: answered(&fields, &tagline, &content_rating),
        tagline,
        content_rating,
        tags: fields.tags,
    })
}

pub fn read_series(document: &[u8]) -> Result<Series, Error> {
    let fields = SERIES.read(&mut Tokens::new(document))?;
    let (year, released) = release(&fields);
    let content_rating = content_rating(&fields);
    let tagline = last_tagline(&fields);
    Ok(Series {
        title: fields.title.trim().to_owned(),
        year,
        released,
        ids: collected(&fields),
        plot: fields.plot.trim().to_owned(),
        cast: cast_members(&fields.actors),
        creators: trimmed(&fields.creators),
        studios: trimmed(&fields.studios),
        genres: canonical_genres(&fields.genres),
        country: fields.country.trim().to_owned(),
        ratings: scores(&fields.ratings),
        imdb_votes: imdb_votes(&fields),
        answered: answered(&fields, &tagline, &content_rating),
        tagline,
        content_rating,
        tags: fields.tags,
    })
}

/// Every `episodedetails` element of the file, in its order. Kodi and Jellyfin
/// write one for each episode that a video has, one after the other, with no
/// element around them. One that can't be read ends the list, and refuses the
/// document only where none came before it.
pub fn read_episodes(document: &[u8]) -> Result<Vec<Episode>, Error> {
    let mut tokens = Tokens::new(document);
    let mut episodes = Vec::new();
    loop {
        match EPISODE.read(&mut tokens) {
            Ok(fields) => episodes.push(episode(&fields)),
            Err(Error::NoRoot) => return Ok(episodes),
            Err(error) if episodes.is_empty() => return Err(error),
            Err(_) => return Ok(episodes),
        }
    }
}

fn episode(fields: &Fields) -> Episode {
    let stream = Stream::first(fields);
    Episode {
        title: fields.title.trim().to_owned(),
        season: fields.season,
        episode: fields.episode,
        released: match fields.aired.trim() {
            "" => fields.premiered.trim().to_owned(),
            aired => aired.to_owned(),
        },
        ids: collected(fields),
        plot: fields.plot.trim().to_owned(),
        directors: trimmed(&fields.directors),
        writers: writers(fields),
        cast: cast_members(&fields.actors),
        ratings: scores(&fields.ratings),
        duration: duration(&stream, minutes(fields.runtime)),
        stream,
        answered: answered(fields, "", ""),
    }
}

// The last of several counts, as it does for every element with one value.
fn last_tagline(fields: &Fields) -> String {
    let last = fields.taglines.last();
    last.map(|tagline| tagline.trim().to_owned())
        .unwrap_or_default()
}

// The two elements that programs write it into. The first one comes first.
fn content_rating(fields: &Fields) -> String {
    match fields.mpaa.trim() {
        "" => fields.certification.trim().to_owned(),
        rating => rating.to_owned(),
    }
}

fn imdb_votes(fields: &Fields) -> i64 {
    rating_named(&fields.ratings, Site::Imdb).map_or(0, |rating| rating.votes)
}

fn duration(stream: &Stream, stated: i64) -> i64 {
    match stream.duration_ms > 0 {
        true => stream.seconds(),
        false => stated,
    }
}

// The year and the date fill each other.
fn release(fields: &Fields) -> (i64, String) {
    let released = fields.premiered.trim();
    let year = match fields.year {
        0 => leading_year(released),
        year => year,
    };
    if released.is_empty() && year > 0 {
        return (year, year.to_string());
    }
    (year, released.to_owned())
}

/// The year that a date such as `1936-02-05` starts with, or 0. Only a year
/// that a film can be from counts.
pub fn leading_year(date: &str) -> i64 {
    let year = date.get(..4).and_then(|start| start.parse().ok());
    year.filter(|year| (1900..=2099).contains(year))
        .unwrap_or(0)
}

// Which facts need no provider for this title. The first element of each group
// says it. The credits are not among them, because the people of a title have
// their own files.
fn answered(fields: &Fields, tagline: &str, content_rating: &str) -> Vec<Fact> {
    let held = |fact: &Fact| match fact {
        Fact::Overview => !fields.plot.trim().is_empty(),
        Fact::Tagline => !tagline.is_empty(),
        Fact::Certification => !content_rating.is_empty(),
        Fact::Rating(site) => rating_named(&fields.ratings, *site).is_some(),
        Fact::Credits => false,
    };
    Fact::ALL.into_iter().filter(held).collect()
}
