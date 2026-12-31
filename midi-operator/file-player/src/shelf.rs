use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::{fs, io};

use clock::{error_text, log};

use crate::library::{
    Entry, Library, MOST_SONGS, Numbers, Used, describe, read_again, read_library,
};
use crate::song::Song;
use crate::walk::Found;

/// Beside the list, for a program that starts again in its pod.
const NUMBERS_FILE: &str = "numbers.json";

/// How many meters the first songs can have, because each song takes memory.
const MOST_METERS: usize = 8;

/// Has the files, and gets the one that plays. It runs in a thread of its own, because a
/// disk can be slow and the clock doesn't wait.
pub struct Shelf {
    directory: PathBuf,    // of the files
    list: Option<PathBuf>, // the directory for the list, when somebody reads it
    channel: u8,

    /// The number of the last Program Change.
    pub wanted: Option<usize>,
    pub ready: Option<Arc<Ready>>,

    library: Library,
    known: Numbers,
    used: Used,
    written: String,
    missing: Option<usize>, // the number that the log said is missing
}

/// What the player can play at once, from the next bar on.
#[derive(Default)]
pub struct Ready {
    /// Nothing until somebody chooses.
    chosen: Option<Arc<Song>>,
    /// The first file of the list in each meter. Without a choice, the one in the clock's
    /// meter plays, and nobody knows the meter before the first bar begins.
    first: Vec<Arc<Song>>,
}

impl Ready {
    /// Returns what plays in a meter of the clock. It can be in another meter, and then the
    /// player is silent and says why.
    pub fn song(&self, beats: i64, unit: i64) -> Option<Arc<Song>> {
        let fits = || {
            self.first
                .iter()
                .find(|song| song.beats == beats && song.unit == unit)
        };
        self.chosen
            .as_ref()
            .or_else(fits)
            .or_else(|| self.first.first())
            .cloned()
    }
}

impl Shelf {
    /// The channel counts from 1 to 16.
    pub fn new(directory: &Path, list: Option<PathBuf>, channel: u8) -> Self {
        let known = list.as_deref().map(known_numbers).unwrap_or_default();
        Self {
            directory: directory.to_owned(),
            list,
            channel,
            wanted: None,
            ready: None,
            library: Library::default(),
            known,
            used: Used::default(),
            written: String::new(),
            missing: None,
        }
    }

    /// Reads every file, and writes the list when it changed. `watch` is called with each
    /// directory before it's read.
    pub fn read(&mut self, watch: &mut dyn FnMut(&Path)) {
        self.library = read_library(
            &self.directory,
            self.channel,
            &self.known,
            &mut self.used,
            watch,
        );
        let mut numbers = self.library.numbers();
        for each in &self.library.refused {
            // A file that somebody copies is broken for a moment, and keeps its number.
            if let Some(&number) = self.known.get(&each.file) {
                numbers.insert(each.file.clone(), number);
            }
        }
        self.known = numbers;
        self.keep_first();
        let list = describe(&self.library);
        if list == self.written {
            return;
        }
        for each in &self.library.refused {
            log::warn(
                "A file can't play",
                &[("file", &each.file), ("error", &each.why)],
            );
        }
        log::info(
            "Read the MIDI files",
            &[
                ("directory", &self.directory.display()),
                ("playable", &self.library.entries.len()),
                ("refused", &self.library.refused.len()),
            ],
        );
        match self.write(&list) {
            Ok(()) => self.written = list,
            Err(error) => {
                let message = "Writing the list of the files failed, so a Sequencer can't show or select them";
                log::error(message, &[("error", &error)]);
            }
        }
    }

    fn write(&self, list: &str) -> Result<(), String> {
        let Some(directory) = &self.list else {
            return Ok(());
        };
        let numbers = serde_json::to_vec(&self.known).map_err(|error| error.to_string())?;
        // The numbers come first. A program that starts between the two keeps to them.
        replace_file(&directory.join(NUMBERS_FILE), &numbers)?;
        replace_file(&directory.join(crate::LIST_FILE), list.as_bytes())
    }

    /// Leaves the songs that play without a choice at the first place of their meter in the
    /// list, when a new file would come before them. The first one is what the page of a
    /// recorder shows, and a new file shouldn't end a song. A silent file stays behind the
    /// ones that sound.
    fn keep_first(&mut self) {
        let Some(ready) = &self.ready else { return };
        let entries = &mut self.library.entries;
        for first in &ready.first {
            let Some(at) = entries
                .iter()
                .position(|entry| entry.file.text == first.path)
            else {
                continue;
            };
            let kind = |entry: &Entry| (entry.song.beats, entry.song.unit, entry.song.is_silent());
            let kept = kind(&entries[at]);
            let before = entries
                .iter()
                .position(|entry| kind(entry) == kept)
                .unwrap_or(at);
            entries[before..=at].rotate_right(1);
        }
    }

    /// Gets ready what can play next. `again` reads the files again, also those that are
    /// loaded.
    pub fn load(&mut self, again: bool) {
        let before = self.ready.take().unwrap_or_default();
        let chosen = self.chosen(&before, again);
        // One that is broken now, maybe because somebody copies it right now, goes on with
        // its old notes.
        let is_refused = |song: &&Arc<Song>| {
            self.library
                .refused
                .iter()
                .any(|each| each.file == song.path)
        };
        let mut first: Vec<Arc<Song>> = before.first.iter().filter(is_refused).cloned().collect();
        for entry in &self.library.entries {
            if first.len() == MOST_METERS {
                break;
            }
            if first
                .iter()
                .any(|song| (song.beats, song.unit) == (entry.song.beats, entry.song.unit))
            {
                continue;
            }
            first.extend(self.fetch(&entry.file, &before, again));
        }
        self.ready = Some(Arc::new(Ready { chosen, first }));
    }

    /// Returns the file with the number of the last Program Change, or nothing without one.
    /// A file that is gone, or that can't be read any more, plays on until somebody chooses
    /// another.
    fn chosen(&mut self, before: &Ready, again: bool) -> Option<Arc<Song>> {
        let number = self.wanted?;
        let Some(entry) = self
            .library
            .entries
            .iter()
            .find(|entry| entry.program == number)
        else {
            if self.missing != Some(number) {
                log::warn(
                    "No file has the number of the Program Change",
                    &[("program", &number)],
                );
                self.missing = Some(number);
            }
            return before.chosen.clone();
        };
        self.missing = None;
        self.fetch(&entry.file, before, again)
            .or_else(|| before.chosen.clone())
    }

    /// Returns the song of a file. While it's the same as before, that's the same one, so
    /// that its notes sound on.
    fn fetch(&self, file: &Found, before: &Ready, again: bool) -> Option<Arc<Song>> {
        let old = before
            .chosen
            .iter()
            .chain(&before.first)
            .rfind(|song| song.path == file.text)
            .cloned();
        if old.is_some() && !again {
            return old;
        }
        match read_again(&self.directory, file, self.channel) {
            Ok(song) if old.as_ref().is_some_and(|old| old.plays_as(&song)) => old,
            Ok(song) => Some(Arc::new(song)),
            Err(error) => {
                log::warn(
                    "Reading a file again failed",
                    &[("file", &file.text), ("error", &error)],
                );
                old
            }
        }
    }
}

/// Reads the numbers that the files had before the program started again.
fn known_numbers(list: &Path) -> Numbers {
    let path = list.join(NUMBERS_FILE);
    let known = match fs::read(&path) {
        Ok(data) => serde_json::from_slice::<Numbers>(&data).map_err(|error| error.to_string()),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(Numbers::new()),
        Err(error) => Err(at("open", &path)(error)),
    };
    let known = known.unwrap_or_else(|error| {
        log::warn(
            "Can't read the numbers that the files had, so they get new ones",
            &[("error", &error)],
        );
        Numbers::new()
    });
    if known
        .values()
        .all(|number| (1..=MOST_SONGS).contains(number))
    {
        known
    } else {
        Numbers::new()
    }
}

/// Writes a file that no reader sees half written.
fn replace_file(path: &Path, data: &[u8]) -> Result<(), String> {
    let next = path.with_added_extension("next");
    fs::write(&next, data).map_err(at("open", &next))?;
    let renamed = format!("{} {}", next.display(), path.display());
    fs::rename(&next, path).map_err(|error| format!("rename {renamed}: {}", error_text(&error)))
}

fn at(call: &str, path: &Path) -> impl FnOnce(io::Error) -> String {
    move |error| format!("{call} {}: {}", path.display(), error_text(&error))
}
