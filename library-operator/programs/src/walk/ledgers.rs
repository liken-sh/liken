//! What the facts wrote about a folder, in the ledgers of its `.liken/` folder.

use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;

use volume::ledger::{Attempt, Color, Item, Keyword, Ledger, Mark, Span, Trailer};
use volume::names::{SELF, is_partial};

use super::dialogue::{Noted as NotedText, leaves_a_language_out, noted_texts};
use super::listing::relative;
use super::reading::Reading;
use super::seasons::{Signatures, asks_for_a_season};
use crate::catalog::fact::{Fact, result};
use crate::catalog::files::MarkRow;
use crate::catalog::people::CreditRow;
use crate::catalog::titles::{AttemptRow, TrailerRow};

/// The version of the tone mapping that the trickplay fact makes its tiles with.
const TONE_MAPPING: i64 = 1;
/// The provider of a picture that was there before the fact.
pub const EXISTING: &str = "existing";

/// The ledgers in the folder of a title.
const OF_A_TITLE: [Fact; 32] = [
    Fact::Probe,
    Fact::Arrival,
    Fact::Trickplay,
    Fact::Identity,
    Fact::Overview,
    Fact::Tagline,
    Fact::Certification,
    Fact::RatingTmdb,
    Fact::RatingImdb,
    Fact::RatingRottenTomatoes,
    Fact::RatingMetacritic,
    Fact::Credits,
    Fact::CreditsMove,
    Fact::AlternateTitles,
    Fact::Keywords,
    Fact::Poster,
    Fact::Backdrop,
    Fact::Logo,
    Fact::Clearart,
    Fact::Banner,
    Fact::Landscape,
    Fact::Discart,
    Fact::SeasonPoster,
    Fact::SeasonBanner,
    Fact::EpisodeThumb,
    Fact::Trailer,
    Fact::TrailerFile,
    Fact::Marks,
    Fact::Appearances,
    Fact::Titles,
    Fact::Color,
    Fact::Dialogue,
];

/// A folder with ledgers, and what its entries are about.
pub(super) struct Folder<'a> {
    pub path: &'a Path,
    pub facts: &'a [Fact],
    /// The item of an entry about the folder itself.
    pub item: &'a str,
    /// The item of an entry about a file, by its name.
    pub items: Option<&'a BTreeMap<String, String>>,
    pub shows: Signatures,
    /// The `.nfo` file holds no answer of a fact, because another program wrote it again.
    pub nfo_is_empty: bool,
    /// The title has no id of a provider.
    pub has_no_id: bool,
}

impl<'a> Folder<'a> {
    pub fn of_a_title(path: &'a Path, item: &'a str) -> Self {
        Self {
            facts: &OF_A_TITLE,
            ..Self::with_facts(path, item, &[])
        }
    }

    pub fn with_facts(path: &'a Path, item: &'a str, facts: &'a [Fact]) -> Self {
        Self {
            path,
            facts,
            item,
            items: None,
            shows: Signatures::default(),
            nfo_is_empty: false,
            has_no_id: false,
        }
    }

    // What the row of an entry is about: the path of a file for a fact about files, and the item for
    // every other. None for an entry about nothing in the catalog.
    fn about(&self, root: &Path, fact: Fact, entry: &str) -> Option<String> {
        let is_of_a_file = fact.art().is_some()
            || matches!(
                fact,
                Fact::Probe
                    | Fact::Arrival
                    | Fact::Trickplay
                    | Fact::Marks
                    | Fact::Appearances
                    | Fact::Titles
                    | Fact::Dialogue
            );
        let item = if is_of_a_file {
            relative(root, &self.path.join(entry))
        } else if entry == SELF || entry.is_empty() {
            self.item.to_owned()
        } else {
            self.items?.get(entry)?.clone()
        };
        Some(item).filter(|item| !item.is_empty())
    }

    // An answer that was written into the `.nfo` file is gone when the file holds none.
    fn is_lost(&self, fact: Fact, ledger: &Ledger, attempt: &Attempt) -> bool {
        let was_written = attempt.result == result::FOUND || attempt.result == result::FIGHT;
        if !self.nfo_is_empty || attempt.path != SELF || !was_written {
            return false;
        }
        match (ledger.item_at(SELF), fact) {
            (None, _) | (_, Fact::Credits) => false,
            (Some(entry), Fact::Identity) => self.has_no_id && !entry.id.is_empty(),
            (Some(entry), fact) => fact.is_nfo() && !entry.wrote.is_empty(),
        }
    }
}

/// What the ledgers of a title say, until [`super::settle`] compares it with the files that are
/// there.
#[derive(Debug, Default)]
pub(super) struct Noted {
    pub attempts: Vec<(Fact, AttemptRow)>,
    /// The ratings and the taglines that a fact found, with the item that each is of.
    pub ratings: Vec<(String, Fact, Item)>,
    pub taglines: Vec<(String, Item)>,
    pub keywords: BTreeMap<String, Vec<Keyword>>,
    pub faceless: Vec<Faceless>,
    /// The color of each video, by its path.
    pub colors: BTreeMap<String, Color>,
    pub texts: Vec<NotedText>,
    /// The videos whose tiles have an earlier tone mapping.
    pub earlier_tones: BTreeSet<String>,
    /// The pictures of a show that the season no longer names.
    pub reshown: BTreeSet<String>,
}

/// The last part of a video without a face. None where the ledger has no answer about it.
#[derive(Debug)]
pub(super) struct Faceless {
    pub path: String,
    pub size: i64,
    pub span: Option<Span>,
}

impl Reading<'_> {
    /// Reads the ledgers of a folder. It returns the other titles in them, which the row of the
    /// title takes.
    pub fn ledgers(&mut self, folder: &Folder) -> Vec<String> {
        let listing = self.list_liken(folder.path);
        if listing
            .entries
            .iter()
            .any(|entry| entry.is_folder() || is_partial(&entry.name))
        {
            let now = self.folders.now;
            self.rows
                .stale_partials
                .extend(volume::partials::stale_partials(
                    &folder.path.join(volume::names::LIKEN),
                    now,
                ));
        }
        let listed: Vec<Fact> = folder
            .facts
            .iter()
            .filter(|fact| {
                listing
                    .entries
                    .iter()
                    .any(|entry| entry.name.strip_suffix(".yaml") == Some(fact.name()))
            })
            .copied()
            .collect();
        let mut alternates = Vec::new();
        for fact in listed {
            let ledger = self.ledger(folder.path, fact);
            let other_show = |show: &str, entry: &str| {
                asks_for_a_season(fact) && show != folder.shows.of(fact, entry)
            };
            let reshown: BTreeSet<&str> = ledger
                .attempts
                .iter()
                .filter(|attempt| other_show(&attempt.show, &attempt.path))
                .map(|attempt| attempt.path.as_str())
                .collect();
            if fact.art().is_some() {
                for item in &ledger.items {
                    let wrote = !item.written.is_zero() && !item.provider.is(EXISTING);
                    if wrote && other_show(&item.show, &item.path) {
                        self.noted.reshown.insert(
                            self.folders
                                .relative(&folder.path.join(picture_of(fact, &item.path))),
                        );
                    }
                }
            }
            match fact {
                Fact::AlternateTitles => {
                    alternates = ledger
                        .alternate_titles
                        .iter()
                        .map(|entry| entry.title.clone())
                        .collect()
                }
                _ => self.note_answers(folder, fact, &ledger, &reshown),
            }
            self.note_attempts(folder, fact, &ledger, &reshown);
        }
        alternates
    }

    fn note_answers(
        &mut self,
        folder: &Folder,
        fact: Fact,
        ledger: &Ledger,
        reshown: &BTreeSet<&str>,
    ) {
        let root = self.folders.root.as_path();
        let about = |entry: &str| folder.about(root, fact, entry);
        match fact {
            Fact::Credits => {
                let named = ledger
                    .credits
                    .iter()
                    .filter(|credit| !credit.name.trim().is_empty());
                self.rows.credits.extend(named.map(|credit| CreditRow {
                    item: folder.item.to_owned(),
                    billing: credit.order,
                    contributor: credit.contributor.clone(),
                    name: credit.name.clone(),
                    part: credit.part.clone(),
                    role: credit.role.clone(),
                }));
            }
            Fact::Keywords if !ledger.keywords.is_empty() => {
                self.noted
                    .keywords
                    .insert(folder.item.to_owned(), ledger.keywords.clone());
            }
            Fact::Trailer => {
                let found = ledger
                    .trailers
                    .iter()
                    .filter(|trailer| !trailer.key.is_empty());
                self.rows.trailers.extend(
                    found.filter_map(|trailer| Some(trailer_row(about(&trailer.path)?, trailer))),
                );
            }
            Fact::Marks => {
                let marks = ledger
                    .marks
                    .iter()
                    .filter(|mark| !reshown.contains(mark.path.as_str()) && !mark.kind.is_empty());
                self.rows.marks.extend(mark_rows(
                    marks.filter_map(|mark| Some((about(&mark.path)?, mark))),
                ));
            }
            Fact::Dialogue => {
                self.noted
                    .texts
                    .extend(noted_texts(root, folder.path, &ledger.dialogue))
            }
            Fact::Trickplay => {
                let earlier = |attempt: &&Attempt| {
                    attempt.result == result::FOUND && attempt.tone_mapping < TONE_MAPPING
                };
                let videos = ledger
                    .attempts
                    .iter()
                    .filter(earlier)
                    .filter_map(|attempt| about(&attempt.path));
                self.noted.earlier_tones.extend(videos);
            }
            Fact::Appearances => {
                let answers = ledger.appearances.iter();
                self.noted.faceless.extend(answers.filter_map(|entry| {
                    Some(Faceless {
                        path: about(&entry.path)?,
                        size: entry.size,
                        span: entry.faceless.clone(),
                    })
                }));
            }
            Fact::ContributorDeaths => self
                .noted
                .attempts
                .extend(deaths(ledger).map(|row| (fact, row))),
            Fact::Color => {
                let videos = ledger.colors.iter().map(|color| {
                    (
                        relative(root, &folder.path.join(&color.path)),
                        color.clone(),
                    )
                });
                self.noted.colors.extend(videos);
            }
            Fact::RatingTmdb
            | Fact::RatingImdb
            | Fact::RatingRottenTomatoes
            | Fact::RatingMetacritic => {
                let written = ledger.items.iter().filter(|entry| !entry.wrote.is_empty());
                self.noted.ratings.extend(
                    written.filter_map(|entry| Some((about(&entry.path)?, fact, entry.clone()))),
                );
            }
            Fact::Tagline => {
                let found = ledger
                    .item_at(SELF)
                    .filter(|entry| !entry.tagline.is_empty());
                self.noted
                    .taglines
                    .extend(found.map(|entry| (folder.item.to_owned(), entry.clone())));
            }
            _ => {}
        }
    }

    fn note_attempts(
        &mut self,
        folder: &Folder,
        fact: Fact,
        ledger: &Ledger,
        reshown: &BTreeSet<&str>,
    ) {
        for attempt in &ledger.attempts {
            let Some(item) = folder.about(&self.folders.root, fact, &attempt.path) else {
                continue;
            };
            if attempt.result.is_empty() || reshown.contains(attempt.path.as_str()) {
                continue;
            }
            let languages = &self.folders.dialogue_languages;
            if folder.is_lost(fact, ledger, attempt)
                || (fact == Fact::Dialogue && leaves_a_language_out(attempt, languages))
            {
                self.rows.reopened.note_missing(fact);
                continue;
            }
            let row = AttemptRow {
                item,
                fact: fact.name().to_owned(),
                at: attempt.at.unix(),
                result: attempt.result.clone(),
                provider: attempt.provider.join(","),
                dataset_modified: if attempt.dataset_modified.is_zero() {
                    0
                } else {
                    attempt.dataset_modified.unix()
                },
            };
            self.noted.attempts.push((fact, row));
        }
    }
}

// The file of a picture that the ledger has under the name of an episode or its own.
fn picture_of(fact: Fact, entry: &str) -> String {
    if fact != Fact::EpisodeThumb {
        return entry.to_owned();
    }
    let name = entry.rsplit('/').next().unwrap_or_default();
    format!("{}-thumb.jpg", super::classes::without_extension(name))
}

fn trailer_row(item: String, trailer: &Trailer) -> TrailerRow {
    TrailerRow {
        item,
        provider: trailer.provider.clone(),
        key: trailer.key.clone(),
        site: trailer.site.clone(),
        url: trailer.url.clone(),
        name: trailer.name.clone(),
        kind: trailer.kind.clone(),
        language: trailer.language.clone(),
        official: trailer.official,
        published: trailer.published.clone(),
        resolution: trailer.resolution,
        score: trailer.score,
        reason: trailer.reason.clone(),
    }
}

// The marks of each video, counted from 0 in the order of the ledger.
fn mark_rows<'a>(marks: impl Iterator<Item = (String, &'a Mark)>) -> Vec<MarkRow> {
    let mut counts = BTreeMap::<String, i64>::new();
    marks
        .map(|(path, mark)| {
            let count = counts.entry(path.clone()).or_default();
            let ordinal = *count;
            *count += 1;
            MarkRow {
                path,
                ordinal,
                kind: mark.kind.clone(),
                start: mark.start,
                end: mark.end,
                source: mark.source.clone(),
                confidence: None,
            }
        })
        .collect()
}

/// The attempt at each person whose death the last question found. All have its time, because the
/// oldest attempt of a fact says when the fact last asked.
fn deaths(ledger: &Ledger) -> impl Iterator<Item = AttemptRow> {
    let asked = ledger
        .attempt_at(SELF)
        .map(|attempt| attempt.at)
        .filter(|at| !at.is_zero());
    let found = asked.map(|at| {
        ledger.deaths.iter().map(move |death| AttemptRow {
            item: death.contributor.clone(),
            fact: Fact::ContributorDeaths.name().to_owned(),
            at: at.unix(),
            result: result::FOUND.to_owned(),
            provider: "wikidata".to_owned(),
            dataset_modified: 0,
        })
    });
    found.into_iter().flatten()
}
