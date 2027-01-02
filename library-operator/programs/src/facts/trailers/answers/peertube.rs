//! A PeerTube server finds videos by words. So a video counts only where its name has the title.

use volume::ledger::Trailer;

use super::{Asked, scored};
use crate::facts::SELF;
use crate::facts::trailers::list::File;
use crate::facts::trailers::names::{self, folded};
use crate::facts::trailers::score::Match;
use crate::providers::Failed;
use crate::providers::peertube::{BLOCK, PeerTube, Video, VideoFile};

pub fn trailers(client: &PeerTube, asked: &Asked) -> Result<Vec<Trailer>, Failed> {
    if asked.title.is_empty() {
        return Ok(Vec::new());
    }
    let videos = client.search(asked.title)?;
    Ok(videos
        .into_iter()
        .filter_map(|video| trailer(client, video, asked))
        .collect())
}

fn trailer(client: &PeerTube, video: Video, asked: &Asked) -> Option<Trailer> {
    let named = names::read(&video.name);
    if !named.kind.is_recorded() {
        return None;
    }
    let found = Match::of(
        folded(named.title) == folded(asked.title),
        named.year,
        asked.year,
    );
    let kind = named.kind;
    let trailer = Trailer {
        path: SELF.to_owned(),
        provider: BLOCK.name.to_owned(),
        site: BLOCK.name.to_owned(),
        url: client.page_of(&video),
        published: names::day(&video.published_at).to_owned(),
        // A search doesn't say the height, and the name often does.
        resolution: names::height(&video.name),
        key: video.uuid,
        name: video.name,
        language: video.language.id,
        ..Trailer::default()
    };
    scored(trailer, kind, found, asked, false)
}

pub fn files(client: &PeerTube, key: &str) -> Result<Vec<File>, Failed> {
    let file = |file: VideoFile| File {
        address: file.file_download_url,
        height: file.resolution.id,
        size: file.size,
    };
    Ok(client.files(key)?.into_iter().map(file).collect())
}
