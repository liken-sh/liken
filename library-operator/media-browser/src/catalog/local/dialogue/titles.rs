// The film or the episode behind each video that says a line, read from
// the replica at the moment of the search, so a card always shows the
// title, the art, and the rating the catalog holds now.

use std::cmp::Reverse;
use std::collections::{HashMap, HashSet};
use std::path::Path;

use rusqlite::{Connection, OpenFlags};

use media_screen::language;

use crate::catalog::dialogue::ask::{Ask, Words};
use crate::catalog::dialogue::index::Reader;
use crate::catalog::dialogue::{Moment, Said, place};
use crate::catalog::local::{collect, item};
use crate::catalog::{InSeries, Place, Slot, art};

/// The most cards one answer puts on the wall, and the most of them that
/// are episodes of one series.
pub const CARDS: usize = 12;
pub const PER_SERIES: usize = 2;

pub(super) struct Titles<'a> {
    catalog: Connection,
    reader: &'a Reader,
    // The languages of the screen, the most preferred first.
    languages: &'a [String],
}

// One text of the index: its number, and what names it.
#[derive(Clone)]
struct Text {
    id: i64,
    path: String,
    language: String,
}

// One video that says the line, before its place in the text is known.
struct Found {
    text: Text,
    slot: Slot,
    rating: f64,
    trickplay: String,
    // Where the work is in its file.
    place: Place,
}

impl<'a> Titles<'a> {
    pub fn open(
        database: &Path,
        reader: &'a Reader,
        languages: &'a [String],
    ) -> rusqlite::Result<Self> {
        let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
        Ok(Self {
            catalog: Connection::open_with_flags(database, flags)?,
            reader,
            languages,
        })
    }

    /// The slots of the videos that hold the words as they were typed, and
    /// after them the ones that hold them loosely. In each run films stand
    /// before episodes and the better rated first, and in the loose one the
    /// lines that meet the most words stand first of all.
    pub fn lines(
        &mut self,
        exact: &[i64],
        loose: &[i64],
        ask: &Ask,
        words: &Words,
    ) -> rusqlite::Result<Vec<Slot>> {
        let mut works = HashSet::new();
        let exact = self.works(exact, ask, &mut works)?;
        let loose = self.works(loose, ask, &mut works)?;

        let mut shown = Vec::new();
        let mut series: HashMap<String, usize> = HashMap::new();
        for found in exact {
            if shown.len() == CARDS || crowded(&series, &found[0].slot) {
                continue;
            }
            if let Some((_, slot)) = self.said(found, words)? {
                count(&mut series, &slot);
                shown.push(slot);
            }
        }
        if shown.len() < CARDS && !loose.is_empty() {
            let mut scored = Vec::new();
            for found in loose {
                scored.extend(self.said(found, words)?);
            }
            // The sort is stable, so equals keep their order.
            scored.sort_by_key(|(score, _)| Reverse(*score));
            for (_, slot) in scored {
                if shown.len() < CARDS && !crowded(&series, &slot) {
                    count(&mut series, &slot);
                    shown.push(slot);
                }
            }
        }
        Ok(shown)
    }

    // The works behind these texts, without the ones the wall already shows
    // by their name. A video can have a text in each of several languages,
    // and a work can have several videos, so a work holds every text of its
    // own that the read met.
    fn works(
        &self,
        ids: &[i64],
        ask: &Ask,
        works: &mut HashSet<(String, String)>,
    ) -> rusqlite::Result<Vec<Vec<Found>>> {
        let mut found: Vec<Vec<Found>> = Vec::new();
        let mut held_at: HashMap<(String, String), usize> = HashMap::new();
        for id in ids {
            let (library, path, language) = self.reader.video(*id)?;
            let text = Text {
                id: *id,
                path,
                language,
            };
            for held in self.titles(&text, &library)? {
                let named = |id: &String| ask.named.contains(&(library.clone(), id.clone()));
                let series = held.slot.episode.as_ref().map(|place| &place.series);
                if named(&held.slot.id) || series.is_some_and(named) {
                    continue;
                }
                let work = (library.clone(), held.slot.id.clone());
                if let Some(at) = held_at.get(&work) {
                    found[*at].push(held);
                } else if works.insert(work.clone()) {
                    held_at.insert(work, found.len());
                    found.push(vec![held]);
                }
            }
        }
        found.sort_by(|one, other| {
            let episode = |found: &[Found]| found[0].slot.episode.is_some();
            (episode(one).cmp(&episode(other))).then(other[0].rating.total_cmp(&one[0].rating))
        });
        Ok(found)
    }

    // The film of one video, or every episode of it.
    fn titles(&self, text: &Text, library: &str) -> rusqlite::Result<Vec<Found>> {
        let mut found = self.films(text, library)?;
        if found.is_empty() {
            found = self.episodes(text, library)?;
        }
        Ok(found)
    }

    fn films(&self, text: &Text, library: &str) -> rusqlite::Result<Vec<Found>> {
        let sql = format!(
            "SELECT {columns}, {score}, files.trickplay \
             FROM files \
             JOIN file_items ON file_items.library = files.library AND file_items.path = files.path \
             JOIN (SELECT *, id AS item_id, duration AS runs FROM movies) AS movies \
               ON movies.library = files.library AND movies.id = file_items.item \
             WHERE files.library = ? AND files.path = ? \
               AND files.type = 'video' AND files.role = 'primary'",
            columns = item::COLUMNS.replace("duration", "runs"),
            score = item::SCORE,
        );
        let mut found = collect(&self.catalog, &sql, &[&library, &text.path], |row| {
            Ok(Found {
                text: text.clone(),
                slot: Slot::of(library, "movies", item::title(row)?),
                rating: row.get::<_, Option<f64>>(item::WIDTH)?.unwrap_or_default(),
                trickplay: row.get(item::WIDTH + 1)?,
                place: Place::whole((0, 0)),
            })
        })?;
        for found in &mut found {
            let files = item::art(&self.catalog, library, &found.slot.id)?;
            if let Some((_, backdrop)) = files.into_iter().find(|(role, _)| role == "backdrop") {
                found.slot.art = backdrop;
            }
        }
        Ok(found)
    }

    fn episodes(&self, text: &Text, library: &str) -> rusqlite::Result<Vec<Found>> {
        let sql = "SELECT episodes.id, episodes.title, episodes.released, episodes.art, \
                          episodes.series, episodes.season, episodes.episode, \
                          series.title, series.art, series.arts, series.rating, \
                          files.trickplay, files.duration_ms, file_items.part, file_items.parts \
                   FROM files \
                   JOIN file_items ON file_items.library = files.library \
                                  AND file_items.path = files.path \
                   JOIN episodes ON episodes.library = files.library \
                                AND episodes.id = file_items.item \
                   JOIN series ON series.library = files.library \
                              AND series.id = episodes.series \
                   WHERE files.library = ? AND files.path = ? \
                     AND files.type = 'video' AND files.role = 'primary' \
                   ORDER BY file_items.part";
        collect(&self.catalog, sql, &[&library, &text.path], |row| {
            let numbers = (row.get(5)?, row.get(6)?);
            let arts = item::strings(&item::text(row, 9)?);
            Ok(Found {
                text: text.clone(),
                slot: Slot {
                    library: library.to_string(),
                    kind: "episodes".into(),
                    id: row.get(0)?,
                    title: row.get(1)?,
                    released: row.get(2)?,
                    art: art::still(&item::text(row, 3)?, &item::text(row, 8)?, &arts),
                    episode: Some(InSeries {
                        series: row.get(4)?,
                        name: row.get(7)?,
                        season: numbers.0,
                        episode: numbers.1,
                    }),
                    ..Slot::default()
                },
                rating: row.get::<_, Option<f64>>(10)?.unwrap_or_default(),
                trickplay: row.get(11)?,
                place: Place {
                    part: row.get(13)?,
                    parts: row.get(14)?,
                    duration: row.get::<_, i64>(12)? / 1_000,
                    last: numbers,
                },
            })
        })
    }

    // The best line of one work, and how well it meets the words. Of two
    // texts that meet them as well, the one in the language the people at
    // the screen prefer is shown, and then the one in the language the video
    // speaks first.
    fn said(&self, texts: Vec<Found>, words: &Words) -> rusqlite::Result<Option<(usize, Slot)>> {
        let several = texts.len() > 1;
        let mut best: Option<(usize, Reverse<usize>, Slot)> = None;
        for found in texts {
            let rank = match several {
                true => self.preference(&found)?,
                false => 0,
            };
            let Some((score, slot)) = self.line(found, words)? else {
                continue;
            };
            let key = (score, Reverse(rank));
            if best.as_ref().is_none_or(|best| key > (best.0, best.1)) {
                best = Some((score, Reverse(rank), slot));
            }
        }
        Ok(best.map(|(score, _, slot)| (score, slot)))
    }

    // Where the language of a text stands: a place in the screen's list, then
    // the video's first audio language, then every other.
    fn preference(&self, found: &Found) -> rusqlite::Result<usize> {
        let language = &found.text.language;
        let listed = self.languages.iter();
        if let Some(place) = listed.clone().position(|one| language::same(one, language)) {
            return Ok(place);
        }
        let spoken = collect(
            &self.catalog,
            "SELECT language FROM streams WHERE library = ? AND path = ? AND kind = 'audio' \
             ORDER BY ordinal LIMIT 1",
            &[&found.slot.library, &found.text.path],
            |row| row.get::<_, String>(0),
        )?;
        let speaks = spoken
            .first()
            .is_some_and(|one| language::same(one, language));
        Ok(self.languages.len() + usize::from(!speaks))
    }

    // The slot with the line that meets the words, and how well it meets
    // them. A file of several episodes says the line in one of them, so the
    // others answer nothing.
    fn line(&self, found: Found, words: &Words) -> rusqlite::Result<Option<(usize, Slot)>> {
        let Some(line) = place::find(&self.reader.lines(found.text.id)?, words) else {
            return Ok(None);
        };
        let second = line.start_ms / 1_000;
        if !found.place.holds(second) {
            return Ok(None);
        }
        let start = found.place.start().unwrap_or(0);
        let frame = (!found.trickplay.is_empty()).then_some(Moment {
            trickplay: found.trickplay,
            second: second as u32,
        });
        let said = Said {
            quote: line.quote,
            at: second - start,
            frame,
        };
        Ok(Some((
            line.score,
            Slot {
                said: Some(Box::new(said)),
                ..found.slot
            },
        )))
    }
}

// Whether the wall already holds as many episodes of this slot's series as
// it may.
fn crowded(series: &HashMap<String, usize>, slot: &Slot) -> bool {
    slot.episode
        .as_ref()
        .and_then(|place| series.get(&place.series))
        .is_some_and(|held| *held >= PER_SERIES)
}

fn count(series: &mut HashMap<String, usize>, slot: &Slot) {
    if let Some(place) = &slot.episode {
        *series.entry(place.series.clone()).or_default() += 1;
    }
}
