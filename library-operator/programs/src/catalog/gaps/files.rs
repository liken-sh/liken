//! The gaps of the facts about a video, or about the film that holds it.

use super::{counts_after_retry, not_found_yet, open, or_released_since, tried_again};
use crate::catalog::fact::Fact;

/// The main videos that are there.
const MAIN_VIDEOS: &str = "library = ?1 AND type = 'video' AND present = 1 AND role = 'primary'";

/// The extensions of the subtitle files that are text.
pub const TEXT_SUBTITLES: [&str; 4] = [".ass", ".srt", ".ssa", ".vtt"];

/// The names that ffprobe gives the subtitle streams that are text.
const TEXT_CODECS: &str = "('subrip','srt','ass','ssa','webvtt','mov_text','text')";

/// A file that no probe read, or that changed since. The probe writes the column itself, so it
/// closes its own gap.
pub(super) fn probe() -> String {
    let texts = TEXT_SUBTITLES
        .map(|extension| format!("lower(path) LIKE '%{extension}'"))
        .join(" OR ");
    format!(
        "SELECT path FROM files WHERE library = ?1 \
         AND (type IN ('video','audio') OR (type = 'subtitle' AND ({texts}))) AND present = 1 AND {}",
        open(Fact::Probe, "path", "probed != modified")
    )
}

/// A video with no entry in the arrival ledger.
pub(super) fn arrival() -> String {
    format!(
        "SELECT path FROM files WHERE library = ?1 AND type = 'video' AND present = 1 AND {}",
        open(Fact::Arrival, "path", "arrived = 0")
    )
}

/// The main videos with a length and a codec that can be read, with what a worker needs to order
/// them.
fn readable_videos(fact: Fact, and: &str, missing: &str) -> String {
    format!(
        "SELECT path, size_bytes, duration_ms, arrived FROM files WHERE {MAIN_VIDEOS} \
         AND duration_ms > 0 AND video_codec != '' {and}AND {}",
        open(fact, "path", missing)
    )
}

/// A video with no tiles, or an HDR video with tiles and no found attempt: the walk drops the
/// attempt of tiles that were made with an earlier tone mapping, and the tiles stay until there are
/// better ones.
pub(super) fn trickplay() -> String {
    let hdr = "SELECT path FROM streams WHERE library = ?1 AND kind = 'video' \
         AND (color_transfer IN ('smpte2084', 'arib-std-b67') \
         OR (dolby_vision = 1 AND color_transfer = '' AND depth > 8))";
    let earlier = not_found_yet(Fact::Trickplay, "path");
    readable_videos(
        Fact::Trickplay,
        "",
        &format!("trickplay = '' OR (path IN ({hdr}) AND {earlier})"),
    )
}

/// A video of a title with an actor whose headshot is there. The cast of an episode is that of its
/// series.
pub(super) fn appearances() -> String {
    let cast = "SELECT c.item FROM credits AS c JOIN contributors AS p \
         ON p.library = c.library AND p.path = c.contributor \
         WHERE c.library = ?1 AND c.part = 'actor' AND p.headshot = 1";
    let of_a_cast = format!(
        "AND path IN (SELECT path FROM file_items WHERE library = ?1 AND item IN (\
         {cast} UNION ALL SELECT id FROM episodes WHERE library = ?1 AND series IN ({cast}))) "
    );
    readable_videos(
        Fact::Appearances,
        &of_a_cast,
        &not_found_yet(Fact::Appearances, "path"),
    )
}

/// Every video with no answer, also one whose marks a database has.
pub(super) fn titles() -> String {
    readable_videos(Fact::Titles, "", &not_found_yet(Fact::Titles, "path"))
}

/// A video with a text in it or beside it. The newest is first, so a new film never waits for the
/// others.
pub(super) fn dialogue() -> String {
    format!(
        "SELECT path FROM files WHERE {MAIN_VIDEOS} \
         AND (path IN (SELECT path FROM streams WHERE streams.library = ?1 AND kind = 'subtitle' \
         AND codec IN {TEXT_CODECS}) OR path IN (SELECT path FROM dialogue WHERE dialogue.library = ?1)) \
         AND {} ORDER BY arrived DESC, path",
        open(
            Fact::Dialogue,
            "path",
            &not_found_yet(Fact::Dialogue, "path")
        )
    )
}

/// A film with tiles beside one of its main videos, the newest first.
pub(super) fn color() -> String {
    format!(
        "SELECT id FROM movies WHERE library = ?1 \
         AND id IN (SELECT item FROM file_items WHERE file_items.library = ?1 \
         AND path IN (SELECT path FROM files WHERE files.{MAIN_VIDEOS} AND trickplay != '')) \
         AND {} ORDER BY added DESC, id",
        open(Fact::Color, "id", &not_found_yet(Fact::Color, "id"))
    )
}

/// Every video with a length, of a title that a provider knows. The databases gain marks over time,
/// most in the first days, so an attempt stands 1 day for a work that is at most 7 days old, and 7
/// days for one that is at most 90 days old.
pub(super) fn marks() -> String {
    let releases = marks_releases();
    let (counts, tried) = (counts_after_retry("a."), tried_again());
    format!(
        "SELECT path FROM files WHERE {MAIN_VIDEOS} AND duration_ms > 0 \
         AND path IN (SELECT path FROM file_items WHERE library = ?1 AND item IN (\
         SELECT id FROM movies WHERE library = ?1 AND id NOT LIKE 'movie:path:%' \
         UNION ALL SELECT e.id FROM episodes AS e JOIN series AS s ON s.library = e.library AND s.id = e.series \
         WHERE e.library = ?1 AND s.id NOT LIKE 'series:path:%')) \
         AND (path NOT IN (SELECT a.item FROM attempts AS a \
         LEFT JOIN ({releases}) AS r ON r.library = a.library AND r.item = a.item \
         WHERE a.library = ?1 AND a.concern = 'marks' AND a.at >= ?4 AND {counts} \
         AND ((a.result IN {tried} AND a.at >= ?3) OR (a.result NOT IN {tried} AND a.at >= CASE \
         WHEN r.released >= date(?6, '-7 days') THEN ?7 \
         WHEN r.released >= date(?6, '-90 days') THEN ?8 ELSE ?2 END))){})",
        or_released_since(Fact::Marks, "path")
    )
}

/// A file with two episodes has the later date of the two, which is the one that still gains marks.
pub(super) fn marks_releases() -> String {
    "SELECT links.library, links.path AS item, MAX(works.released) AS released FROM file_items AS links \
     JOIN (SELECT library, id, released FROM movies WHERE library = ?1 \
     UNION ALL SELECT library, id, released FROM episodes WHERE library = ?1) AS works \
     ON works.library = links.library AND works.id = links.item \
     WHERE links.library = ?1 AND works.released != '' GROUP BY links.library, links.path"
        .to_owned()
}
