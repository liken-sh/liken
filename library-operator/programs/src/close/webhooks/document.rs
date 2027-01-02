//! The document that a receiver gets: each title with a video that the walk added or replaced. The
//! rows are those of the catalog, by the names of their columns, so a new column is in the document
//! too.

use std::collections::{BTreeMap, BTreeSet};
use std::io::{self, Write};
use std::time::SystemTime;

use serde::Serialize;
use serde_json::{Map, Value as Json};
use sqlite_client::Error;
use sqlite_client::rusqlite::Connection;
use volume::{Kind, Time};

use super::changes::{ADDED, ByItem};
use crate::catalog::identity::episode_id;
use crate::close::Close;
use crate::json;
use crate::notes::{FOLDERS, FULL, FileRows, rows, rows_of_a_file};
use crate::walk::asked_folders;

/// The change of a series that had a video before the walk.
const CHANGED: &str = "changed";

type Row = Map<String, Json>;

/// A film or a series. The episodes of a series come after everything else, because one can have
/// thousands of them.
#[derive(Serialize)]
struct Title {
    change: &'static str,
    table: &'static str,
    row: Row,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    files: Vec<FileRows>,
    /// The videos that the walk took away from a film. An episode has its own.
    #[serde(skip_serializing_if = "Option::is_none")]
    previous: Option<Vec<FileRows>>,
    genres: Vec<Row>,
    credits: Vec<Credit>,
    trailers: Vec<Row>,
    set: Option<Row>,
    franchises: Vec<Franchise>,
}

#[derive(Serialize)]
struct Episode {
    change: &'static str,
    row: Row,
    files: Vec<FileRows>,
    previous: Vec<FileRows>,
}

#[derive(Serialize)]
struct Credit {
    row: Row,
    contributor: Option<Row>,
}

#[derive(Serialize)]
struct Franchise {
    member: Row,
    franchise: Option<Row>,
}

/// An episode of a series, with the numbers that its id is made of.
struct Numbered {
    id: String,
    season: i64,
    episode: i64,
}

impl Numbered {
    /// The ids that the episode can have had before the walk: one for each id of its series.
    fn names(&self, series: &[String]) -> Vec<String> {
        let other = |alias: &String| episode_id(alias, self.season, self.episode);
        std::iter::once(self.id.clone())
            .chain(series.iter().map(other))
            .collect()
    }
}

impl Close<'_> {
    /// Writes the document, a title at a time, and returns how many it has.
    pub(super) fn write_titles(
        &self,
        into: &mut dyn Write,
        changes: &ByItem,
        started: SystemTime,
        finished: SystemTime,
    ) -> io::Result<usize> {
        #[derive(Serialize)]
        struct Head<'a> {
            namespace: &'a str,
            library: &'a str,
            kind: &'a str,
            job: &'a str,
            walk: &'a str,
            started: String,
            finished: String,
        }
        let asked = asked_folders(&self.program.environment);
        let scope = if asked.is_empty() { FULL } else { FOLDERS };
        let head = json::text(&Head {
            namespace: &self.namespace,
            library: &self.name,
            kind: &self.kind,
            job: &self.job,
            walk: changes.scope().unwrap_or(scope),
            started: Time::from(started).to_string(),
            finished: Time::from(finished).to_string(),
        })?;
        into.write_all(without_end(&head))?;
        into.write_all(br#","titles":["#)?;
        let mut written = 0;
        for (id, episodes) in self.read(|connection| self.titles(connection, changes))? {
            let found = self.read(|connection| self.title(connection, &id, changes))?;
            let Some((title, of_the_series)) = found else {
                continue;
            };
            if written > 0 {
                into.write_all(b",")?;
            }
            let title = json::text(&title)?;
            into.write_all(without_end(&title))?;
            if let Some((aliases, all)) = of_the_series {
                let changed = all.iter().filter(|episode| episodes.contains(&episode.id));
                self.write_episodes(into, changed, &aliases, changes)?;
            }
            into.write_all(b"}")?;
            written += 1;
        }
        into.write_all(b"]}")?;
        Ok(written)
    }

    fn write_episodes<'a>(
        &self,
        into: &mut dyn Write,
        episodes: impl Iterator<Item = &'a Numbered>,
        aliases: &[String],
        changes: &ByItem,
    ) -> io::Result<()> {
        let mut before = &br#","episodes":["#[..];
        for episode in episodes {
            let found =
                self.read(|connection| self.episode(connection, episode, aliases, changes))?;
            let Some(episode) = found else {
                continue;
            };
            into.write_all(before)?;
            json::write(&mut *into, &episode)?;
            before = b",";
        }
        // Without an episode, the series has no such key.
        if before == b"," {
            into.write_all(b"]")?;
        }
        Ok(())
    }

    fn read<T>(&self, work: impl FnOnce(&Connection) -> Result<T, Error>) -> io::Result<T> {
        self.catalog
            .read(work)
            .map_err(|error| io::Error::other(format!("reading what the walk changed: {error}")))
    }

    fn is_series(&self) -> bool {
        Kind::named(&self.kind) == Some(Kind::Series)
    }

    /// The titles of the videos that came, in the order of their ids, each with its episodes.
    fn titles(
        &self,
        connection: &Connection,
        changes: &ByItem,
    ) -> Result<BTreeMap<String, BTreeSet<String>>, Error> {
        let mut titles = BTreeMap::<String, BTreeSet<String>>::new();
        let series = "SELECT series FROM episodes WHERE library = ?1 AND id = ?2";
        for item in changes.items() {
            let of = if self.is_series() {
                self.texts(connection, series, item)?.pop()
            } else {
                None
            };
            match of {
                Some(series) if series.is_empty() => {}
                Some(series) => {
                    titles.entry(series).or_default().insert(item.to_owned());
                }
                // A file can also belong to the series itself.
                None => {
                    titles.entry(item.to_owned()).or_default();
                }
            }
        }
        titles.remove("");
        Ok(titles)
    }

    /// One title, and the names and the episodes of a series. None for a title that the catalog does
    /// not have.
    #[allow(clippy::type_complexity)]
    fn title(
        &self,
        connection: &Connection,
        id: &str,
        changes: &ByItem,
    ) -> Result<Option<(Title, Option<(Vec<String>, Vec<Numbered>)>)>, Error> {
        let table = if self.is_series() { "series" } else { "movies" };
        let of = |sql: &str| rows(connection, sql, [&self.library, id]);
        let by_id = format!("SELECT * FROM {table} WHERE library = ?1 AND id = ?2");
        let Some(row) = of(&by_id)?.pop() else {
            return Ok(None);
        };
        let aliases = self.texts(
            connection,
            "SELECT alias FROM aliases WHERE library = ?1 AND item = ?2",
            id,
        )?;
        let mut title = Title {
            change: ADDED,
            table,
            files: Vec::new(),
            previous: None,
            genres: of("SELECT * FROM genres WHERE library = ?1 AND item = ?2 ORDER BY rank")?,
            credits: self.credits(connection, id)?,
            trailers: of(
                "SELECT * FROM trailers WHERE library = ?1 AND item = ?2 ORDER BY provider, key",
            )?,
            set: match row.get("set_id").and_then(Json::as_str) {
                Some(set) if !set.is_empty() => rows(
                    connection,
                    "SELECT * FROM sets WHERE library = ?1 AND id = ?2",
                    [&self.library, set],
                )?
                .pop(),
                _ => None,
            },
            franchises: self.franchises(connection, id)?,
            row,
        };
        if self.is_series() {
            let episodes = self.episodes(connection, id)?;
            let mut had = changes.had("", &[vec![id.to_owned()], aliases.clone()].concat());
            for episode in &episodes {
                had.extend(changes.had(&episode.id, &episode.names(&aliases)));
            }
            if !had.is_empty() {
                title.change = CHANGED;
            }
            return Ok(Some((title, Some((aliases, episodes)))));
        }
        let names = [aliases, vec![id.to_owned()]].concat();
        let (change, gone) = changes.of(id, &names);
        title.change = change;
        title.previous = Some(previous(&gone, changes)?);
        title.files = self.files(connection, id, changes)?;
        Ok(Some((title, None)))
    }

    fn texts(&self, connection: &Connection, sql: &str, id: &str) -> Result<Vec<String>, Error> {
        let key = [&self.library, id];
        self.catalog.rows_in(connection, sql, key, |row| row.get(0))
    }

    /// The episodes of a series in the order in which a screen shows them.
    fn episodes(&self, connection: &Connection, series: &str) -> Result<Vec<Numbered>, Error> {
        let sql = "SELECT id, season, episode FROM episodes WHERE library = ?1 AND series = ?2 \
             ORDER BY season, episode, id";
        let key = [&self.library, series];
        self.catalog.rows_in(connection, sql, key, |row| {
            Ok(Numbered {
                id: row.get(0)?,
                season: row.get(1)?,
                episode: row.get(2)?,
            })
        })
    }

    fn episode(
        &self,
        connection: &Connection,
        episode: &Numbered,
        aliases: &[String],
        changes: &ByItem,
    ) -> Result<Option<Episode>, Error> {
        let sql = "SELECT * FROM episodes WHERE library = ?1 AND id = ?2";
        let Some(row) = rows(connection, sql, [&self.library, &episode.id])?.pop() else {
            return Ok(None);
        };
        let (change, gone) = changes.of(&episode.id, &episode.names(aliases));
        Ok(Some(Episode {
            change,
            row,
            files: self.files(connection, &episode.id, changes)?,
            previous: previous(&gone, changes)?,
        }))
    }

    /// Every file of an item, in the order of the paths.
    fn files(
        &self,
        connection: &Connection,
        item: &str,
        changes: &ByItem,
    ) -> Result<Vec<FileRows>, Error> {
        let sql = "SELECT path FROM file_items WHERE library = ?1 AND item = ?2 ORDER BY path";
        let mut files = Vec::new();
        for path in self.texts(connection, sql, item)? {
            let change = changes.files.get(path.as_str()).copied();
            let file = rows_of_a_file(connection, &self.library, &path)?;
            files.extend(file.map(|file| FileRows {
                change: change.unwrap_or_default().to_owned(),
                ..file
            }));
        }
        Ok(files)
    }

    /// The credits in the order of the billing, each with the person. A person without an entry in
    /// the library has none.
    fn credits(&self, connection: &Connection, item: &str) -> Result<Vec<Credit>, Error> {
        let sql = "SELECT * FROM credits WHERE library = ?1 AND item = ?2 ORDER BY billing";
        let credits = rows(connection, sql, [&self.library, item])?;
        let person = "SELECT * FROM contributors WHERE library = ?1 AND path = ?2";
        let with_people = credits.into_iter().map(|row| {
            let contributor = match row.get("contributor").and_then(Json::as_str) {
                Some(path) if !path.is_empty() => {
                    rows(connection, person, [&self.library, path])?.pop()
                }
                _ => None,
            };
            Ok(Credit { row, contributor })
        });
        with_people.collect()
    }

    /// The franchises of every library in the namespace that have the title by one of its ids.
    fn franchises(&self, connection: &Connection, item: &str) -> Result<Vec<Franchise>, Error> {
        let sql = "SELECT m.* FROM franchise_members m JOIN aliases a ON a.alias = m.alias \
             WHERE a.library = ?1 AND a.item = ?2 ORDER BY m.library, m.franchise, m.position";
        let members = rows(connection, sql, [&self.library, item])?;
        let franchise = "SELECT * FROM franchises WHERE library = ?1 AND id = ?2";
        let with_franchises = members.into_iter().map(|member| {
            let text = |column| {
                let value = member.get(column).and_then(Json::as_str);
                value.unwrap_or_default()
            };
            let id = [text("library"), text("franchise")];
            Ok(Franchise {
                franchise: rows(connection, franchise, id)?.pop(),
                member,
            })
        });
        with_franchises.collect()
    }
}

/// The videos that the walk took away, as they were before it. One whose rows the walk did not keep
/// has only its path, its size, and its time.
fn previous(gone: &[&str], changes: &ByItem) -> Result<Vec<FileRows>, Error> {
    let before = |path: &&str| match changes.before(path) {
        (Some(rows), _) => serde_json::from_str(rows.get()).map_err(Error::other),
        (None, video) => Ok(FileRows {
            row: Map::from_iter([
                ("path".to_owned(), (*path).into()),
                ("size_bytes".to_owned(), video.size.into()),
                ("modified".to_owned(), video.modified.into()),
            ]),
            ..FileRows::default()
        }),
    };
    gone.iter().map(before).collect()
}

/// An object without its last brace, so more keys can follow.
fn without_end(object: &[u8]) -> &[u8] {
    object.strip_suffix(b"}").unwrap_or(object)
}
