// The two reads behind the films the viewers and the critics disagreed
// on. The first walks every film for its scores, which only the body
// holds, so a page makes it once for both sides. The second reads the
// rows of the films one side liked more, each by its primary key.

use rusqlite::Connection;

use super::{collect, item};
use crate::catalog::Slot;
use crate::catalog::reception::{Scored, Scores, Side, liked_more};

// The sites the rule reads, by the names the .nfo files give them.
const IMDB: &str = "imdb";
const METACRITIC: &str = "metacritic";
const TOMATOMETER: &str = "tomatometerallcritics";

/// Every film that holds all three scores. A film with one of them
/// missing, or in a form that is no number, is left out.
pub fn scored(connection: &Connection) -> rusqlite::Result<Vec<Scored>> {
    // One call for the three scores, because SQLite reads the whole body
    // for each call it makes.
    let sql = format!(
        "SELECT library, id, \
                json_extract(body, '$.ratings.{IMDB}', '$.ratings.{METACRITIC}', \
                                   '$.ratings.{TOMATOMETER}') \
         FROM movies"
    );
    let films = collect(connection, &sql, &[], |row| {
        let Some(scores) = scores(&item::text(row, 2)?) else {
            return Ok(None);
        };
        Ok(Some(Scored {
            library: row.get(0)?,
            id: row.get(1)?,
            scores,
        }))
    })?;
    Ok(films.into_iter().flatten().collect())
}

// The three scores out of 100, from the JSON array the read makes of them.
fn scores(json: &str) -> Option<Scores> {
    let read: [Option<f64>; 3] = serde_json::from_str(json).ok()?;
    let [imdb, metacritic, tomatometer] = read;
    Some(Scores {
        imdb: (imdb? * 10.0).round() as i64,
        metacritic: metacritic?.round() as i64,
        tomatometer: tomatometer?.round() as i64,
    })
}

// The films arrive as one JSON array of pairs, in the order the answer
// takes.
const SQL: &str = "\
SELECT {columns}, movies.library, chosen.key FROM json_each(?1) AS chosen \
CROSS JOIN movies \
  ON movies.library = chosen.value ->> 0 AND movies.id = chosen.value ->> 1 \
ORDER BY chosen.key";

/// The slots of the films this side liked more, the widest disagreement
/// first, each with its scores.
pub fn titles(
    connection: &Connection,
    films: &[Scored],
    side: Side,
) -> rusqlite::Result<Vec<Slot>> {
    let films = liked_more(films, side);
    let keys: Vec<(&str, &str)> = films
        .iter()
        .map(|film| (film.library.as_str(), film.id.as_str()))
        .collect();
    let keys = serde_json::json!(keys).to_string();
    // `json_each` has an `id` column of its own.
    let columns = item::COLUMNS.replacen("id,", "movies.id,", 1);
    let sql = SQL.replace("{columns}", &columns);
    collect(connection, &sql, &[&keys], |row| {
        let library: String = row.get(item::WIDTH)?;
        let place: i64 = row.get(item::WIDTH + 1)?;
        Ok(Slot {
            scores: films.get(place as usize).map(|film| film.scores),
            ..Slot::of(&library, "movies", item::title(row)?)
        })
    })
}
