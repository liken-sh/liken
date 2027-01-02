//! Everything that the crate makes of one document, as JSON.

use nfo::*;
use serde_json::{Map, Value, json};

pub fn answer(document: &[u8]) -> Value {
    let movie = read_movie(document);
    let (shows, skipped) = read_season_shows(document, 4);
    let shows: Map<_, _> = shows
        .into_iter()
        .map(|(provider, show)| (provider, json!([show.id, show.season])))
        .collect();
    let declared = skipped
        .iter()
        .any(|line| line.contains("the document declares"));
    let skipped = match declared {
        true => vec!["declared".to_owned()],
        false => skipped,
    };
    let actors: Vec<_> = cast(document)
        .into_iter()
        .map(|actor| [actor.name, actor.role, actor.order.to_string(), actor.thumb])
        .collect();
    let crew = crew(document);
    let mut answer = json!({
        "movie": or_error(&movie, shown_movie),
        "series": or_error(&read_series(document), shown_series),
        "episodes": or_error(&read_episodes(document), |episodes| {
            episodes.iter().map(shown_episode).collect()
        }),
        "stream": or_error(&read_stream(document), shown_stream),
        "seasons": [shows, skipped],
        "cast": actors,
        "crew": [crew.directors, crew.writers],
        "ids": ids(document),
        "tagline": tagline(document),
        "defaultID": has_default_id(document),
        "root": has_root_element(document),
        "ratingChanged": rating_changed(document, 7.1),
        "noFact": holds_no_fact(document),
        "tags": or_error(&tags(document), |tags| json!(tags)),
        "edits": edits(document),
    });
    if let Ok(movie) = movie {
        let minimal = minimal(ROOT_MOVIE, &movie.title);
        answer["minimal"] = bytes(&minimal);
    }
    answer
}

fn or_error<T>(result: &Result<T, Error>, show: impl Fn(&T) -> Value) -> Value {
    match result {
        Ok(value) => show(value),
        Err(error) => {
            let text = match error {
                Error::NoRoot => "no root".to_owned(),
                Error::Version(_) => "version".to_owned(),
                Error::Encoding(_) => "encoding".to_owned(),
                Error::Value { .. } => "value".to_owned(),
                _ => error.to_string(),
            };
            json!({ "error": text })
        }
    }
}

// Text, or the bytes in hex where they are no text.
fn bytes(bytes: &[u8]) -> Value {
    match std::str::from_utf8(bytes) {
        Ok(text) => json!(text),
        Err(_) => {
            let digits: String = bytes.iter().map(|byte| format!("{byte:02x}")).collect();
            json!({ "hex": digits })
        }
    }
}

fn shown_movie(movie: &Movie) -> Value {
    json!({
        "title": movie.title, "year": movie.year, "released": movie.released, "ids": movie.ids,
        "plot": movie.plot, "tagline": movie.tagline, "cast": shown_cast(&movie.cast),
        "directors": movie.directors, "writers": movie.writers, "studios": movie.studios,
        "genres": movie.genres, "country": movie.country, "contentRating": movie.content_rating,
        "ratings": shown_ratings(&movie.ratings),
        "wall": wall_rating(&movie.ratings).map(|rating| rating.to_string()),
        "set": [movie.set_tmdb_id, movie.set_name], "duration": movie.duration,
        "stated": movie.stated, "stream": shown_stream(&movie.stream), "tags": movie.tags,
        "votes": movie.imdb_votes, "answered": fact_list(&movie.answered),
    })
}

fn shown_series(series: &Series) -> Value {
    json!({
        "title": series.title, "year": series.year, "released": series.released,
        "ids": series.ids, "plot": series.plot, "tagline": series.tagline,
        "cast": shown_cast(&series.cast), "creators": series.creators, "studios": series.studios,
        "genres": series.genres, "country": series.country,
        "contentRating": series.content_rating, "ratings": shown_ratings(&series.ratings),
        "tags": series.tags, "votes": series.imdb_votes, "answered": fact_list(&series.answered),
    })
}

fn shown_episode(episode: &Episode) -> Value {
    json!({
        "title": episode.title, "season": episode.season, "episode": episode.episode,
        "released": episode.released, "ids": episode.ids, "plot": episode.plot,
        "directors": episode.directors, "writers": episode.writers,
        "cast": shown_cast(&episode.cast), "ratings": shown_ratings(&episode.ratings),
        "duration": episode.duration, "stream": shown_stream(&episode.stream),
        "answered": fact_list(&episode.answered),
    })
}

fn shown_cast(cast: &[CastMember]) -> Value {
    cast.iter()
        .map(|member| json!([member.name, member.role]))
        .collect()
}

fn shown_ratings(ratings: &Ratings) -> Value {
    let shown = ratings
        .iter()
        .map(|(site, score)| (site.clone(), json!(score.to_string())));
    Value::Object(shown.collect())
}

fn shown_stream(stream: &Stream) -> Value {
    json!({
        "width": stream.width, "height": stream.height, "video": stream.video_codec,
        "audio": stream.audio_codec, "ms": stream.duration_ms, "present": stream.present(),
    })
}

// What the edits write. The length of the document picks one of three, so a
// group is written with values, with values that need care, and with none.
struct Written {
    overview: Overview,
    tagline: &'static str,
    certification: &'static str,
    score: f64,
    votes: i64,
    cast: Vec<Actor>,
    directors: Vec<String>,
    writers: Vec<String>,
    info: FileInfo,
}

fn texts(texts: &[&str]) -> Vec<String> {
    texts.iter().map(|text| (*text).to_owned()).collect()
}

fn actor(name: &str, role: &str, order: i64, thumb: &str) -> Actor {
    Actor {
        name: name.to_owned(),
        role: role.to_owned(),
        order,
        thumb: thumb.to_owned(),
    }
}

fn audio(codec: &str, channels: i64, language: &str) -> AudioStream {
    AudioStream {
        codec: codec.to_owned(),
        channels,
        language: language.to_owned(),
    }
}

fn subtitle(language: &str) -> SubtitleStream {
    SubtitleStream {
        language: language.to_owned(),
    }
}

fn written(variant: usize) -> Written {
    match variant {
        0 => Written {
            overview: Overview {
                plot: "A keeper watches the harbor.".to_owned(),
                genres: texts(&["Drama", "Crime"]),
                studios: texts(&["Harbor Light Pictures"]),
                creators: texts(&["Dale Morrow"]),
                premiered: "1936-02-05".to_owned(),
                runtime_minutes: 87,
            },
            tagline: "Mind the light.",
            certification: "PG",
            score: 7.1,
            votes: 1200,
            cast: vec![
                actor("Owen Hale", "Pilot", 0, "https://example.org/a?b=1&c=2"),
                actor("Tess Quill", "", 1, ""),
            ],
            directors: texts(&["Mara Quill"]),
            writers: texts(&["Ada", "Bo"]),
            info: FileInfo {
                video: vec![VideoStream {
                    codec: "hevc".to_owned(),
                    aspect: "1.78".to_owned(),
                    width: 1920,
                    height: 1080,
                    seconds: 5400,
                    hdr_type: "hdr10".to_owned(),
                }],
                audio: vec![audio("dts", 6, "eng"), audio("<a&b>'\"", 0, "")],
                subtitles: vec![subtitle("eng"), subtitle("")],
            },
        },
        1 => Written {
            overview: Overview {
                plot: "One <b>\n\nTwo & \"three\"\n  four\r\nfive]]>".to_owned(),
                genres: texts(&["Sci-Fi & Fantasy"]),
                ..Overview::default()
            },
            tagline: "İ & ']]>",
            certification: "<12>",
            score: 10.0,
            votes: 0,
            cast: vec![actor("A\nB & C", "<x>", 12, "")],
            directors: Vec::new(),
            writers: Vec::new(),
            info: FileInfo {
                video: vec![VideoStream::default()],
                ..FileInfo::default()
            },
        },
        _ => Written {
            overview: Overview::default(),
            tagline: "",
            certification: "",
            score: 0.05,
            votes: 0,
            cast: Vec::new(),
            directors: Vec::new(),
            writers: Vec::new(),
            info: FileInfo::default(),
        },
    }
}

impl Written {
    fn elements(&self, fact: Fact) -> Vec<String> {
        match fact {
            Fact::Overview => overview_elements(&self.overview),
            Fact::Tagline => vec![text_element("tagline", self.tagline)],
            Fact::Certification => vec![text_element("mpaa", self.certification)],
            Fact::Rating(site) => vec![rating_element(site, self.score, self.votes)],
            Fact::Credits => credits_elements(&self.cast, &self.directors, &self.writers),
        }
    }
}

fn hash(document: &[u8], group: &Group) -> Value {
    or_error(&group_hash(document, group), |hash| {
        json!(hash.as_deref().unwrap_or_default())
    })
}

fn edited(result: Result<Vec<u8>, Error>, group: &Group) -> Value {
    or_error(
        &result,
        |document| json!({ "document": bytes(document), "hash": hash(document, group) }),
    )
}

fn edits(document: &[u8]) -> Value {
    let variant = document.len() % 3;
    let written = written(variant);
    let mut edits = Map::new();
    for fact in Fact::ALL {
        let group = fact.group();
        let result = edit_group(document, &group, &written.elements(fact));
        let entry = json!({ "held": hash(document, &group), "edited": edited(result, &group) });
        edits.insert(fact.name().to_owned(), entry);
    }
    let group = overview_group_with_tagline();
    let held = json!({ "held": hash(document, &group) });
    edits.insert("overview with tagline".to_owned(), held);

    let id = unique_id_element("tmdb", "1001", !has_default_id(document));
    for (name, element, replacement) in [
        ("uniqueid", Element::with("uniqueid", "type", "tmdb"), id),
        (
            "fileinfo",
            Element::named("fileinfo"),
            file_info_element(&written.info),
        ),
    ] {
        let group = Group {
            parent: None,
            owned: vec![element.clone()],
        };
        let result = edit_element(document, &element, &replacement);
        edits.insert(name.to_owned(), edited(result, &group));
    }

    let add = match variant {
        1 => Vec::new(),
        _ => texts(&["heist", "cat & mouse"]),
    };
    let mut drop = texts(&["heist"]);
    let held = tags(document).unwrap_or_default();
    if let Some(first) = held.first().filter(|_| variant != 0) {
        drop.extend([held[held.len() / 2].clone(), first.clone()]);
    }
    let group = Group {
        parent: None,
        owned: vec![Element::named("tag")],
    };
    let result = edit_tags(document, &add, &drop);
    edits.insert("tags".to_owned(), edited(result, &group));
    Value::Object(edits)
}
