//! TMDb has the videos of a title by its id. It has no files, only the keys of two other sites.

use volume::ledger::Trailer;

use super::{Asked, scored};
use crate::facts::SELF;
use crate::facts::trailers::names::{self, Kind};
use crate::facts::trailers::score::Match;
use crate::providers::Failed;
use crate::providers::tmdb::{BLOCK, Tmdb, Video};

pub fn trailers(client: &Tmdb, asked: &Asked) -> Result<Vec<Trailer>, Failed> {
    let Some(id) = asked.tmdb.parse().ok().filter(|id| *id > 0) else {
        return Ok(Vec::new());
    };
    let videos = client.videos(asked.kind, id)?;
    Ok(videos
        .into_iter()
        .filter_map(|video| trailer(video, asked))
        .collect())
}

fn trailer(video: Video, asked: &Asked) -> Option<Trailer> {
    let (site, address) = match video.site.as_str() {
        "YouTube" => ("youtube", "https://www.youtube.com/watch?v="),
        "Vimeo" => ("vimeo", "https://vimeo.com/"),
        _ => return None,
    };
    let kind = match video.kind.as_str() {
        "Trailer" => Kind::Trailer,
        "Teaser" => Kind::Teaser,
        "Clip" => Kind::Clip,
        _ => Kind::Other,
    };
    if !kind.is_recorded() {
        return None;
    }
    let trailer = Trailer {
        path: SELF.to_owned(),
        provider: BLOCK.name.to_owned(),
        url: format!("{address}{}", video.key),
        key: video.key,
        site: site.to_owned(),
        name: video.name,
        language: video.language,
        official: video.official,
        published: names::day(&video.published_at).to_owned(),
        resolution: video.size,
        ..Trailer::default()
    };
    scored(trailer, kind, Match::ById, asked, !video.official)
}
