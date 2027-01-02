//! The gaps of the facts about a movie or a series.

use super::{not_attempted, not_found_yet, open, or_released_since};
use crate::catalog::fact::Fact;
use crate::catalog::identity::Scope;

/// The titles that a provider knows, with these columns. A fact can't ask about another one, and the
/// identity comes first.
fn known(columns: &str) -> String {
    format!(
        "SELECT library, {columns} FROM movies WHERE id NOT LIKE 'movie:path:%' \
         UNION ALL SELECT library, {columns} FROM series WHERE id NOT LIKE 'series:path:%'"
    )
}

fn of_known_titles(columns: &str, condition: &str) -> String {
    format!(
        "SELECT id FROM ({}) AS items WHERE library = ?1 AND {condition}",
        known(columns)
    )
}

/// A title without an id of one of the providers that can name it.
pub(super) fn identity() -> String {
    let missing: Vec<String> = [Scope::Movie, Scope::Series]
        .iter()
        .flat_map(|scope| {
            let name = scope.name();
            scope.providers().iter().map(move |provider| {
                format!(
                    "(id LIKE '{name}:%' AND id NOT IN (SELECT item FROM aliases \
                     WHERE aliases.library = ?1 AND alias LIKE '{name}:{provider}:%'))"
                )
            })
        })
        .collect();
    format!(
        "SELECT id FROM (SELECT library, id FROM movies UNION ALL SELECT library, id FROM series) AS items \
         WHERE library = ?1 AND {}",
        open(Fact::Identity, "id", &missing.join(" OR "))
    )
}

/// A title whose `.nfo` file does not answer the fact.
pub(super) fn nfo(fact: Fact) -> String {
    of_known_titles("id, nfo_facts", &open(fact, "id", &unanswered(fact)))
}

fn unanswered(fact: Fact) -> String {
    format!("instr(nfo_facts, ',{},') = 0", fact.name())
}

/// This fact reads the episodes too. One whose file holds another episode is left out, because the
/// ledger names the file, and it can name only one of them.
///
/// A rating can also be older than the dataset that the container has (?7). One that another program
/// wrote has no attempt and would never open again, so it is a gap once where ?7 is over 0. The
/// report binds 0 and doesn't count those.
pub(super) fn rating_imdb() -> String {
    let missing = format!(
        "{} OR id IN (SELECT item FROM attempts WHERE attempts.library = ?1 \
         AND concern = 'rating.imdb' AND at < ?2 AND dataset_modified < ?7) \
         OR (?7 > 0 AND id NOT IN (SELECT item FROM attempts WHERE attempts.library = ?1 \
         AND concern = 'rating.imdb'))",
        unanswered(Fact::RatingImdb)
    );
    format!(
        "SELECT id FROM ({} UNION ALL SELECT library, id, nfo_facts FROM episodes WHERE ?8 = 1 AND library = ?1 \
         AND series NOT LIKE 'series:path:%' \
         AND path NOT IN (SELECT path FROM episodes WHERE library = ?1 GROUP BY path HAVING count(*) > 1)\
         ) AS items WHERE library = ?1 AND {}",
        known("id, nfo_facts"),
        open(Fact::RatingImdb, "id", &missing)
    )
}

/// A title with no row in the credits, whatever actors its `.nfo` file has.
pub(super) fn credits() -> String {
    let missing = "id NOT IN (SELECT item FROM credits WHERE credits.library = ?1)";
    of_known_titles("id", &open(Fact::Credits, "id", missing))
}

/// A title with an IMDb id and no answer. The titles of a film rarely change, so an answer stands
/// until somebody asks again.
pub(super) fn alternate_titles() -> String {
    let on_imdb = "id IN (SELECT item FROM aliases WHERE aliases.library = ?1 \
         AND (alias GLOB 'movie:imdb:*' OR alias GLOB 'series:imdb:*'))";
    let missing = not_found_yet(Fact::AlternateTitles, "id");
    of_known_titles(
        "id",
        &format!(
            "{on_imdb} AND {}",
            open(Fact::AlternateTitles, "id", &missing)
        ),
    )
}

/// Every title, because people add keywords to one for years.
pub(super) fn keywords() -> String {
    of_known_titles("id", &open(Fact::Keywords, "id", "1"))
}

/// Every title, because a provider gains trailers and drops them.
pub(super) fn trailer() -> String {
    let due = not_attempted(Fact::Trailer, "id") + &or_released_since(Fact::Trailer, "id");
    of_known_titles("id", &format!("({due})"))
}

/// The sites that a trailer can be fetched from.
pub const FETCHED_SITES: [&str; 2] = ["archive", "peertube"];

/// A title with a trailer that can be fetched and with no trailer file in its folder. Also a refresh
/// asks only for a title without a file: a provider can rank another trailer first now, and the
/// folder would get a second one.
pub(super) fn trailer_file() -> String {
    let folders = "SELECT library, id, path FROM movies WHERE id NOT LIKE 'movie:path:%' AND path NOT IN ('', '.') \
         UNION ALL SELECT library, id, path FROM series WHERE id NOT LIKE 'series:path:%' AND path NOT IN ('', '.')";
    let with_a_file = format!(
        "SELECT folders.id FROM ({folders}) AS folders JOIN files ON files.library = folders.library \
         AND (files.path = folders.path OR (files.path >= folders.path || '/' AND files.path < folders.path || '0')) \
         WHERE folders.library = ?1 AND files.present = 1 AND files.role = 'trailer'"
    );
    let fetched = format!(
        "id IN (SELECT item FROM trailers WHERE trailers.library = ?1 AND site IN ('{}'))",
        FETCHED_SITES.join("','")
    );
    format!(
        "SELECT id FROM ({folders}) AS titles WHERE library = ?1 AND id NOT IN ({with_a_file}) AND {}",
        open(Fact::TrailerFile, "id", &fetched)
    )
}

/// The release date of each title, with the item as this SQL names it.
pub(super) fn releases(item: &str) -> String {
    format!(
        "SELECT library, {item} AS item, released FROM movies WHERE library = ?1 \
         UNION ALL SELECT library, {item}, released FROM series WHERE library = ?1"
    )
}

/// The count of titles without a TMDb id that wait for a person to choose, in the library ?1.
pub const WAITING: &str = "SELECT count(*) FROM attempts WHERE library = ?1 AND concern = 'identity' \
     AND result = 'candidates' AND item NOT IN (SELECT item FROM aliases WHERE aliases.library = ?1 \
     AND (alias LIKE 'movie:tmdb:%' OR alias LIKE 'series:tmdb:%'))";

/// The count of titles that TMDb could not name.
pub const UNRESOLVED: &str = "SELECT count(*) FROM attempts WHERE library = ?1 AND concern = 'identity' \
     AND result = 'nothing' AND item NOT IN (SELECT item FROM aliases WHERE aliases.library = ?1 \
     AND (alias LIKE 'movie:tmdb:%' OR alias LIKE 'series:tmdb:%'))";

/// The count of attempts that found the work of somebody else: an element that another program
/// changed, or an entry of a person that somebody edited.
pub const FIGHTS: &str =
    "SELECT count(*) FROM attempts WHERE library = ?1 AND result IN ('fight', 'held')";
