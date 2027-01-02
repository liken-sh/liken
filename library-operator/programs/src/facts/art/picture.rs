//! The kinds of pictures: the name of each file, and what each provider calls it.

use super::gap::Gap;
use crate::catalog::fact::Fact;

/// A picture that one fact finds.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Picture {
    pub fact: Fact,
    /// The name of the file. A season's has its number before it, and the still of an episode has
    /// the name of its video, so this is empty.
    file: &'static str,
}

/// A list of pictures at TMDb, and the size that a 1080p screen needs of them.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum OfTmdb {
    Posters,
    Backdrops,
    Logos,
    Stills,
}

impl OfTmdb {
    pub fn size(self) -> &'static str {
        match self {
            OfTmdb::Posters => "w780",
            OfTmdb::Backdrops => "w1280",
            OfTmdb::Logos => "w500",
            OfTmdb::Stills => "w300",
        }
    }
}

/// Whether the providers have the picture by the number of its season. A person can name another
/// show for that season.
pub fn asks_by_season(fact: Fact) -> bool {
    matches!(
        fact,
        Fact::SeasonPoster | Fact::SeasonBanner | Fact::EpisodeThumb
    )
}

impl Picture {
    pub fn of(fact: Fact) -> Self {
        Self {
            fact,
            file: fact.art().map_or("", |art| art.file),
        }
    }

    /// The name of the file. Kodi and Jellyfin read a season's pictures in the folder of the series.
    pub fn file_of(self, gap: &Gap) -> String {
        match (self.fact, gap.season) {
            (Fact::SeasonPoster | Fact::SeasonBanner, 0) => {
                format!("season-specials-{}", self.file)
            }
            (Fact::SeasonPoster | Fact::SeasonBanner, season) => {
                format!("season{season:02}-{}", self.file)
            }
            (Fact::EpisodeThumb, _) => {
                let video = gap.entry();
                let name = video
                    .strip_suffix(volume::names::extension(video))
                    .unwrap_or(video);
                format!("{name}-thumb.jpg")
            }
            _ => self.file.to_owned(),
        }
    }

    /// The languages to look for, the first one most, before any other one counts. The empty one is
    /// a picture without text. A screen draws the title over the backdrop, so a backdrop with the
    /// title in it would show it twice. Everything else has the title in it for a person to read.
    pub fn languages(self) -> [&'static str; 2] {
        match self.fact {
            Fact::Backdrop => ["", "en"],
            _ => ["en", ""],
        }
    }

    /// The list at TMDb, which has none of clear art, banners, landscapes, and discs.
    pub fn of_tmdb(self) -> Option<OfTmdb> {
        match self.fact {
            Fact::Poster | Fact::SeasonPoster => Some(OfTmdb::Posters),
            Fact::Backdrop => Some(OfTmdb::Backdrops),
            Fact::Logo => Some(OfTmdb::Logos),
            Fact::EpisodeThumb => Some(OfTmdb::Stills),
            _ => None,
        }
    }
}
