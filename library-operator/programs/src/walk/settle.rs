//! The end of the read of a title: whether each attempt of its ledgers is still true of the files
//! that are there. One that isn't is left out of the rows, so the gap of its fact is open again.

use std::collections::{BTreeMap, BTreeSet};

use nfo::case::equal;
use volume::ledger::Keyword;

use super::Rows;
use super::classes::role;
use super::reading::Reading;
use super::rows::Replaced;
use crate::catalog::fact::{Fact, result};
use crate::catalog::files::{FileRow, IMAGE, TILES};
use crate::catalog::items::Header;
use crate::themes::score::{Pictures, Subject, Tag, themes_of};

/// The version of the measurement of the color of a film.
const COLOR_MEASUREMENT: i64 = 1;

/// The facts whose output is of one file. An attempt before the file changed says nothing of it.
fn is_of_a_file(fact: Fact) -> bool {
    matches!(
        fact,
        Fact::Probe
            | Fact::Trickplay
            | Fact::EpisodeThumb
            | Fact::Marks
            | Fact::Appearances
            | Fact::Titles
            | Fact::Dialogue
    )
}

/// The facts of an item whose answer is no longer where it was written.
type Gone = BTreeSet<(String, Fact)>;

pub(super) fn settled(mut read: Reading) -> Rows {
    let faceless_unread = read.settle_faceless();
    let texts_unread = read.settle_dialogue();
    let untoned: BTreeSet<String> = std::mem::take(&mut read.noted.earlier_tones)
        .into_iter()
        .filter(|path| {
            read.identities
                .get(path)
                .is_some_and(|identity| identity.hdr)
        })
        .collect();
    read.drop_earlier_outputs();
    read.drop_reshown();
    let (pictures, unmeasured) = read.settle_colors();
    let outputs = Outputs::of(&read.rows);
    let mut gone = read.settle_taglines();
    read.score_themes(pictures);
    gone.extend(read.settle_ratings());

    let mut earlier_marks = BTreeSet::new();
    for (fact, row) in std::mem::take(&mut read.noted.attempts) {
        let item = row.item.as_str();
        let identity = read.identities.get(item);
        let is_found = row.result == result::FOUND;
        if (is_of_a_file(fact) || fact == Fact::Arrival) && !outputs.files.contains(item) {
            read.rows.reopened.gone += 1;
            continue;
        }
        if is_of_a_file(fact)
            && identity.is_some_and(|identity| row.at < identity.cutoff(fact.name()))
        {
            if fact == Fact::Marks {
                earlier_marks.insert(row.item);
            }
            continue;
        }
        let is_missing = match fact {
            _ if is_found && !outputs.has(fact, item) => true,
            Fact::Probe => is_found && identity.is_some_and(|identity| identity.incomplete),
            Fact::Appearances => is_found && faceless_unread.contains(item),
            Fact::Trickplay => is_found && untoned.contains(item),
            Fact::Color => row.result != result::ERROR && unmeasured.contains(item),
            Fact::Dialogue => {
                row.result != result::ERROR
                    && row.result != result::PARTIAL
                    && texts_unread.contains(item)
            }
            _ => {
                (is_found || row.result == result::FIGHT)
                    && gone.contains(&(row.item.clone(), fact))
            }
        };
        if is_missing {
            read.rows.reopened.note_missing(fact);
        } else {
            read.rows.attempts.push(row);
        }
    }

    let identities = &read.identities;
    read.rows.marks.retain(|mark| {
        let size_changed = identities
            .get(&mark.path)
            .is_some_and(|identity| identity.size_changed);
        !earlier_marks.contains(&mark.path) && !size_changed && outputs.files.contains(&mark.path)
    });
    let replaced = identities
        .iter()
        .filter(|(_, identity)| identity.size_changed);
    read.rows
        .reopened
        .replaced
        .extend(replaced.map(|(path, identity)| Replaced {
            path: path.clone(),
            recorded: identity.recorded,
            found: identity.found,
        }));
    read.rows
}

/// A picture of an episode.
fn is_still(file: &FileRow) -> bool {
    file.category == IMAGE && (file.role == role::THUMB || file.role == role::STILL)
}

/// Takes pictures away from an item that is not theirs.
fn without(header: &mut Header, pictures: &BTreeSet<String>) {
    header.arts.retain(|art| !pictures.contains(art));
    if pictures.contains(&header.art) {
        header.art.clear();
    }
}

/// What a fact's answer is on the volume.
#[derive(Default)]
struct Outputs {
    files: BTreeSet<String>,
    /// Whether each feature has thumbnails.
    tiles: BTreeMap<String, bool>,
    /// Whether one of the episodes in a file has a picture.
    stills: BTreeMap<String, bool>,
    /// Whether the folder of a title has a trailer.
    trailers: BTreeMap<String, bool>,
    /// The headshot and the biography of a person.
    people: BTreeMap<String, (bool, bool)>,
}

impl Outputs {
    fn of(rows: &Rows) -> Self {
        let pictured: BTreeSet<&str> = rows
            .files
            .iter()
            .filter(|file| is_still(file))
            .flat_map(|file| &file.items)
            .map(|link| link.item.as_str())
            .collect();
        let mut outputs = Self {
            files: rows.files.iter().map(|file| file.path.clone()).collect(),
            tiles: rows
                .features()
                .map(|file| (file.path.clone(), !file.trickplay.is_empty()))
                .collect(),
            ..Self::default()
        };
        for episode in &rows.episodes {
            *outputs
                .stills
                .entry(episode.header.path.clone())
                .or_default() |= pictured.contains(episode.header.id.as_str());
        }
        let titles = rows
            .movies
            .iter()
            .map(|movie| &movie.header)
            .chain(rows.series.iter().map(|series| &series.header));
        for title in titles {
            let is_trailer = |file: &FileRow| {
                file.role == role::TRAILER
                    && file
                        .path
                        .strip_prefix(&title.path)
                        .is_some_and(|rest| rest.starts_with('/'))
            };
            outputs
                .trailers
                .insert(title.id.clone(), rows.files.iter().any(is_trailer));
        }
        let person = |person: &crate::catalog::people::ContributorRow| {
            (person.path.clone(), (person.headshot, person.biography))
        };
        outputs.people = rows.contributors.iter().map(person).collect();
        outputs
    }

    /// Whether the output of an answer is there. It is for an item that these rows don't have.
    fn has(&self, fact: Fact, item: &str) -> bool {
        match fact {
            Fact::Trickplay => self.tiles.get(item).copied().unwrap_or(true),
            Fact::EpisodeThumb => self.stills.get(item).copied().unwrap_or(true),
            Fact::TrailerFile => self.trailers.get(item).copied().unwrap_or(true),
            Fact::ContributorHeadshot => {
                self.people.get(item).is_none_or(|(headshot, _)| *headshot)
            }
            Fact::ContributorBiography => self
                .people
                .get(item)
                .is_none_or(|(_, biography)| *biography),
            fact if fact.art().is_some() => self.files.contains(item),
            _ => true,
        }
    }
}

impl Reading<'_> {
    /// Fills where the last part without a face begins. It returns the videos whose answer is from
    /// before the fact looked for it.
    fn settle_faceless(&mut self) -> BTreeSet<String> {
        let mut unread = BTreeSet::new();
        let mut answers = BTreeMap::new();
        for answer in std::mem::take(&mut self.noted.faceless) {
            match answer.span {
                Some(span) => drop(answers.insert(answer.path, (answer.size, span))),
                None => drop(unread.insert(answer.path)),
            }
        }
        for file in &mut self.rows.files {
            if let Some((size, span)) = answers.get(&file.path)
                && *size == file.size_bytes
                && span.end > span.start
            {
                file.faceless_tail_ms = span.start;
            }
        }
        unread
    }

    /// Takes away what was made of the earlier file at a path: the thumbnails of a video, and the
    /// picture of an episode.
    fn drop_earlier_outputs(&mut self) {
        let Self {
            rows, identities, ..
        } = self;
        let earlier = |path: &str| identities.get(path).map_or(0, |identity| identity.earlier);
        let made: BTreeMap<String, i64> = rows
            .files
            .iter()
            .filter(|file| file.category == TILES)
            .map(|file| (file.path.clone(), file.modified))
            .collect();
        for file in &mut rows.files {
            if made
                .get(&file.trickplay)
                .is_some_and(|made| *made < earlier(&file.path))
            {
                file.trickplay.clear();
            }
        }

        let replaced: BTreeMap<&str, i64> = rows
            .episodes
            .iter()
            .map(|episode| (episode.header.id.as_str(), earlier(&episode.header.path)))
            .filter(|(_, earlier)| *earlier > 0)
            .collect();
        let mut dropped = BTreeMap::<String, BTreeSet<String>>::new();
        for file in rows.files.iter_mut().filter(|file| is_still(file)) {
            let (path, modified) = (&file.path, file.modified);
            file.items.retain(|link| {
                let is_earlier = replaced
                    .get(link.item.as_str())
                    .is_some_and(|earlier| modified < *earlier);
                if is_earlier {
                    dropped
                        .entry(link.item.clone())
                        .or_default()
                        .insert(path.clone());
                }
                !is_earlier
            });
        }
        for episode in &mut rows.episodes {
            if let Some(pictures) = dropped.get(&episode.header.id) {
                without(&mut episode.header, pictures);
            }
        }
    }

    /// Takes away the pictures of another show than the one that the season names now. The files
    /// stay until the fact writes new ones.
    fn drop_reshown(&mut self) {
        let pictures = std::mem::take(&mut self.noted.reshown);
        let before = self.rows.files.len();
        self.rows
            .files
            .retain(|file| !pictures.contains(&file.path));
        self.rows.reopened.reshown += before - self.rows.files.len();
        for episode in &mut self.rows.episodes {
            without(&mut episode.header, &pictures);
        }
    }

    /// What the thumbnails of each item show, and the items with a video that is not measured as its
    /// thumbnails are now.
    fn settle_colors(&mut self) -> (BTreeMap<String, Vec<Pictures>>, BTreeSet<String>) {
        let noted = std::mem::take(&mut self.noted.colors);
        let made: BTreeMap<&str, i64> = self
            .rows
            .files
            .iter()
            .filter(|file| file.category == TILES)
            .map(|file| (file.path.as_str(), file.modified))
            .collect();
        let (mut pictures, mut unmeasured) =
            (BTreeMap::<String, Vec<Pictures>>::new(), BTreeSet::new());
        for file in self
            .rows
            .features()
            .filter(|file| !file.trickplay.is_empty())
        {
            let tiles = made
                .get(file.trickplay.as_str())
                .copied()
                .unwrap_or_default();
            let color = noted
                .get(&file.path)
                .filter(|color| color.measurement >= COLOR_MEASUREMENT && color.tiles == tiles);
            for link in &file.items {
                let Some(color) = color else {
                    unmeasured.insert(link.item.clone());
                    continue;
                };
                let of_the_video = Pictures {
                    lit: color.pictures,
                    colorless: color.colorless,
                    seconds: file.duration_ms / 1000,
                };
                pictures
                    .entry(link.item.clone())
                    .or_default()
                    .push(of_the_video);
            }
        }
        (pictures, unmeasured)
    }

    /// Gives a title the tagline of its ledger where its `.nfo` file has none. It returns the titles
    /// whose tagline is of another title, because a person corrected the ids.
    fn settle_taglines(&mut self) -> Gone {
        let mut gone = Gone::new();
        for (item, kept) in std::mem::take(&mut self.noted.taglines) {
            let Rows { movies, series, .. } = &mut self.rows;
            let movie = movies.iter_mut().find(|movie| movie.header.id == item);
            let title = match movie {
                Some(movie) => Some((&mut movie.body.tagline, &movie.body.provider_ids)),
                None => series
                    .iter_mut()
                    .find(|series| series.header.id == item)
                    .map(|series| (&mut series.body.tagline, &series.body.provider_ids)),
            };
            let Some((tagline, ids)) = title.filter(|(tagline, _)| tagline.is_empty()) else {
                continue;
            };
            if disagree(ids, &kept.id) {
                gone.insert((item, Fact::Tagline));
                continue;
            }
            *tagline = kept.tagline.clone();
            for subject in self
                .subjects
                .iter_mut()
                .filter(|subject| subject.item == item)
            {
                subject.tagline = kept.tagline.clone();
            }
        }
        gone
    }

    /// Gives a title the rating of a ledger where its `.nfo` file has none of that site. It returns
    /// the ratings that are in neither.
    fn settle_ratings(&mut self) -> Gone {
        let mut gone = Gone::new();
        for (item, fact, kept) in std::mem::take(&mut self.noted.ratings) {
            let Rows {
                movies,
                series,
                episodes,
                ..
            } = &mut self.rows;
            let movies = movies
                .iter_mut()
                .map(|row| (&row.header, &mut row.body.ratings, &row.body.provider_ids));
            let series = series
                .iter_mut()
                .map(|row| (&row.header, &mut row.body.ratings, &row.body.provider_ids));
            let episodes = episodes
                .iter_mut()
                .map(|row| (&row.header, &mut row.body.ratings, &row.body.provider_ids));
            let Some((header, ratings, ids)) = movies
                .chain(series)
                .chain(episodes)
                .filter(|(header, ..)| header.id == item)
                .last()
            else {
                continue;
            };
            let Some(site) = site_of(fact) else { continue };
            let has_rating =
                |ratings: &nfo::Ratings| ratings.get(site).is_some_and(|value| *value != 0.0);
            let value = kept
                .rating
                .as_ref()
                .map(|rating| rating.value)
                .filter(|value| value.is_finite() && *value > 0.0);
            if let Some(value) = value.filter(|_| !has_rating(ratings) && !disagree(ids, &kept.id))
            {
                ratings.insert(site.to_owned(), value);
            }
            if !has_rating(ratings) && !header.nfo_facts.contains(&format!(",{},", fact.name())) {
                gone.insert((item, fact));
            }
        }
        gone
    }

    fn score_themes(&mut self, mut pictures: BTreeMap<String, Vec<Pictures>>) {
        let mut longest = BTreeMap::<&str, i64>::new();
        for file in self.rows.features() {
            for link in &file.items {
                let held = longest.entry(&link.item).or_default();
                *held = (*held).max(file.duration_ms / 1000);
            }
        }
        let mut themes = Vec::new();
        for mut subject in std::mem::take(&mut self.subjects) {
            let votes = |(item, fact, kept): &(String, Fact, volume::ledger::Item)| {
                let is_for_it = *item == subject.item && *fact == Fact::RatingImdb;
                kept.rating
                    .as_ref()
                    .map(|rating| rating.votes)
                    .filter(|votes| is_for_it && *votes != 0)
            };
            let noted = self.noted.ratings.iter().find_map(votes);
            if subject.imdb_votes == 0 {
                subject.imdb_votes = noted.unwrap_or_default();
            }
            let keywords = self.noted.keywords.get(&subject.item).cloned();
            add_keywords(&mut subject, &keywords.unwrap_or_default());
            subject.pictures = pictures.remove(&subject.item).unwrap_or_default();
            subject.measured = longest
                .get(subject.item.as_str())
                .copied()
                .unwrap_or_default();
            themes.extend(themes_of(&subject, &self.folders.subgenres));
        }
        self.rows.themes = themes;
    }
}

/// The name of the site whose rating a fact finds, as the `.nfo` file has it.
fn site_of(fact: Fact) -> Option<&'static str> {
    let site = match fact {
        Fact::RatingTmdb => nfo::Site::Tmdb,
        Fact::RatingImdb => nfo::Site::Imdb,
        Fact::RatingRottenTomatoes => nfo::Site::RottenTomatoes,
        Fact::RatingMetacritic => nfo::Site::Metacritic,
        _ => return None,
    };
    Some(site.name())
}

/// Whether two sets of ids are of two titles: they have another id for one provider.
fn disagree(one: &nfo::Ids, other: &nfo::Ids) -> bool {
    one.iter().any(|(provider, id)| {
        !id.is_empty()
            && other
                .get(provider)
                .is_some_and(|other| !other.is_empty() && other != id)
    })
}

/// Adds the keywords of the ledger that are not in the `.nfo` file. A keyword that a person took out
/// of the file stays out. The fact wrote all of one provider at once, so a file with none of them is
/// one that another program wrote again.
fn add_keywords(subject: &mut Subject, keywords: &[Keyword]) {
    let names: Vec<String> = subject.tags.iter().map(|tag| tag.name.clone()).collect();
    let has = |name: &str| names.iter().any(|held| equal(held, name));
    let was_rewritten = |missing: &Keyword| {
        let alike = keywords.iter().filter(|other| {
            !other.removed
                && !other.existing
                && other.provider.has("tmdb") == missing.provider.has("tmdb")
        });
        let (mut written, mut held) = (false, false);
        for other in alike {
            held |= has(&other.name);
            written |= !other.pending;
        }
        written && !held
    };
    for keyword in keywords {
        let tag = |class| Tag {
            name: keyword.name.clone(),
            class,
        };
        if keyword.provider.has("wikidata") {
            subject.tags.retain(|tag| !equal(&tag.name, &keyword.name));
            subject.tags.push(tag(true));
        } else if !keyword.removed && !has(&keyword.name) && was_rewritten(keyword) {
            subject.tags.push(tag(false));
        }
    }
}

#[cfg(test)]
mod tests {
    use std::fs;
    use std::os::unix::fs::MetadataExt;

    use volume::Kind;

    use super::*;
    use crate::facts::testing::Rig;

    #[test]
    fn a_video_whose_thumbnails_somebody_deleted_gets_new_ones() {
        let rig = Rig::new(Kind::Movies);
        let (film, tiles) = (
            "Harbor Lights (1931)/Harbor Lights (1931).mkv",
            "Harbor Lights (1931)/Harbor Lights (1931).trickplay",
        );
        rig.write(film, "a film");
        rig.write(&format!("{tiles}/320 - 10x10/0.jpg"), "a sheet");
        // The program that makes the thumbnails needs the length of the video.
        let modified = fs::metadata(rig.root().join(film)).unwrap().mtime();
        rig.write(
            "Harbor Lights (1931)/.liken/probe.yaml",
            &format!(
                "probes:\n  - {{path: Harbor Lights (1931).mkv, at: 2026-12-01T00:00:00Z, size: 6, modified: {modified}, \
                 duration: 5400, streams: [{{kind: video, codec: h264, width: 1920, height: 1080}}]}}\n"
            ),
        );
        rig.write(
            "Harbor Lights (1931)/.liken/trickplay.yaml",
            "attempts:\n  - {path: Harbor Lights (1931).mkv, at: 2026-12-01T00:00:00Z, result: found, toneMapping: 1}\n",
        );
        rig.walk_everything();
        let none: [&str; 0] = [];
        assert_eq!(rig.work().gap(Fact::Trickplay).unwrap(), none);

        fs::remove_dir_all(rig.root().join(tiles)).unwrap();
        rig.walk_everything();

        assert_eq!(rig.work().gap(Fact::Trickplay).unwrap(), [film]);
    }

    /// The tags of a title whose file has one tag, with the keywords of its ledger.
    fn tags(in_the_file: &str, keywords: &[(&str, &[&str])]) -> Vec<(String, bool)> {
        let mut subject = Subject {
            tags: super::super::titles::tags(&[in_the_file.to_owned()]),
            ..Subject::default()
        };
        let keyword = |(name, providers): &(&str, &[&str])| Keyword {
            name: (*name).to_owned(),
            provider: providers
                .iter()
                .map(|name| (*name).to_owned())
                .collect::<Vec<_>>()
                .into(),
            ..Keyword::default()
        };
        add_keywords(
            &mut subject,
            &keywords.iter().map(keyword).collect::<Vec<_>>(),
        );
        let tags = subject.tags.into_iter();
        tags.map(|tag| (tag.name, tag.class)).collect()
    }

    #[test]
    fn a_keyword_of_two_providers_is_one_of_each() {
        let both: &[&str] = &["tmdb", "wikidata"];
        let heist = [("heist".to_owned(), true)];
        assert_eq!(tags("Heist", &[("heist", both)]), heist);
        // The file has one keyword of TMDb, so a person took the other one out.
        assert_eq!(
            tags("Heist", &[("heist", both), ("bank", &["tmdb"])]),
            heist
        );
    }
}
