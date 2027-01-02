//! The pictures that a library doesn't have.

use sqlite_client::rusqlite::params_from_iter;

use crate::catalog::fact::Fact;
use crate::catalog::gaps;
use crate::facts::Work;

/// One picture to find.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Gap {
    /// Its path, or that of the video for the still of an episode. The ledger and the attempt have
    /// the last part of it.
    pub key: String,
    /// The id of the title at TMDb.
    pub tmdb: String,
    pub season: i64,
    pub episode: i64,
}

impl Gap {
    pub fn folder(&self) -> &str {
        self.key.rsplit_once('/').map_or("", |(folder, _)| folder)
    }

    pub fn entry(&self) -> &str {
        self.key
            .rsplit_once('/')
            .map_or(&self.key, |(_, entry)| entry)
    }
}

pub fn gaps(work: &Work, fact: Fact) -> Result<Vec<Gap>, String> {
    let params = gaps::params(fact, &work.library, work.clock.now(), work.reopened(fact));
    let rows = work.catalog.read(|connection| {
        let mut statement = connection.prepare_cached(gaps::query(fact))?;
        let rows = statement.query_map(params_from_iter(&params), |row| {
            Ok(Gap {
                key: row.get(0)?,
                tmdb: row.get(1)?,
                season: row.get(2)?,
                episode: row.get(3)?,
            })
        })?;
        Ok(rows.collect::<Result<Vec<Gap>, _>>()?)
    });
    let rows = rows.map_err(|error| {
        format!(
            "reading the {} gap of {}: {error}",
            fact.name(),
            work.library
        )
    })?;
    // A key that starts with a slash is of a title whose path is not in this copy yet. Its picture
    // would be written at the root of the library.
    let has_a_place =
        |gap: &Gap| !gap.key.is_empty() && !gap.key.starts_with('/') && !gap.tmdb.is_empty();
    Ok(rows.into_iter().filter(has_a_place).collect())
}
