//! The gaps of the pictures. Each row is the file that is missing, the TMDb id of the title, the
//! season, and the episode, with 0 for the last two where there is none.

use super::{open, titles};
use crate::catalog::fact::{Art, Fact};

/// A title with no TMDb id is not in the gap. No provider could close it, and the gap would start a
/// Job for ever.
pub(super) fn of_a_title(fact: Fact) -> String {
    let art = art_of(fact);
    let of = |table: &str, scope: &str| {
        format!(
            "SELECT t.library AS library, t.path || '/{}' AS file, substr(a.alias, length('{scope}:tmdb:') + 1) AS tmdb \
             FROM {table} AS t JOIN aliases AS a \
             ON a.library = t.library AND a.item = t.id AND a.alias LIKE '{scope}:tmdb:%'",
            art.file
        )
    };
    let mut kinds = Vec::new();
    if art.movies {
        kinds.push(of("movies", "movie"));
    }
    if art.series {
        kinds.push(of("series", "series"));
    }
    format!(
        "SELECT file, tmdb, 0, 0 FROM ({}) AS wanted WHERE library = ?1 AND {}",
        kinds.join(" UNION ALL "),
        open(fact, "file", NO_FILE)
    )
}

const NO_FILE: &str = "file NOT IN (SELECT path FROM files WHERE files.library = ?1)";

/// The rows of each episode with its series and the TMDb id of that.
const EPISODES_WITH_IDS: &str = "FROM episodes AS e \
     JOIN series AS s ON s.library = e.library AND s.id = e.series \
     JOIN aliases AS a ON a.library = s.library AND a.item = s.id AND a.alias LIKE 'series:tmdb:%'";

/// One row for each season with an episode. The file is in the folder of the series.
pub(super) fn of_a_season(fact: Fact) -> String {
    format!(
        "SELECT file, tmdb, season, 0 FROM (SELECT DISTINCT s.library AS library, {} AS file, \
         substr(a.alias, length('series:tmdb:') + 1) AS tmdb, e.season AS season {EPISODES_WITH_IDS}\
         ) AS wanted WHERE library = ?1 AND {}",
        season_file(art_of(fact)),
        open(fact, "file", NO_FILE)
    )
}

fn season_file(art: Art) -> String {
    let file = art.file;
    format!(
        "s.path || '/' || CASE WHEN e.season = 0 THEN 'season-specials-{file}' \
         ELSE printf('season%02d-{file}', e.season) END"
    )
}

/// One row for each episode that has no picture of its own under any name. The file is the video.
pub(super) fn of_an_episode() -> String {
    let pictured = "item NOT IN (SELECT fi.item FROM file_items AS fi \
         JOIN files AS f ON f.library = fi.library AND f.path = fi.path \
         WHERE fi.library = ?1 AND f.type = 'image' AND f.role IN ('thumb', 'still'))";
    format!(
        "SELECT video, tmdb, season, episode FROM (SELECT e.library AS library, e.path AS video, e.id AS item, \
         substr(a.alias, length('series:tmdb:') + 1) AS tmdb, e.season AS season, e.episode AS episode \
         {EPISODES_WITH_IDS}) AS wanted WHERE library = ?1 AND {}",
        open(Fact::EpisodeThumb, "video", pictured)
    )
}

/// A season has the date of its first episode.
pub(super) fn releases(fact: Fact) -> Option<String> {
    let art = fact.art()?;
    Some(match fact {
        Fact::EpisodeThumb => {
            "SELECT library, path AS item, released FROM episodes WHERE library = ?1".to_owned()
        }
        Fact::SeasonPoster | Fact::SeasonBanner => format!(
            "SELECT e.library AS library, {} AS item, min(nullif(e.released, '')) AS released FROM episodes AS e \
             JOIN series AS s ON s.library = e.library AND s.id = e.series \
             WHERE e.library = ?1 GROUP BY e.library, s.path, e.season",
            season_file(art)
        ),
        _ => titles::releases(&format!("path || '/{}'", art.file)),
    })
}

fn art_of(fact: Fact) -> Art {
    fact.art().unwrap_or(Art {
        file: "",
        movies: false,
        series: false,
    })
}
