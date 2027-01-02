//! The gaps of the facts about the people.

use super::{counts_after_retry, open};
use crate::catalog::fact::Fact;

/// The folder of the people, which is the one item of the fact about the deaths.
const STORE: &str = ".contributors";

/// The one row is the folder, where the library has people and the last ask is a day old.
pub(super) fn deaths() -> String {
    format!(
        "SELECT '{STORE}' WHERE EXISTS (SELECT 1 FROM contributors WHERE library = ?1) \
         AND NOT EXISTS (SELECT 1 FROM attempts WHERE library = ?1 AND item = '{STORE}' \
         AND concern = 'contributor.deaths' AND at >= ?3 AND at >= ?4 AND {})",
        counts_after_retry("")
    )
}

/// A person with an id of TMDb or IMDb who lacks the one of TMDb, the date of birth, or any other
/// id. A person on the list of deaths is a gap once for each list, and the last column is 1 for one
/// who is a gap for no other reason.
pub(super) fn ids() -> String {
    let lacks = open(
        Fact::ContributorIds,
        "c.path",
        "t.id IS NULL OR c.born = '' OR NOT EXISTS (SELECT 1 FROM contributor_ids AS o \
         WHERE o.library = c.library AND o.path = c.path AND o.scheme != 'tmdb')",
    );
    let listed = format!(
        "SELECT d.item FROM attempts AS d LEFT JOIN attempts AS a \
         ON a.library = d.library AND a.item = d.item AND a.concern = 'contributor.ids' \
         WHERE d.library = ?1 AND d.concern = 'contributor.deaths' \
         AND d.item != '{STORE}' AND (a.at IS NULL OR a.at < d.at)"
    );
    format!(
        "SELECT c.path, coalesce(t.id, ''), coalesce(i.id, ''), CASE WHEN {lacks} THEN 0 ELSE 1 END \
         FROM contributors AS c \
         LEFT JOIN contributor_ids AS t ON t.library = c.library AND t.path = c.path AND t.scheme = 'tmdb' \
         LEFT JOIN contributor_ids AS i ON i.library = c.library AND i.path = c.path AND i.scheme = 'imdb' \
         WHERE c.library = ?1 AND (t.id IS NOT NULL OR i.id IS NOT NULL) AND (({lacks}) OR c.path IN ({listed}))"
    )
}

/// A person with a TMDb id and without the file that the column stands for.
pub(super) fn file(fact: Fact, column: &str) -> String {
    format!(
        "SELECT c.path, a.id, '' FROM contributors AS c \
         JOIN contributor_ids AS a ON a.library = c.library AND a.path = c.path AND a.scheme = 'tmdb' \
         WHERE c.library = ?1 AND {}",
        open(fact, "c.path", &format!("c.{column} = 0"))
    )
}

/// Every entry that holds an id of another entry, and every removed entry that no credit names.
pub(super) fn merge() -> String {
    format!(
        "SELECT path FROM (SELECT a.path AS path FROM contributor_ids AS a \
         JOIN (SELECT scheme, id FROM contributor_ids WHERE library = ?1 GROUP BY scheme, id HAVING count(*) > 1) AS shared \
         ON shared.scheme = a.scheme AND shared.id = a.id WHERE a.library = ?1 \
         UNION SELECT path FROM contributor_merges WHERE library = ?1 \
         AND path NOT IN (SELECT contributor FROM credits WHERE credits.library = ?1)) AS entries WHERE {}",
        open(Fact::ContributorMerge, "path", "1 = 1")
    )
}

/// Every title with a credit of a removed entry.
pub(super) fn credits_move() -> String {
    format!(
        "SELECT DISTINCT c.item FROM contributor_merges AS m \
         JOIN credits AS c ON c.library = m.library AND c.contributor = m.path WHERE m.library = ?1 AND {}",
        open(Fact::CreditsMove, "c.item", "1 = 1")
    )
}
