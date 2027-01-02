//! The read of the folder of a film.

use std::collections::BTreeSet;
use std::path::Path;

use volume::Kind;
use volume::names::extras_folder_name;

use super::classes::{Place, class_of};
use super::ledgers::Folder;
use super::listing::{self, name_of};
use super::names::{provider_ids, title_and_year};
use super::pictures::beside_a_title;
use super::reading::Reading;
use super::{sets, titles};
use crate::catalog::files::FileItem;
use crate::catalog::identity::{Scope, folder_key, item_id};
use crate::catalog::items::{Header, MovieBody, MovieRow, aliases_of};
use crate::themes::score::Subject;

const FILE: &str = "movie.nfo";

impl Reading<'_> {
    pub(super) fn movie(&mut self, folder: &Path) {
        let name = name_of(folder);
        let Ok(document) = listing::read(&folder.join(FILE)) else {
            // Without its identity, a title would have a second id.
            self.rows.read_error = true;
            return;
        };
        let read = document
            .as_deref()
            .and_then(|document| nfo::read_movie(document).ok())
            .filter(|movie| !movie.title.is_empty());
        let is_from_the_file = read.is_some();
        let mut movie = read.unwrap_or_default();
        let by_name = provider_ids(&name);
        let is_identified = if is_from_the_file {
            movie.ids = titles::with_ids_of_the_name(movie.ids, by_name);
            true
        } else {
            let (title, year) = title_and_year(&name);
            movie.title = if title.is_empty() {
                name.clone()
            } else {
                title
            };
            (movie.year, movie.released, movie.ids) = (year, titles::released_in(year), by_name);
            year > 0 || !movie.ids.is_empty()
        };
        let title = if is_identified {
            movie.title.clone()
        } else {
            name.clone()
        };

        let key = folder_key(&name);
        let id = item_id(Scope::Movie, &movie.ids, &key);
        let videos = self.videos(folder);
        let arrivals = self.arrivals(folder, &videos);
        let listing = self.list(folder);
        let (art, arts) = beside_a_title(&listing);
        let place = |picture: &str| self.folders.relative(&folder.join(picture));
        let header = Header {
            id: id.clone(),
            kind: Kind::Movies.name().to_owned(),
            path: self.folders.relative(folder),
            sort_key: crate::catalog::identity::sort_key(&title).to_owned(),
            slug: crate::catalog::identity::slug(&title, movie.year),
            title: title.clone(),
            released: movie.released.clone(),
            added: videos
                .first()
                .and_then(|first| arrivals.get(first))
                .map_or(0, |arrived| arrived.added),
            art: art.map(place).unwrap_or_default(),
            arts: arts.into_iter().map(place).collect(),
            duration: movie.duration,
            nfo_facts: nfo::fact_list(&movie.answered),
        };
        let subject = Subject {
            item: id.clone(),
            kind: "movies",
            title: title.clone(),
            plot: movie.plot.clone(),
            tagline: movie.tagline.clone(),
            released: movie.released.clone(),
            genres: movie.genres.clone(),
            tags: titles::tags(&movie.tags),
            imdb_votes: movie.imdb_votes,
            seconds: movie.duration,
            stated: movie.stated,
            ..Subject::default()
        };
        self.subjects.push(subject);
        self.rows
            .genres
            .extend(crate::catalog::titles::genre_rows(&id, &movie.genres));
        self.rows
            .aliases
            .extend(aliases_of(Scope::Movie, &movie.ids, &key, &id));

        for (at, video) in videos.iter().enumerate() {
            let stream = if at == 0 {
                Some(movie.stream.clone()).filter(nfo::Stream::present)
            } else {
                self.stream_beside(folder, video)
            };
            let place = Place::title(Kind::Movies);
            if let Some(mut row) = self.file(folder, video, class_of(video, place), place, stream) {
                row.arrived = arrivals.get(video).map_or(0, |arrived| arrived.noted);
                row.items = vec![FileItem::whole(&id)];
                self.rows.files.push(row);
            }
        }
        let held: BTreeSet<String> = videos.into_iter().collect();
        for below in self.files(folder, Place::title(Kind::Movies), &held, &|_| {
            vec![id.clone()]
        }) {
            if extras_folder_name(&below).is_some() {
                self.extras(folder, &below, &id);
            }
        }

        let alternates = self.ledgers(&Folder {
            nfo_is_empty: titles::holds_no_answer(&header.nfo_facts, document.as_deref()),
            has_no_id: movie.ids.is_empty(),
            ..Folder::of_a_title(folder, &id)
        });
        self.rows.movies.push(MovieRow {
            set_id: sets::id_of(&movie.set_tmdb_id, &movie.set_name),
            body: MovieBody {
                plot: movie.plot,
                tagline: movie.tagline,
                cast: titles::cast(movie.cast),
                directors: movie.directors,
                writers: movie.writers,
                studios: movie.studios,
                genres: movie.genres,
                alternate_titles: titles::other_titles(alternates, &title),
                collection: movie.set_name,
                provider_ids: movie.ids,
                country: movie.country,
                content_rating: movie.content_rating,
                ratings: titles::ratings(movie.ratings),
            },
            header,
        });
        self.sweep(folder);
        self.count_title(folder, is_identified);
    }
}
