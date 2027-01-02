//! Which text file has the words of a video in each language: a subtitle file beside it, or the one
//! that the dialogue fact wrote from a track inside it.

use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;

use nfo::case::lower;
use volume::ledger::{Attempt, Dialogue};
use volume::names::{LIKEN, is_partial, is_present_video, skip_name};

use super::classes::{role, without_extension};
use super::listing::{modified, relative};
use super::reading::Reading;
use crate::catalog::fact::result;
use crate::catalog::files::{DialogueRow, FROM_SIDECAR, FROM_TRACK, FileRow, SUBTITLE, VIDEO};
use crate::dialogue::evidence::{Evidence, Spread};
use crate::language::canonical;
use crate::themes::vocabulary;

/// The folder in `.liken/` with the texts of tracks.
const FOLDER: &str = "dialogue";
const TEXT: &str = ".srt";
/// A track or a file with this word in its name has people who speak about the film.
const COMMENTARY: &str = "commentary";

/// A text that the ledger has.
#[derive(Debug)]
pub(super) struct Noted {
    pub path: String,
    pub language: String,
    pub text: String,
    /// The modified time that the ledger has, and the one of a text from a track as it is now. The
    /// second is 0 where there is no such file.
    pub modified: i64,
    pub found: i64,
    /// When the fact read it.
    pub at: i64,
    pub evidence: Evidence,
}

pub(super) fn noted_texts(root: &Path, folder: &Path, entries: &[Dialogue]) -> Vec<Noted> {
    let is_from_a_track = |entry: &Dialogue| {
        entry.source == FROM_TRACK && name_of_a_track_text(&entry.text).is_some()
    };
    let times = if entries.iter().any(is_from_a_track) {
        times_of_texts(folder)
    } else {
        BTreeMap::new()
    };
    let noted = |entry: &Dialogue| {
        let found = name_of_a_track_text(&entry.text)
            .filter(|_| is_from_a_track(entry))
            .and_then(|name| times.get(name));
        let spread = |(theme, spread): (&String, &volume::ledger::Spread)| {
            (
                theme.clone(),
                Spread {
                    lines: spread.lines,
                    tenths: spread.tenths,
                },
            )
        };
        Noted {
            path: relative(root, &folder.join(&entry.path)),
            language: entry.language.clone(),
            text: relative(root, &folder.join(&entry.text)),
            modified: entry.modified,
            found: found.copied().unwrap_or_default(),
            at: entry.at.unix(),
            evidence: Evidence {
                vocabulary: entry.vocabulary,
                themes: entry.themes.iter().map(spread).collect(),
            },
        }
    };
    entries.iter().map(noted).collect()
}

// The name of a text of a track, such as `.liken/dialogue/Some Film.mkv.en.srt`.
fn name_of_a_track_text(path: &str) -> Option<&str> {
    let name = path
        .strip_prefix(LIKEN)?
        .strip_prefix('/')?
        .strip_prefix(FOLDER)?
        .strip_prefix('/')?;
    let stem = name.strip_suffix(TEXT)?;
    let video = without_extension(stem);
    let is_text = video != stem
        && !name.contains('/')
        && is_present_video(video)
        && !skip_name(name)
        && !is_partial(name);
    is_text.then_some(name)
}

// The modified times of the texts of tracks. A folder that is a link can lead out of the library, so
// it has none.
fn times_of_texts(folder: &Path) -> BTreeMap<String, i64> {
    let liken = folder.join(LIKEN);
    let texts = liken.join(FOLDER);
    let is_link = |path: &Path| !path.symlink_metadata().is_ok_and(|held| !held.is_symlink());
    if is_link(&liken) || is_link(&texts) {
        return BTreeMap::new();
    }
    let Ok(entries) = std::fs::read_dir(texts) else {
        return BTreeMap::new();
    };
    let time = |entry: std::io::Result<std::fs::DirEntry>| {
        let entry = entry.ok()?;
        let held = entry.metadata().ok().filter(std::fs::Metadata::is_file)?;
        Some((entry.file_name().into_string().ok()?, modified(&held)))
    };
    entries.filter_map(time).collect()
}

/// Whether the library wants a language now that the attempt did not look for.
pub(super) fn leaves_a_language_out(attempt: &Attempt, wanted: &[String]) -> bool {
    (attempt.result == result::FOUND || attempt.result == result::NOTHING)
        && wanted
            .iter()
            .any(|language| !attempt.languages.contains(language))
}

impl Reading<'_> {
    /// Fills the rows of the texts, and gives the count of each text to the themes. It returns the
    /// videos with a text that the fact has to read again.
    pub(super) fn settle_dialogue(&mut self) -> BTreeSet<String> {
        let texts = std::mem::take(&mut self.noted.texts);
        let mut unread = BTreeSet::new();
        let mut counts = BTreeMap::<String, Vec<Evidence>>::new();
        let mut count = |text: &Noted, unread: &mut BTreeSet<String>| {
            counts
                .entry(text.path.clone())
                .or_default()
                .push(text.evidence.clone());
            if text.evidence.vocabulary < vocabulary::VERSION {
                unread.insert(text.path.clone());
            }
        };

        let noted: BTreeMap<(&str, &str), &Noted> = texts
            .iter()
            .map(|text| ((text.path.as_str(), text.language.as_str()), text))
            .collect();
        let mut rows = sidecars(&self.rows.files);
        for row in &rows {
            let text = noted
                .get(&(row.path.as_str(), row.language.as_str()))
                .filter(|text| text.text == row.text);
            if text.is_none_or(|text| text.modified != row.modified) {
                unread.insert(row.path.clone());
            }
            if let Some(text) = text {
                count(text, &mut unread);
            }
        }
        let held: BTreeSet<(String, String)> = rows
            .iter()
            .map(|row| (row.path.clone(), row.language.clone()))
            .collect();
        let videos: BTreeSet<&str> = crate::catalog::files::videos(&self.rows.files)
            .map(|file| file.path.as_str())
            .collect();
        for text in &texts {
            let earlier = self
                .identities
                .get(&text.path)
                .map_or(0, |identity| identity.earlier);
            let has_sidecar = held.contains(&(text.path.clone(), text.language.clone()));
            if !videos.contains(text.path.as_str()) || has_sidecar || text.at < earlier {
                continue;
            }
            if text.found == 0 || text.modified != text.found {
                unread.insert(text.path.clone());
            }
            if text.found > 0 {
                count(text, &mut unread);
                rows.push(DialogueRow {
                    path: text.path.clone(),
                    language: text.language.clone(),
                    text: text.text.clone(),
                    source: FROM_TRACK,
                    modified: text.found,
                });
            }
        }
        self.rows.dialogue = rows;

        for file in self.rows.features() {
            let Some(counts) = counts.get(&file.path) else {
                continue;
            };
            for subject in self
                .subjects
                .iter_mut()
                .filter(|subject| file.items.iter().any(|link| link.item == subject.item))
            {
                subject.dialogue.extend(counts.iter().cloned());
            }
        }
        unread
    }
}

/// The best subtitle file beside each video in each language.
fn sidecars(files: &[FileRow]) -> Vec<DialogueRow> {
    let folder = |path: &str| {
        path.rsplit_once('/')
            .map_or(".", |(folder, _)| folder)
            .to_owned()
    };
    let mut videos = BTreeMap::<String, Vec<&str>>::new();
    for file in files
        .iter()
        .filter(|file| file.category == VIDEO && file.role == role::PRIMARY)
    {
        videos
            .entry(folder(&file.path))
            .or_default()
            .push(&file.path);
    }
    let mut chosen = BTreeMap::<String, &FileRow>::new();
    for file in files.iter().filter(|file| is_dialogue(file)) {
        let Some(video) = videos
            .get(&folder(&file.path))
            .and_then(|videos| video_of(videos, &file.path))
        else {
            continue;
        };
        // A full text comes before one for the hearing impaired, which also has the sounds.
        let order = |file: &FileRow| (file.role != role::FULL, file.path.clone());
        let best = chosen
            .entry(format!("{video}\u{1f}{}", canonical(&file.language)))
            .or_insert(file);
        if order(file) < order(best) {
            *best = file;
        }
    }
    let row = |(key, file): (String, &FileRow)| {
        let (path, language) = key.split_once('\u{1f}').unwrap_or((&key, ""));
        DialogueRow {
            path: path.to_owned(),
            language: language.to_owned(),
            text: file.path.clone(),
            source: FROM_SIDECAR,
            modified: file.modified,
        }
    };
    chosen.into_iter().map(row).collect()
}

fn is_dialogue(file: &FileRow) -> bool {
    let name = lower(file.path.rsplit('/').next().unwrap_or_default());
    file.category == SUBTITLE
        && file.role != role::FORCED
        && name.ends_with(TEXT)
        && !name.contains(COMMENTARY)
}

/// The video whose name a subtitle file starts with. The longest name wins, so the subtitles of
/// `Some Film.Extended` are not those of `Some Film`.
fn video_of<'a>(videos: &[&'a str], subtitles: &str) -> Option<&'a str> {
    let name = path_without_extension(subtitles);
    let is_named = |video: &&&str| {
        name.strip_prefix(path_without_extension(video))
            .is_some_and(|rest| rest.is_empty() || rest.starts_with('.'))
    };
    videos
        .iter()
        .filter(is_named)
        .max_by_key(|video| path_without_extension(video).len())
        .copied()
}

fn path_without_extension(path: &str) -> &str {
    let name = path.rfind('/').map_or(0, |at| at + 1);
    &path[..name + without_extension(&path[name..]).len()]
}
