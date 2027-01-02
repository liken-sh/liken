//! The elements that the catalog takes from a document, as the document has
//! them. Each reader names the elements that it wants, because a value that
//! can't be read refuses the whole document, and an element that nobody asked
//! for must not do that.

use crate::error::Error;
use crate::numbers;
use crate::tokens::{Start, Token, Tokens};

#[derive(Default)]
pub(crate) struct Fields {
    pub title: String,
    pub year: i64,
    pub season: i64,
    pub episode: i64,
    pub premiered: String,
    pub aired: String,
    pub runtime: i64,
    pub plot: String,
    pub taglines: Vec<String>,
    pub genres: Vec<String>,
    pub studios: Vec<String>,
    pub directors: Vec<String>,
    pub writers: Vec<String>,
    pub credits: Vec<String>,
    pub creators: Vec<String>,
    pub actors: Vec<ActorFields>,
    pub set: SetFields,
    pub country: String,
    pub mpaa: String,
    pub certification: String,
    pub ratings: Vec<RatingFields>,
    pub tags: Vec<String>,
    pub unique_ids: Vec<UniqueIdFields>,
    pub show_ids: Vec<ShowIdFields>,
    pub imdb_id: String,
    pub tmdb_id: String,
    pub tvdb_id: String,
    pub id: String,
    pub video: Vec<VideoFields>,
    pub audio_codecs: Vec<String>,
}

/// An `actor` element. Jellyfin writes them in no particular order and puts
/// the billing in each one.
#[derive(Default)]
pub(crate) struct ActorFields {
    pub name: String,
    pub role: String,
    pub thumb: String,
    pub order: Option<i64>,
}

/// A `set` element: a plain name, or a `name` element in it. Jellyfin writes
/// the id of the collection on TMDb as an attribute.
#[derive(Default)]
pub(crate) struct SetFields {
    pub tmdb_id: String,
    pub name: String,
    pub text: String,
}

/// A `rating` element. The score is text here, because one site's empty value
/// must not refuse the whole document.
#[derive(Default)]
pub(crate) struct RatingFields {
    pub name: String,
    pub value: String,
    pub votes: i64,
}

#[derive(Default)]
pub(crate) struct UniqueIdFields {
    pub provider: String,
    pub default: String,
    pub id: String,
}

/// A `showid` element of a season folder's `season.nfo`.
#[derive(Default)]
pub(crate) struct ShowIdFields {
    pub provider: String,
    pub season: String,
    pub id: String,
}

#[derive(Default)]
pub(crate) struct VideoFields {
    pub width: i64,
    pub height: i64,
    pub codec: String,
    pub seconds: f64,
}

/// What one reader takes from a document: the root element that it has to
/// have, where there is one, and the elements below it.
pub(crate) struct Wanted {
    pub root: Option<&'static str>,
    pub elements: &'static [&'static str],
}

impl Wanted {
    /// Reads the next root element of the document.
    pub fn read(&self, tokens: &mut Tokens) -> Result<Fields, Error> {
        let root = loop {
            match tokens.next()? {
                None => return Err(Error::NoRoot),
                Some(Token::Start(start)) => break start,
                Some(_) => {}
            }
        };
        if let Some(expected) = self.root.filter(|name| *name != root.name.local) {
            return Err(Error::Root {
                expected,
                found: root.name.local.to_owned(),
            });
        }
        let mut fields = Fields::default();
        children(tokens, |tokens, start| {
            if self.elements.contains(&start.name.local) {
                return fields.take(tokens, &start);
            }
            tokens.skip()
        })?;
        Ok(fields)
    }
}

impl Fields {
    // Of two elements with one value, the last one counts.
    fn take(&mut self, tokens: &mut Tokens, start: &Start) -> Result<(), Error> {
        match start.name.local {
            "title" => self.title = text(tokens)?,
            "year" => self.year = whole(tokens, "year")?,
            "season" => self.season = whole(tokens, "season")?,
            "episode" => self.episode = whole(tokens, "episode")?,
            "premiered" => self.premiered = text(tokens)?,
            "aired" => self.aired = text(tokens)?,
            "runtime" => self.runtime = whole(tokens, "runtime")?,
            "plot" => self.plot = text(tokens)?,
            "tagline" => self.taglines.push(text(tokens)?),
            "genre" => self.genres.push(text(tokens)?),
            "studio" => self.studios.push(text(tokens)?),
            "director" => self.directors.push(text(tokens)?),
            "writer" => self.writers.push(text(tokens)?),
            "credits" => self.credits.push(text(tokens)?),
            "creator" => self.creators.push(text(tokens)?),
            "country" => self.country = text(tokens)?,
            "mpaa" => self.mpaa = text(tokens)?,
            "certification" => self.certification = text(tokens)?,
            "tag" => self.tags.push(text(tokens)?),
            "imdbid" => self.imdb_id = text(tokens)?,
            "tmdbid" => self.tmdb_id = text(tokens)?,
            "tvdbid" => self.tvdb_id = text(tokens)?,
            "id" => self.id = text(tokens)?,
            "actor" => self.actors.push(actor(tokens)?),
            "set" => self.set.take(tokens, start)?,
            "ratings" => self.ratings(tokens)?,
            "uniqueid" => self.unique_ids.push(UniqueIdFields {
                provider: attribute(start, "type"),
                default: attribute(start, "default"),
                id: text(tokens)?,
            }),
            "showid" => self.show_ids.push(ShowIdFields {
                provider: attribute(start, "type"),
                season: attribute(start, "season"),
                id: text(tokens)?,
            }),
            "fileinfo" => self.file_info(tokens)?,
            _ => tokens.skip()?,
        }
        Ok(())
    }

    fn ratings(&mut self, tokens: &mut Tokens) -> Result<(), Error> {
        children(tokens, |tokens, start| {
            if start.name.local != "rating" {
                return tokens.skip();
            }
            self.ratings.push(rating(tokens, &start)?);
            Ok(())
        })?;
        Ok(())
    }

    fn file_info(&mut self, tokens: &mut Tokens) -> Result<(), Error> {
        children(tokens, |tokens, start| {
            if start.name.local != "streamdetails" {
                return tokens.skip();
            }
            children(tokens, |tokens, start| {
                match start.name.local {
                    "video" => self.video.push(video(tokens)?),
                    "audio" => self.audio_codecs.push(audio_codec(tokens)?),
                    _ => tokens.skip()?,
                }
                Ok(())
            })?;
            Ok(())
        })?;
        Ok(())
    }
}

impl SetFields {
    // A second set element changes what it holds and keeps the rest.
    fn take(&mut self, tokens: &mut Tokens, start: &Start) -> Result<(), Error> {
        if let Some(id) = last_attribute(start, "tmdbcolid") {
            self.tmdb_id = id.to_owned();
        }
        self.text = children(tokens, |tokens, start| {
            match start.name.local {
                "name" => self.name = text(tokens)?,
                _ => tokens.skip()?,
            }
            Ok(())
        })?;
        Ok(())
    }
}

fn actor(tokens: &mut Tokens) -> Result<ActorFields, Error> {
    let mut actor = ActorFields::default();
    children(tokens, |tokens, start| {
        match start.name.local {
            "name" => actor.name = text(tokens)?,
            "role" => actor.role = text(tokens)?,
            "thumb" => actor.thumb = text(tokens)?,
            "order" => actor.order = Some(whole(tokens, "order")?),
            _ => tokens.skip()?,
        }
        Ok(())
    })?;
    Ok(actor)
}

fn rating(tokens: &mut Tokens, start: &Start) -> Result<RatingFields, Error> {
    let mut rating = RatingFields::default();
    for (name, value) in &start.attributes {
        match name.local {
            "name" => rating.name = value.clone(),
            // Nobody reads these two, but a document where they are broken is
            // refused, like any other number that is none.
            "max" => {
                number("max", value)?;
            }
            "default" if !value.is_empty() => {
                numbers::truth(value.trim()).ok_or_else(|| Error::Value {
                    name: "default",
                    text: value.clone(),
                    expected: "true or false",
                })?;
            }
            _ => {}
        }
    }
    children(tokens, |tokens, start| {
        match start.name.local {
            "value" => rating.value = text(tokens)?,
            "votes" => rating.votes = whole(tokens, "votes")?,
            _ => tokens.skip()?,
        }
        Ok(())
    })?;
    Ok(rating)
}

fn video(tokens: &mut Tokens) -> Result<VideoFields, Error> {
    let mut video = VideoFields::default();
    children(tokens, |tokens, start| {
        match start.name.local {
            "width" => video.width = whole(tokens, "width")?,
            "height" => video.height = whole(tokens, "height")?,
            "codec" => video.codec = text(tokens)?,
            "durationinseconds" => video.seconds = number("durationinseconds", &text(tokens)?)?,
            _ => tokens.skip()?,
        }
        Ok(())
    })?;
    Ok(video)
}

fn audio_codec(tokens: &mut Tokens) -> Result<String, Error> {
    let mut codec = String::new();
    children(tokens, |tokens, start| {
        match start.name.local {
            "codec" => codec = text(tokens)?,
            _ => tokens.skip()?,
        }
        Ok(())
    })?;
    Ok(codec)
}

/// Goes through the rest of the element whose start was the last token.
/// `child` takes each child to its end. The answer is the element's own text,
/// without the text of its children.
pub(crate) fn children<'d>(
    tokens: &mut Tokens<'d>,
    mut child: impl FnMut(&mut Tokens<'d>, Start<'d>) -> Result<(), Error>,
) -> Result<String, Error> {
    let mut own = String::new();
    loop {
        match tokens.next()? {
            Some(Token::Start(start)) => child(tokens, start)?,
            Some(Token::Text(text)) => own.push_str(&text),
            Some(Token::Other) => {}
            Some(Token::End) | None => return Ok(own),
        }
    }
}

/// The element's own text, as the document has it.
pub(crate) fn text(tokens: &mut Tokens) -> Result<String, Error> {
    children(tokens, |tokens, _| tokens.skip())
}

// An empty element is a zero, and one with only white space is no number.
fn whole(tokens: &mut Tokens, name: &'static str) -> Result<i64, Error> {
    let text = text(tokens)?;
    if text.is_empty() {
        return Ok(0);
    }
    numbers::whole(text.trim()).ok_or(Error::Value {
        name,
        text,
        expected: "a whole number",
    })
}

fn number(name: &'static str, text: &str) -> Result<f64, Error> {
    if text.is_empty() {
        return Ok(0.0);
    }
    numbers::decimal(text.trim()).ok_or_else(|| Error::Value {
        name,
        text: text.to_owned(),
        expected: "a number",
    })
}

fn attribute(start: &Start, name: &str) -> String {
    last_attribute(start, name).unwrap_or_default().to_owned()
}

fn last_attribute<'s>(start: &'s Start, name: &str) -> Option<&'s str> {
    let held = start.attributes.iter().rev();
    held.into_iter()
        .find(|(held, _)| held.local == name)
        .map(|(_, value)| value.as_str())
}

/// The entries without the white space around them, and without the empty ones.
pub(crate) fn trimmed(entries: &[String]) -> Vec<String> {
    let entries = entries.iter().map(|entry| entry.trim());
    let filled = entries.filter(|entry| !entry.is_empty());
    filled.map(str::to_owned).collect()
}
