//! The franchises of a repository: a folder for each one, with its `franchise.yaml`.
//!
//! A franchise is an opinion about a story, so the file has the films and the series only by the ids
//! of a provider, and links to pictures. The pictures go to a volume of their own.

mod art;

use std::path::{Path, PathBuf};

use volume::Kind;
use volume::franchise::{self, Entry, Franchise, Season, Span};

pub use art::fetch_art;

use super::listing::{self, list};
use super::pictures::beside_a_title;
use crate::catalog::franchises::{
    Calendar, Era, FranchiseBody, FranchiseMemberRow, FranchiseRow, FranchiseRunRow,
};
use crate::catalog::identity::{slug, sort_key};
use crate::catalog::items::Header;

const FILE: &str = "franchise.yaml";

/// The rows of a repository.
#[derive(Debug, Default)]
pub struct Franchises {
    pub franchises: Vec<FranchiseRow>,
    pub members: Vec<FranchiseMemberRow>,
    pub runs: Vec<FranchiseRunRow>,
    /// The folders whose file breaks a rule of the schema.
    pub unidentified: Vec<String>,
    /// What could not be read, and why. No row that is missing because of it may leave the catalog.
    pub unread: Vec<(PathBuf, String)>,
}

/// Reads every franchise of a repository, with the pictures that its folder on the other volume has.
pub fn read(repository: &Path, art: &Path) -> Franchises {
    let mut found = Franchises::default();
    let names = match folders(repository) {
        Ok(names) => names,
        Err(error) => {
            found
                .unread
                .push((repository.to_owned(), error.to_string()));
            return found;
        }
    };
    for name in names {
        match file_of(repository, &name) {
            Ok(Some(Ok(franchise))) => found.add(&name, franchise, art),
            Ok(Some(Err(_))) => found.unidentified.push(name),
            Ok(None) => {}
            Err(error) => found
                .unread
                .push((repository.join(name).join(FILE), error.to_string())),
        }
    }
    found
}

fn folders(repository: &Path) -> std::io::Result<Vec<String>> {
    let entries = list(repository)?.entries.into_iter();
    let folders =
        entries.filter(|entry| entry.is_folder() && !volume::names::skip_name(&entry.name));
    Ok(folders.map(|entry| entry.name).collect())
}

/// The file of a folder, or why the schema refuses it. None for a folder without one.
#[allow(clippy::type_complexity)]
fn file_of(
    repository: &Path,
    name: &str,
) -> std::io::Result<Option<Result<Franchise, volume::Error>>> {
    let file = listing::read(&repository.join(name).join(FILE))?;
    Ok(file.map(|file| Franchise::parse(&file)))
}

impl Franchises {
    fn add(&mut self, name: &str, franchise: Franchise, art: &Path) {
        let id = format!("franchise:name:{}", slug(name, 0));
        let (poster, pictures) = self.pictures(art, name);
        for (entry, position) in franchise.order.iter().zip(1..) {
            self.members.push(member(&id, position, entry));
            for season in &entry.seasons {
                self.runs.extend(runs(&id, position, season));
            }
        }
        self.franchises.push(FranchiseRow {
            header: Header {
                id,
                kind: Kind::Franchises.name().to_owned(),
                path: name.to_owned(),
                sort_key: sort_key(&franchise.name).to_owned(),
                slug: slug(&franchise.name, 0),
                title: franchise.name,
                art: poster,
                arts: pictures,
                ..Header::default()
            },
            body: FranchiseBody {
                universe: franchise.universe,
                calendar: franchise.calendar.map(|calendar| Calendar {
                    unit: calendar.unit,
                    zero: calendar.zero,
                    before: calendar.before,
                    after: calendar.after,
                }),
                eras: franchise
                    .eras
                    .into_iter()
                    .map(|era| Era {
                        name: era.name,
                        from: year(era.from),
                        to: year(era.to),
                    })
                    .collect(),
                sources: franchise.sources,
            },
        });
    }

    /// The poster and all pictures of a franchise, by their paths on the volume of the pictures. A
    /// franchise whose pictures nobody has fetched has no folder there.
    fn pictures(&mut self, art: &Path, name: &str) -> (String, Vec<String>) {
        let folder = art.join(name);
        match list(&folder) {
            Ok(listing) => {
                let (poster, all) = beside_a_title(&listing);
                let path = |picture: &str| format!("{name}/{picture}");
                (
                    poster.map(path).unwrap_or_default(),
                    all.into_iter().map(path).collect(),
                )
            }
            Err(error) => {
                if error.kind() != std::io::ErrorKind::NotFound {
                    self.unread.push((folder, error.to_string()));
                }
                Default::default()
            }
        }
    }
}

/// JSON has no infinite number, so one counts as not given.
fn year(given: Option<f64>) -> f64 {
    given.filter(|year| year.is_finite()).unwrap_or_default()
}

fn member(franchise: &str, position: i64, entry: &Entry) -> FranchiseMemberRow {
    let kind = if entry.movie.is_empty() {
        "series"
    } else {
        "movie"
    };
    let time =
        |end: fn(&Span) -> Option<f64>| entry.time.as_ref().and_then(end).unwrap_or_default();
    FranchiseMemberRow {
        franchise: franchise.to_owned(),
        position,
        kind: kind.to_owned(),
        alias: format!("{kind}:{}", entry.reference()),
        title: entry.title.clone(),
        released: entry.released.clone(),
        release_year: entry.release_year(),
        timed: entry.time.is_some(),
        time_from: time(|time| time.from),
        time_to: time(|time| time.to),
        universes: crate::catalog::items::json(&entry.universes),
    }
}

/// A whole season is one row with the episode 0.
fn runs(franchise: &str, position: i64, season: &Season) -> Vec<FranchiseRunRow> {
    let row = |season, episode| FranchiseRunRow {
        franchise: franchise.to_owned(),
        position,
        season,
        episode,
    };
    if season.episodes.is_empty() {
        return vec![row(season.season.unwrap_or_default(), 0)];
    }
    let codes = season.episodes.iter();
    codes
        .filter_map(|code| franchise::episodes(code))
        .flat_map(|(season, episodes)| episodes.map(move |episode| row(season, episode)))
        .collect()
}

#[cfg(test)]
mod tests;
