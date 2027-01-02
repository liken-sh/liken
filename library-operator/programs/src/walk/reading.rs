//! The read of one folder: what every kind of title shares.

use std::collections::{BTreeMap, BTreeSet};
use std::io;
use std::path::{Path, PathBuf};
use std::rc::Rc;

use volume::identity::Identity;
use volume::ledger::Ledger;
use volume::names::{LIKEN, TRICKPLAY, extras_folder_name, is_video, liken_folder_for, skip_name};

use super::classes::{Class, Place, class_of, role, without_extension};
use super::ledgers::Noted;
use super::listing::{self, Listing};
use super::names::{container_of, extension, picture_size};
use super::{Folders, Rows, settle};
use crate::catalog::fact::Fact;
use crate::catalog::files::{AUDIO, FileItem, FileRow, SUBTITLE, TILES, VIDEO};
use crate::subtitles::is_text_subtitle;
use crate::themes::score::Subject;

/// The read of one title or one person. Each folder is listed once and each ledger is read once,
/// because every read goes over the network.
pub(super) struct Reading<'a> {
    pub folders: &'a Folders,
    pub rows: Rows,
    pub noted: Noted,
    pub subjects: Vec<Subject>,
    /// Each file with a record of the probe, by its path in the catalog.
    pub identities: BTreeMap<String, Identity>,
    listings: BTreeMap<PathBuf, Rc<Listing>>,
    ledgers: BTreeMap<(PathBuf, Fact), Rc<Ledger>>,
}

impl<'a> Reading<'a> {
    pub fn of(folders: &'a Folders) -> Self {
        Self {
            folders,
            rows: Rows::default(),
            noted: Noted::default(),
            subjects: Vec::new(),
            identities: BTreeMap::new(),
            listings: BTreeMap::new(),
            ledgers: BTreeMap::new(),
        }
    }

    /// Starts with a listing that somebody has already.
    pub fn with_listing(mut self, folder: &Path, listing: Listing) -> Self {
        self.rows.not_text += listing.not_text;
        self.listings.insert(folder.to_owned(), Rc::new(listing));
        self
    }

    /// Ends the read: decides which attempts are still true, and scores the themes.
    pub fn done(self) -> Rows {
        settle::settled(self)
    }

    /// The value of a read, or an empty one that marks the rows as a part of the folder.
    pub fn or_note<T: Default, E>(&mut self, read: Result<T, E>) -> T {
        read.unwrap_or_else(|_| {
            self.rows.read_error = true;
            T::default()
        })
    }

    /// The same for a file of this project in a folder, whose name goes to the log. A person can
    /// repair such a file, and each walk of the library is incomplete until then. The text of the
    /// error can have a part of the file in it, so the log has only the line.
    pub fn or_name<T: Default>(
        &mut self,
        folder: &Path,
        file: &str,
        read: Result<T, volume::Error>,
    ) -> T {
        if let Err(error) = &read {
            let why = match error {
                volume::Error::Io { source, .. } => format!("{file}: {source}"),
                volume::Error::Yaml { line, .. } => format!("{file} has an error in line {line}"),
                _ => file.to_owned(),
            };
            self.rows.unread.push((folder.to_owned(), why));
        }
        self.or_note(read)
    }

    pub fn list(&mut self, folder: &Path) -> Rc<Listing> {
        if let Some(held) = self.listings.get(folder) {
            return Rc::clone(held);
        }
        let listing = Rc::new(self.or_note(listing::list(folder)));
        self.rows.not_text += listing.not_text;
        self.listings.insert(folder.to_owned(), Rc::clone(&listing));
        listing
    }

    /// The `.liken` folder in a folder. Most folders have none, and that is no failure.
    pub fn list_liken(&mut self, folder: &Path) -> Rc<Listing> {
        let liken = folder.join(LIKEN);
        if let Some(held) = self.listings.get(&liken) {
            return Rc::clone(held);
        }
        let read = match listing::list(&liken) {
            Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(Listing::default()),
            other => other,
        };
        let listing = Rc::new(self.or_note(read));
        self.listings.insert(liken, Rc::clone(&listing));
        listing
    }

    pub fn ledger(&mut self, folder: &Path, fact: Fact) -> Rc<Ledger> {
        let key = (folder.to_owned(), fact);
        if let Some(held) = self.ledgers.get(&key) {
            return Rc::clone(held);
        }
        let file = format!("{}.yaml", fact.name());
        let listed = self
            .list_liken(folder)
            .entries
            .iter()
            .any(|entry| entry.name == file);
        let read = if listed {
            volume::read_ledger(folder, fact.name())
        } else {
            Ok(Ledger::default())
        };
        let ledger = Rc::new(self.or_name(folder, &format!("{LIKEN}/{file}"), read));
        self.ledgers.insert(key, Rc::clone(&ledger));
        ledger
    }

    /// The videos of a folder, in the order of their names.
    pub fn videos(&mut self, folder: &Path) -> Vec<String> {
        let listing = self.list(folder);
        let videos = listing.entries.iter().filter(|entry| !entry.is_folder());
        videos
            .map(|entry| &entry.name)
            .filter(|name| !skip_name(name) && is_video(name))
            .cloned()
            .collect()
    }

    /// When each video came, by its name. The second time is 0 where no entry of the ledger has the
    /// video, and then the first is the change time. That is the real time of the import: a download
    /// manager sets the modified time to the date of the release, and no program can set the change
    /// time.
    pub fn arrivals(&mut self, folder: &Path, videos: &[String]) -> BTreeMap<String, Arrived> {
        let ledger = self.ledger(folder, Fact::Arrival);
        let held: BTreeMap<&str, i64> = ledger
            .files
            .iter()
            .map(|entry| (entry.path.as_str(), entry.at.unix()))
            .collect();
        let mut arrivals = BTreeMap::new();
        for video in videos {
            let arrived = match held.get(video.as_str()) {
                Some(at) => Arrived {
                    added: *at,
                    noted: *at,
                },
                None => match volume::identity::change_time(&folder.join(video)) {
                    Ok(added) => Arrived { added, noted: 0 },
                    Err(_) => {
                        self.rows.read_error = true;
                        continue;
                    }
                },
            };
            arrivals.insert(video.clone(), arrived);
        }
        arrivals
    }

    /// The row of one file, with its streams beside it in `rows`. None for a file that could not be
    /// read.
    pub fn file(
        &mut self,
        folder: &Path,
        name: &str,
        class: Class,
        place: Place,
        stream: Option<nfo::Stream>,
    ) -> Option<FileRow> {
        let path = folder.join(name);
        let held = match std::fs::metadata(&path) {
            Ok(held) => held,
            Err(_) => {
                self.rows.read_error = true;
                return None;
            }
        };
        let mut row = FileRow {
            path: self.folders.relative(&path),
            container: container_of(name),
            size_bytes: i64::try_from(held.len()).unwrap_or(i64::MAX),
            modified: listing::modified(&held),
            category: class.category,
            role: class.role,
            language: class.language,
            present: true,
            ..FileRow::default()
        };
        if row.category == VIDEO {
            describe(&mut row, name, stream);
            row.trickplay = self.tiles_of(folder, name);
        }
        let is_probed = match row.category {
            VIDEO | AUDIO => true,
            SUBTITLE => is_text_subtitle(name),
            _ => false,
        };
        if is_probed {
            let (titled, entry) = liken_folder_for(place.kind, &path);
            let ledger = self.ledger(&titled, Fact::Probe);
            self.fill(&mut row, ledger.probe_at(&entry), &path);
        }
        Some(row)
    }

    // The folder with the thumbnails of a video, which has the name of the video.
    fn tiles_of(&mut self, folder: &Path, video: &str) -> String {
        let tiles = folder.join(format!("{}{TRICKPLAY}", without_extension(video)));
        if tiles.is_dir() {
            self.folders.relative(&tiles)
        } else {
            String::new()
        }
    }

    /// Every file of a folder but the videos that have a row already. `item` gives the items that a
    /// file is of. It returns the names of the folders in this one.
    pub fn files(
        &mut self,
        folder: &Path,
        place: Place,
        held: &BTreeSet<String>,
        item: &dyn Fn(&str) -> Vec<String>,
    ) -> Vec<String> {
        let listing = self.list(folder);
        let mut below = Vec::new();
        for entry in &listing.entries {
            let name = entry.name.as_str();
            if skip_name(name) || held.contains(name) {
                continue;
            }
            let class = if !entry.is_folder() {
                class_of(name, place)
            } else if !nfo::case::equal(extension(name), TRICKPLAY) {
                below.push(entry.name.clone());
                continue;
            } else if has_video_of(&listing, name) {
                Class {
                    category: TILES,
                    role: role::TILES,
                    language: String::new(),
                }
            } else {
                // The tiles of no video are no use to a player.
                continue;
            };
            let stream = if class.category == VIDEO {
                self.stream_beside(folder, name)
            } else {
                None
            };
            if let Some(mut row) = self.file(folder, name, class, place, stream) {
                row.items = item(name)
                    .iter()
                    .map(|item| FileItem::whole(item))
                    .collect();
                self.rows.files.push(row);
            }
        }
        below
    }

    /// The details of a video in the `.nfo` file with its name.
    pub fn stream_beside(&mut self, folder: &Path, video: &str) -> Option<nfo::Stream> {
        let document = self.or_note(listing::read(
            &folder.join(format!("{}.nfo", without_extension(video))),
        ))?;
        nfo::read_stream(&document)
            .ok()
            .filter(nfo::Stream::present)
    }

    /// The extras folder of a title, whose files are all of that title.
    pub fn extras(&mut self, folder: &Path, name: &str, item: &str) {
        let place = Place {
            extras: extras_folder_name(name),
            ..Place::title(self.folders.kind)
        };
        self.files(&folder.join(name), place, &BTreeSet::new(), &|_| {
            vec![item.to_owned()]
        });
    }

    /// Finds the outputs of the videos that are gone, and the temporary files of writers that stopped.
    pub fn sweep(&mut self, title: &Path) {
        if !self.folders.sweeps {
            return;
        }
        let Folders {
            root,
            kind,
            ignore,
            now,
            ..
        } = self.folders;
        let found =
            volume::orphans::sweep_title(root, *kind, title, &|name| ignore.contains(name), *now);
        self.rows.orphans.extend(found.outputs);
        self.rows.temporaries.extend(found.temporaries);
    }
}

/// When a video came into the library.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(super) struct Arrived {
    pub added: i64,
    /// The time in the ledger, and 0 for a video without one.
    pub noted: i64,
}

/// The earlier of two times, where 0 is none.
pub(super) fn earlier(one: i64, other: i64) -> i64 {
    match (one, other) {
        (0, time) | (time, 0) => time,
        (one, other) => one.min(other),
    }
}

/// The size and the codecs of a video, before any probe read it. The `.nfo` file says more than the
/// name, because a program that read the video wrote it.
pub(super) fn describe(row: &mut FileRow, name: &str, stream: Option<nfo::Stream>) {
    let stream = stream.unwrap_or_default();
    let (width, height) = picture_size(name);
    row.width = if stream.width > 0 {
        stream.width
    } else {
        width
    };
    row.height = if stream.height > 0 {
        stream.height
    } else {
        height
    };
    row.video_codec = stream.video_codec;
    row.audio_codec = stream.audio_codec;
    row.duration_ms = stream.duration_ms;
}

/// Whether a folder has a video of the same name as these tiles, also one that a download manager is
/// moving, or one in a format that the walk reads nothing of.
fn has_video_of(listing: &Listing, tiles: &str) -> bool {
    let base = nfo::case::lower(without_extension(tiles));
    listing
        .entries
        .iter()
        .filter(|entry| !entry.is_folder())
        .any(|entry| {
            let name = entry.name.strip_suffix(".backup~").unwrap_or(&entry.name);
            let name = name.strip_suffix(".partial~").unwrap_or(name);
            !skip_name(name)
                && volume::names::is_present_video(name)
                && nfo::case::lower(without_extension(name)) == base
        })
}
