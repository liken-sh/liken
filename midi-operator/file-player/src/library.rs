use std::collections::BTreeMap;
use std::fmt::Write;
use std::io::{self, Read};
use std::path::Path;

use clock::log::quoted;

use crate::names::{cut_to, folder_of, names_of, place_of, says_drums};
use crate::song::Song;
use crate::walk::{Found, Root, Walk, reason_of};

// The files can be anybody's, so each thing that we count has an end.
/// The numbers of a Program Change.
pub const MOST_SONGS: usize = 128;
/// Some 200,000 notes. The largest songs have a tenth of it.
const LARGEST_FILE: u64 = 2 << 20;
const MOST_READ: usize = 1_000; // MIDI files
const MOST_REFUSED: usize = 50;
const LONGEST_LIST: usize = 60_000; // bytes. The operator reads 64 KiB.

/// The number of each file. A file keeps it while it exists, because the operator says the
/// number again in each bar.
pub type Numbers = BTreeMap<String, usize>;

/// The numbers that a file ever had, by their place.
pub struct Used([bool; MOST_SONGS + 1]);

impl Default for Used {
    fn default() -> Self {
        Self([false; MOST_SONGS + 1])
    }
}

/// A file that can play, as the operator and the page show it.
#[derive(Clone, Debug)]
pub struct Entry {
    pub file: Found,
    pub name: String,
    pub style: String,
    pub program: usize,
    /// Without its notes.
    pub song: Song,
}

/// A file that can't play, and why.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Refusal {
    pub file: String,
    pub why: String,
}

/// Every file below a directory.
#[derive(Clone, Debug, Default)]
pub struct Library {
    /// In the order of their paths.
    pub entries: Vec<Entry>,
    pub refused: Vec<Refusal>,
}

impl Library {
    pub fn numbers(&self) -> Numbers {
        self.entries
            .iter()
            .map(|entry| (entry.file.text.clone(), entry.program))
            .collect()
    }

    fn refuse(&mut self, file: &str, why: String) {
        self.refused.push(Refusal {
            file: file.to_owned(),
            why,
        });
    }
}

/// Reads every MIDI file below a directory, for a Sequencer on a channel. The files in
/// `known` keep their numbers. No new file gets a number in `used`, if there are others.
/// `watch` is called with each directory before it's read.
pub fn read_library(
    directory: &Path,
    channel: u8,
    known: &Numbers,
    used: &mut Used,
    watch: &mut dyn FnMut(&Path),
) -> Library {
    let mut library = Library::default();
    let root = match Root::open(directory) {
        Ok(root) => root,
        Err(error) => {
            library.refuse(&directory.to_string_lossy(), reason_of(&error));
            return library;
        }
    };
    let mut watch_below = |path: &Path| watch(&directory.join(path));
    let mut walk = Walk::new(&root, &mut watch_below);
    walk.directory(Path::new(""), 0);
    let (mut files, refused) = (walk.files, walk.refused);
    library.refused = refused;
    files.sort_by(|a, b| place_of(&a.text).cmp(&place_of(&b.text)));
    if files.len() > MOST_READ {
        let count = files.len();
        let why = format!(
            "{} has {count} MIDI files, and only the first {MOST_READ} are read",
            directory.display()
        );
        library.refuse(&files[MOST_READ].text, why);
        files.truncate(MOST_READ);
    }
    let names = names_of(
        &files
            .iter()
            .map(|file| file.text.as_str())
            .collect::<Vec<_>>(),
    );
    let mut numbers = [false; MOST_SONGS + 1];
    let known: Vec<usize> = files
        .iter()
        .map(|file| known.get(&file.text).copied().unwrap_or(0))
        .collect();
    known
        .iter()
        .filter(|&&number| number != 0)
        .for_each(|&number| numbers[number] = true);
    let mut free = MOST_SONGS as i64 - known.iter().filter(|&&number| number != 0).count() as i64;
    for ((file, name), program) in files.into_iter().zip(names).zip(known) {
        if program == 0 && free == 0 {
            let why =
                format!("a Sequencer can have {MOST_SONGS} patterns, and other files have them");
            library.refuse(&file.text, why);
            continue;
        }
        match read_song(&root, &file, channel) {
            Ok(song) => {
                free -= i64::from(program == 0);
                let style = folder_of(&file.text);
                library.entries.push(Entry {
                    file,
                    name,
                    style,
                    program,
                    song: song.without_notes(),
                });
            }
            Err(failure) => library.refuse(&file.text, failure.why()),
        }
    }
    for entry in &mut library.entries {
        if entry.program == 0 {
            entry.program = free_number(&numbers, &used.0);
            numbers[entry.program] = true;
        }
        used.0[entry.program] = true;
    }
    // The first file plays without a choice, so it's one that sounds.
    library.entries.sort_by_key(|entry| entry.song.is_silent());
    library
}

/// Returns the lowest number that no file has, and one that no file ever had if there is
/// one. The operator can still say the number of a file that is gone.
fn free_number(numbers: &[bool], used: &[bool]) -> usize {
    let mut free = (1..=MOST_SONGS).filter(|&number| !numbers[number]);
    let first = free.clone().next().unwrap_or_default();
    free.find(|&number| !used[number]).unwrap_or(first)
}

/// Why a file can't play.
pub enum Failure {
    System(&'static str, io::Error),
    File(String),
}

impl Failure {
    /// The reason without the path, which stands before it.
    pub fn why(&self) -> String {
        match self {
            Self::System(_, error) => reason_of(error),
            Self::File(why) => why.clone(),
        }
    }

    /// The reason with what failed.
    pub fn at(&self, path: &Path) -> String {
        match self {
            Self::System(call, error) => format!("{call} {}: {}", path.display(), reason_of(error)),
            Self::File(why) => why.clone(),
        }
    }
}

/// Reads one file.
pub fn read_song(root: &Root, name: &Found, channel: u8) -> Result<Song, Failure> {
    let file = root
        .open_file(&name.path)
        .map_err(|error| Failure::System("openat", error))?;
    let about = file
        .metadata()
        .map_err(|error| Failure::System("stat", error))?;
    if !about.is_file() {
        return Err(Failure::File("this isn't a file".into()));
    }
    let mut data = Vec::new();
    file.take(LARGEST_FILE + 1)
        .read_to_end(&mut data)
        .map_err(|error| Failure::System("read", error))?;
    if data.len() as u64 > LARGEST_FILE {
        let most = LARGEST_FILE >> 20;
        return Err(Failure::File(format!(
            "the file has more than {most} MiB, and no song is that large"
        )));
    }
    let read = midifile::Song::read(&data).map_err(Failure::File)?;
    let song = Song::arrange(&read, channel, says_drums(&name.text)).map_err(Failure::File)?;
    Ok(Song {
        path: name.text.clone(),
        ..song
    })
}

/// Opens the directory again, and reads one file.
pub fn read_again(directory: &Path, name: &Found, channel: u8) -> Result<Song, String> {
    let root = Root::open(directory).map_err(|error| {
        format!(
            "opening the directory of the files: open {}: {}",
            directory.display(),
            reason_of(&error)
        )
    })?;
    read_song(&root, name, channel).map_err(|failure| failure.at(&name.path))
}

/// Writes the list that the operator reads. A JSON string is also one of YAML, whatever the
/// name of a file has in it.
pub fn describe(library: &Library) -> String {
    let mut list = String::from("patterns:\n");
    for Entry {
        name,
        style,
        program,
        song,
        ..
    } in &library.entries
    {
        let _ = writeln!(
            list,
            "  - {{ name: {}, style: {}, program: {program}, beats: {}, unit: {}, quarterNotesPerMinute: {} }}",
            quoted(name),
            quoted(style),
            song.beats,
            song.unit,
            song.quarter_notes_per_minute
        );
    }
    if !library.refused.is_empty() {
        list.push_str("refused:\n");
    }
    for each in library.refused.iter().take(MOST_REFUSED) {
        if list.len() > LONGEST_LIST {
            break;
        }
        let _ = writeln!(
            list,
            "  - {{ file: {}, why: {} }}",
            json(&each.file),
            json(&each.why)
        );
    }
    list
}

fn json(text: &str) -> String {
    let text: String = cut_to(text, 300)
        .chars()
        .map(|letter| if letter.is_control() { ' ' } else { letter })
        .collect();
    let written = serde_json::Value::String(text).to_string();
    // YAML takes these two for the end of a line.
    written
        .replace('\u{2028}', "\\u2028")
        .replace('\u{2029}', "\\u2029")
        .replace('\u{fffd}', "\\ufffd")
}
