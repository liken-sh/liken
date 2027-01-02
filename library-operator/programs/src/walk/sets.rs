//! The sets of films. A set has no folder: its row is made of the films in it, so every film is read
//! first.

use std::collections::{BTreeMap, BTreeSet};

use sqlite_client::rusqlite::OptionalExtension;
use volume::Kind;

use super::reading::earlier;
use crate::catalog::Catalog;
use crate::catalog::identity::{slug, sort_key};
use crate::catalog::items::{Header, MovieBody, MovieRow, SETS, SetRow};
use crate::catalog::table::{Statement, Stored};
use crate::cells;

/// The id of the set that a film is in, or an empty text. The `.nfo` file can have the id of the
/// collection at TMDB, and a set that a person named has only its name.
pub fn id_of(tmdb: &str, name: &str) -> String {
    if !tmdb.is_empty() {
        return format!("set:tmdb:{tmdb}");
    }
    match slug(name, 0) {
        slug if slug.is_empty() => slug,
        slug => format!("set:name:{slug}"),
    }
}

/// The sets of the films that a walk read, by their id.
#[derive(Debug, Default)]
pub(super) struct Sets(BTreeMap<String, Member>);

/// The film that a set has its name, its picture, and its release from: the first one that came out.
#[derive(Clone, Debug, Default)]
struct Member {
    movie: String,
    name: String,
    released: String,
    art: String,
    /// When the first film of the set came, whichever that is.
    added: i64,
}

impl Member {
    fn set(&self, id: &str) -> SetRow {
        SetRow {
            header: Header {
                id: id.to_owned(),
                kind: Kind::Movies.name().to_owned(),
                title: self.name.clone(),
                sort_key: sort_key(&self.name).to_owned(),
                slug: slug(&self.name, 0),
                released: self.released.clone(),
                added: self.added,
                art: self.art.clone(),
                ..Header::default()
            },
        }
    }
}

impl Sets {
    pub fn add(&mut self, movies: &[MovieRow]) {
        for movie in movies.iter().filter(|movie| !movie.set_id.is_empty()) {
            let Header {
                id,
                released,
                art,
                added,
                ..
            } = &movie.header;
            let film = Member {
                movie: id.clone(),
                name: movie.body.collection.clone(),
                released: released.clone(),
                art: art.clone(),
                added: *added,
            };
            let held = self
                .0
                .entry(movie.set_id.clone())
                .or_insert_with(|| film.clone());
            let added = earlier(held.added, film.added);
            if (&film.released, &film.movie) < (&held.released, &held.movie) {
                *held = film;
            }
            held.added = added;
        }
    }

    pub fn rows(&self) -> Vec<SetRow> {
        self.0.iter().map(|(id, member)| member.set(id)).collect()
    }
}

/// Makes the row of each set again from its films in the catalog, and deletes a set without one.
/// This is for a program that read a few films and not the others.
pub fn derive(catalog: &Catalog, library: &str, ids: &BTreeSet<String>) -> Result<(), String> {
    for id in ids.iter().filter(|id| !id.is_empty()) {
        let first = "SELECT released, art, \
             (SELECT min(CASE WHEN added > 0 THEN added END) FROM movies WHERE library = ?1 AND set_id = ?2), body \
             FROM movies WHERE library = ?1 AND set_id = ?2 ORDER BY released, id LIMIT 1";
        let member = catalog.read(|connection| {
            let found = connection
                .prepare_cached(first)?
                .query_row([library, id], |row| {
                    let body: String = row.get(3)?;
                    Ok(Member {
                        movie: String::new(),
                        name: serde_json::from_str::<MovieBody>(&body)
                            .map(|body| body.collection)
                            .unwrap_or_default(),
                        released: row.get(0)?,
                        art: row.get(1)?,
                        added: row.get::<_, Option<i64>>(2)?.unwrap_or_default(),
                    })
                });
            Ok(found.optional()?)
        });
        let statement = match member.map_err(|error| error.to_string())? {
            Some(member) => Statement::from(member.set(id).row(library)),
            None => Statement::new(SETS.delete(1), cells![library.to_owned(), id.clone()]),
        };
        catalog
            .apply(&[statement])
            .map_err(|error| error.to_string())?;
    }
    Ok(())
}

/// Every set of a library, and the sets that its films name.
pub fn derive_all(catalog: &Catalog, library: &str) -> Result<(), String> {
    let ids = "SELECT set_id FROM movies WHERE library = ?1 AND set_id != '' UNION SELECT id FROM sets WHERE library = ?1";
    let ids = catalog
        .column(ids, &[library.to_owned().into()])
        .map_err(|error| error.to_string())?;
    derive(catalog, library, &ids.into_iter().collect())
}
