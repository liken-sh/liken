//! The pictures of Fanart.tv. One answer has every picture of a title.

use volume::names::Kind;

use super::Asked;
use crate::catalog::fact::Fact;
use crate::facts::art::choice::Candidate;
use crate::providers::Failed;
use crate::providers::fanart::{Fanart, Image, Images};

/// The language of a picture without text.
const NO_TEXT: &str = "00";
/// The season of a picture that is for each of them.
const EVERY_SEASON: &str = "all";

pub fn candidates(client: &Fanart, asked: &Asked) -> Result<Vec<Candidate>, Failed> {
    let (id, season) = match asked.kind {
        // A series is there only by its id at TheTVDB.
        Kind::Series => asked.shows.on("tvdb", asked.id("tvdb"), asked.gap.season),
        Kind::Movies | Kind::Franchises => {
            let ids = [asked.gap.tmdb.trim(), asked.id("tmdb"), asked.id("imdb")];
            (
                ids.into_iter()
                    .find(|id| !id.is_empty())
                    .unwrap_or_default()
                    .to_owned(),
                0,
            )
        }
    };
    if id.is_empty() {
        return Ok(Vec::new());
    }
    let images = client.images(asked.kind, &id)?.unwrap_or_default();
    Ok(list(images, asked.picture.fact, season)
        .into_iter()
        .filter_map(candidate)
        .collect())
}

fn list(images: Images, fact: Fact, season: i64) -> Vec<Image> {
    let of_the_season = |list: Vec<Image>| {
        let season = season.to_string();
        list.into_iter()
            .filter(|image| image.season == season || image.season == EVERY_SEASON)
            .collect()
    };
    let first = |one: Vec<Image>, other| if one.is_empty() { other } else { one };
    match fact {
        Fact::Poster => images.posters,
        Fact::Backdrop => images.backgrounds,
        Fact::Logo => first(images.hd_logos, images.logos),
        Fact::Clearart => first(images.hd_clearart, images.clearart),
        Fact::Banner => images.banners,
        Fact::Landscape => images.thumbs,
        Fact::Discart => images.discs,
        Fact::SeasonPoster => of_the_season(images.season_posters),
        Fact::SeasonBanner => of_the_season(images.season_banners),
        _ => Vec::new(),
    }
}

fn candidate(image: Image) -> Option<Candidate> {
    let language = if image.lang == NO_TEXT {
        String::new()
    } else {
        image.lang
    };
    // The likes are a small whole number in a text.
    let votes = image.likes.trim().parse::<i32>().map_or(0.0, f64::from);
    (!image.url.trim().is_empty()).then_some(Candidate {
        address: image.url,
        language,
        votes,
    })
}
