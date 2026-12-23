// The one read behind the two recency queries: movies and episodes off
// every library in one union, newest first by the query's own column.
// The bounded key selection runs before the payload reads, so titles,
// art, and JSON are read only for candidates that can enter the fold.

use rusqlite::{Connection, Row};

use super::{collect, item};
use crate::catalog::recency::{CANDIDATES, Candidate, PAGES};
use crate::catalog::{Order, Slot, Title, art};

/// The column an order names. The closed match is the whole of what may
/// reach the SQL text.
pub fn column(order: Order) -> &'static str {
    match order {
        Order::Released => "released",
        Order::Added => "added",
    }
}

/// At most `PAGES * CANDIDATES` candidates, newest first. The key union
/// joins episodes to their series before the limit, so an orphan cannot
/// displace a candidate that the payload read can return. `kind` keeps a
/// movie first when the order column, `library`, and `id` are equal.
pub fn candidates(connection: &Connection, order: Order) -> rusqlite::Result<Vec<Candidate>> {
    let sql = candidate_sql(order);
    let limit = (PAGES * CANDIDATES) as i64;
    collect(connection, &sql, &[&limit], candidate)
}

fn candidate_sql(order: Order) -> String {
    format!(
        "WITH candidate_keys AS MATERIALIZED (\
           SELECT movies.library, movies.id, movies.released, movies.added, \
                  0 AS kind, '' AS series, 0 AS season, 0 AS episode \
           FROM movies \
           UNION ALL \
           SELECT episodes.library, episodes.id, episodes.released, episodes.added, \
                  1 AS kind, episodes.series, episodes.season, episodes.episode \
           FROM episodes JOIN series ON series.library = episodes.library \
           AND series.id = episodes.series \
           ORDER BY {key} DESC, library, id, kind LIMIT ?1\
         ) \
         SELECT * FROM (\
           SELECT {movie_columns}, keys.library, keys.added, 'movies' AS kind, \
                  '' AS series, 0 AS season, 0 AS episode, \
                  '' AS series_title, '' AS series_art, '' AS series_released, \
                  0 AS series_duration, '' AS series_rating, '[]' AS series_arts, \
                  keys.{key} AS ordering, keys.kind AS tie_kind \
           FROM candidate_keys AS keys \
           JOIN movies ON movies.library = keys.library AND movies.id = keys.id \
           WHERE keys.kind = 0 \
           UNION ALL \
           SELECT {episode_columns}, keys.library, keys.added, 'episodes' AS kind, \
                  {in_series}, \
                  keys.{key} AS ordering, keys.kind AS tie_kind \
           FROM candidate_keys AS keys \
           JOIN episodes ON episodes.library = keys.library AND episodes.id = keys.id \
           JOIN series ON series.library = keys.library AND series.id = keys.series \
           WHERE keys.kind = 1\
         ) ORDER BY ordering DESC, library, id, tie_kind",
        movie_columns = MOVIE_COLUMNS,
        episode_columns = EPISODE_COLUMNS,
        in_series = IN_SERIES,
        key = column(order),
    )
}

// These payload columns have the order `item::title` reads. An episode
// has no content rating or tagline of its own, so those positions are
// empty strings.
const MOVIE_COLUMNS: &str = "movies.id, movies.title, movies.released, movies.art, \
                             movies.duration, \
                             IFNULL(movies.content_rating, json_extract(movies.body, '$.contentRating')), \
                             IFNULL(movies.tagline, json_extract(movies.body, '$.tagline'))";
pub const EPISODE_COLUMNS: &str = "episodes.id, episodes.title, episodes.released, episodes.art, \
                               episodes.duration, '', ''";

/// Where an episode is in its series, and the series' own row, which an
/// episode candidate reads after its library, its arrival, and its kind.
pub const IN_SERIES: &str = "episodes.series, episodes.season, episodes.episode, \
                             series.title, series.art, series.released, series.duration, \
                             IFNULL(series.content_rating, \
                                    json_extract(series.body, '$.contentRating')), \
                             series.arts";

/// How many columns [`candidate`] reads, so a read that selects more after
/// them counts its own from there.
pub const WIDTH: usize = item::WIDTH + 12;

/// One candidate from those columns.
pub fn candidate(row: &Row<'_>) -> rusqlite::Result<Candidate> {
    let mut title = item::title(row)?;
    // The columns the union selects after the ones every list reads.
    let at = |column: usize| item::WIDTH + column;
    let library: String = row.get(at(0))?;
    let kind: String = row.get(at(2))?;
    if kind == "movies" {
        return Ok(Candidate::Movie {
            slot: Slot::of(&library, "movies", title),
        });
    }
    let series = Title {
        id: row.get(at(3))?,
        title: row.get(at(6))?,
        art: row.get(at(7))?,
        released: row.get(at(8))?,
        duration: row.get(at(9))?,
        rating: item::text(row, at(10))?,
        tagline: String::new(),
    };
    // The series row comes with every episode candidate, so the still an
    // episode with no art of its own draws is decided here, once, for
    // every strip a recency query feeds.
    title.art = art::still(
        &title.art,
        &series.art,
        &item::strings(&item::text(row, at(11))?),
    );
    Ok(Candidate::Episode {
        library,
        episode: title,
        added: row.get(at(1))?,
        season: row.get(at(4))?,
        number: row.get(at(5))?,
        series,
    })
}
