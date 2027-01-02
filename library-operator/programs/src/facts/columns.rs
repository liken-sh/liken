//! Which columns each fact owns.
//!
//! The walk writes whole rows. A fact writes only its own columns, so two phases that work on one
//! title at the same time never write the same one. Two nodes that wrote one row merge it column by
//! column.

use std::collections::BTreeMap;

use sqlite_client::rusqlite::types::Value;
use volume::names::Kind;

use crate::catalog::fact::Fact;
use crate::catalog::files::{self, FileRow};
use crate::catalog::gaps::TEXT_SUBTITLES;
use crate::catalog::items::{Header, json};
use crate::catalog::people::{CONTRIBUTORS, CREDITS, ContributorRow, id_rows};
use crate::catalog::table::{Row, Statement, Stored, Table, rows_of};
use crate::catalog::titles::{GENRES, THEMES, TRAILERS};
use crate::cells;
use crate::walk::Rows;

/// What a fact writes of a folder that it changed.
#[derive(Debug, Default, PartialEq)]
pub struct Owned {
    /// The rows that the volume holds now. They are marked before they are written, so the prune of
    /// a walk that read the folder before the fact wrote it keeps them.
    pub marks: Vec<Row>,
    pub statements: Vec<Statement>,
}

impl Owned {
    fn and(mut self, other: Self) -> Self {
        self.marks.extend(other.marks);
        self.statements.extend(other.statements);
        self
    }
}

/// The columns and the rows that a fact owns, from a folder as the walk reads it.
pub fn owned(fact: Fact, kind: Kind, library: &str, rows: &Rows) -> Owned {
    let of = Columns {
        kind,
        library,
        rows,
    };
    match fact {
        Fact::Probe => of.probe(),
        Fact::Trickplay => of.videos(&["trickplay"], |file| cells![file.trickplay.clone()]),
        Fact::Arrival => of.arrival(),
        Fact::Credits => of
            .bodies()
            .and(of.sets(&CREDITS, &rows.credits, |row| &row.item)),
        Fact::CreditsMove => of.sets(&CREDITS, &rows.credits, |row| &row.item),
        Fact::Trailer => of.sets(&TRAILERS, &rows.trailers, |row| &row.item),
        // One set for each video, so a span that its provider dropped goes.
        Fact::Marks => Owned {
            marks: Vec::new(),
            statements: files::replace_marks(library, &rows.files, &rows.marks),
        },
        Fact::Dialogue => Owned {
            marks: rows_of(library, &rows.dialogue),
            statements: files::replace_dialogue(library, &rows.files, &rows.dialogue),
        }
        .and(of.themes())
        .and(of.themes_of_the_episodes()),
        Fact::Overview
        | Fact::Tagline
        | Fact::Certification
        | Fact::RatingTmdb
        | Fact::RatingImdb
        | Fact::RatingRottenTomatoes
        | Fact::RatingMetacritic
        | Fact::AlternateTitles => of.bodies().and(of.themes()),
        Fact::Keywords | Fact::Color => of.themes(),
        Fact::ContributorIds
        | Fact::ContributorBiography
        | Fact::ContributorHeadshot
        | Fact::ContributorMerge => of.people(),
        _ if fact.art().is_some() => of.pictures(),
        // The other facts have no column of their own. After a new id, the folder is read again as
        // a whole, because the id is the key of its rows.
        _ => Owned::default(),
    }
}

struct Columns<'a> {
    kind: Kind,
    library: &'a str,
    rows: &'a Rows,
}

impl Columns<'_> {
    fn statements(statements: Vec<Statement>) -> Owned {
        Owned {
            marks: Vec::new(),
            statements,
        }
    }

    fn items(&self) -> &'static str {
        match self.kind {
            Kind::Series => "series",
            Kind::Movies | Kind::Franchises => "movies",
        }
    }

    /// The header of every title of the folder, which is one movie or one series.
    fn titles(&self) -> impl Iterator<Item = &Header> {
        let movies = self.rows.movies.iter().map(|row| &row.header);
        movies.chain(self.rows.series.iter().map(|row| &row.header))
    }

    fn episodes(&self) -> impl Iterator<Item = &Header> {
        self.rows.episodes.iter().map(|row| &row.header)
    }

    fn update(
        &self,
        table: &str,
        columns: &[&str],
        key: &str,
        values: Vec<Value>,
        of: &str,
    ) -> Statement {
        let sets: Vec<String> = columns
            .iter()
            .map(|column| format!("{column} = ?"))
            .collect();
        let sql = format!(
            "UPDATE {table} SET {} WHERE library = ? AND {key} = ?",
            sets.join(", ")
        );
        Statement::new(
            sql,
            [values, cells![self.library.to_owned(), of.to_owned()]].concat(),
        )
    }

    /// The same columns of the titles and of the episodes.
    fn of_every_item(&self, columns: &[&str], values: impl Fn(&Header) -> Vec<Value>) -> Owned {
        let titles = self.titles().map(|item| (self.items(), item));
        let all = titles.chain(self.episodes().map(|item| ("episodes", item)));
        Self::statements(
            all.map(|(table, item)| self.update(table, columns, "id", values(item), &item.id))
                .collect(),
        )
    }

    fn of_files<'a>(
        &self,
        files: impl Iterator<Item = &'a FileRow>,
        columns: &[&str],
        values: impl Fn(&FileRow) -> Vec<Value>,
    ) -> Owned {
        Self::statements(
            files
                .map(|file| self.update("files", columns, "path", values(file), &file.path))
                .collect(),
        )
    }

    fn videos(&self, columns: &[&str], values: impl Fn(&FileRow) -> Vec<Value>) -> Owned {
        self.of_files(files::videos(&self.rows.files), columns, values)
    }

    /// What ffprobe read, and the length of an item whose `.nfo` file says none. `probed` closes the
    /// gap at once.
    fn probe(&self) -> Owned {
        let of_the_kind = |kind| {
            self.rows
                .files
                .iter()
                .filter(move |file| file.category == kind)
        };
        let texts = of_the_kind(files::SUBTITLE).filter(|file| is_text_subtitle(&file.path));
        let probed = of_the_kind(files::VIDEO)
            .chain(of_the_kind(files::AUDIO))
            .chain(texts);
        let columns = [
            "video_codec",
            "audio_codec",
            "width",
            "height",
            "duration_ms",
            "probed",
            "credits_chapter_ms",
            "intro_chapter_start_ms",
            "intro_chapter_end_ms",
            "dialogue",
            "events",
        ];
        let streams = self.of_files(probed, &columns, |file| {
            cells![
                file.video_codec.clone(),
                file.audio_codec.clone(),
                file.width,
                file.height,
                file.duration_ms,
                file.probed,
                file.credits_chapter_ms,
                file.intro_chapter_start_ms,
                file.intro_chapter_end_ms,
                file.dialogue.clone(),
                file.events,
            ]
        });
        let streams = streams
            .and(Self::statements(files::replace_streams(
                self.library,
                &self.rows.streams,
            )))
            .and(self.of_every_item(&["duration"], |item| cells![item.duration]));
        // The length of a film is a part of the score of its themes.
        if self.kind == Kind::Movies {
            streams.and(self.themes())
        } else {
            streams
        }
    }

    fn arrival(&self) -> Owned {
        self.videos(&["arrived"], |file| cells![file.arrived])
            .and(self.of_every_item(&["added"], |item| cells![item.added]))
    }

    /// What the `.nfo` file of the title says, and its genres. The episodes have files of their own.
    fn bodies(&self) -> Owned {
        let movies = self.rows.movies.iter().map(|row| {
            let body = &row.body;
            (
                &row.header,
                json(body),
                &body.content_rating,
                &body.tagline,
                &body.ratings,
            )
        });
        let series = self.rows.series.iter().map(|row| {
            let body = &row.body;
            (
                &row.header,
                json(body),
                &body.content_rating,
                &body.tagline,
                &body.ratings,
            )
        });
        let columns = ["body", "nfo_facts", "content_rating", "tagline", "rating"];
        let bodies = movies
            .chain(series)
            .map(|(item, body, certificate, tagline, ratings)| {
                let values = cells![
                    body,
                    item.nfo_facts.clone(),
                    certificate.clone(),
                    tagline.clone(),
                    nfo::wall_rating(ratings),
                ];
                self.update(self.items(), &columns, "id", values, &item.id)
            });
        Self::statements(bodies.collect())
            .and(self.sets(&GENRES, &self.rows.genres, |row| &row.item))
    }

    /// The rows of each title as one set.
    fn sets<S: Stored>(&self, table: &'static Table, rows: &[S], item: fn(&S) -> &String) -> Owned {
        self.sets_of(self.titles(), table, rows, item)
    }

    fn sets_of<'a, S: Stored>(
        &self,
        items: impl Iterator<Item = &'a Header>,
        table: &'static Table,
        rows: &[S],
        item: fn(&S) -> &String,
    ) -> Owned {
        let mut by_item: BTreeMap<&str, Vec<Row>> = BTreeMap::new();
        for row in rows {
            by_item
                .entry(item(row))
                .or_default()
                .push(row.row(self.library));
        }
        let mut replaced = |item: &Header| {
            table.replace(
                self.library,
                &item.id,
                by_item.remove(item.id.as_str()).unwrap_or_default(),
            )
        };
        Owned {
            marks: rows_of(self.library, rows),
            statements: items.flat_map(&mut replaced).collect(),
        }
    }

    /// The themes of the title. Its plot, tagline, genres, votes, keywords, and length are in their
    /// score, so each fact that writes one of those writes the themes.
    fn themes(&self) -> Owned {
        self.sets(&THEMES, &self.rows.themes, |row| &row.item)
    }

    fn themes_of_the_episodes(&self) -> Owned {
        self.sets_of(self.episodes(), &THEMES, &self.rows.themes, |row| &row.item)
    }

    /// The pictures of the folder, and the lists of them at the title and at each episode.
    fn pictures(&self) -> Owned {
        let pictures = self
            .rows
            .files
            .iter()
            .filter(|file| file.category == files::IMAGE);
        let rows: Vec<Row> = pictures
            .flat_map(|file| {
                std::iter::once(file.row(self.library)).chain(file.links(self.library))
            })
            .collect();
        Owned {
            statements: rows.iter().cloned().map(Statement::from).collect(),
            marks: rows,
        }
        .and(self.of_every_item(&["art", "arts"], |item| {
            cells![item.art.clone(), item.arts_as_json()]
        }))
    }

    fn people(&self) -> Owned {
        let columns = ["born", "died", "died_found", "biography", "headshot"];
        let values = |person: &ContributorRow| {
            cells![
                person.born.clone(),
                person.died.clone(),
                person.died_found.clone(),
                person.biography,
                person.headshot,
            ]
        };
        let people = self.rows.contributors.iter();
        let people = people.map(|person| {
            self.update(
                "contributors",
                &columns,
                "path",
                values(person),
                &person.path,
            )
        });
        let ids = id_rows(self.library, &self.rows.contributor_ids);
        Owned {
            marks: ids.clone(),
            statements: people.chain(ids.into_iter().map(Statement::from)).collect(),
        }
    }
}

/// The rows of a person that the credits just made. A person who is there already keeps their row,
/// because its columns belong to the facts about people.
pub fn new_person(library: &str, rows: &Rows) -> Owned {
    let people = rows_of(library, &rows.contributors);
    let ids = id_rows(library, &rows.contributor_ids);
    let insert = |row: &Row| {
        Statement::new(
            CONTRIBUTORS.insert_new(),
            Statement::from(row.clone()).params,
        )
    };
    Owned {
        statements: people
            .iter()
            .map(insert)
            .chain(ids.iter().cloned().map(Statement::from))
            .collect(),
        marks: [people, ids].concat(),
    }
}

/// Whether the probe reads the text of a subtitle file.
fn is_text_subtitle(path: &str) -> bool {
    let path = path.to_lowercase();
    TEXT_SUBTITLES
        .iter()
        .any(|extension| path.ends_with(extension))
}

#[cfg(test)]
mod tests;
