//! What is left of a video that is gone: its tiles, its records, and the texts of
//! what is said in it. A walk names them, and [`Volume::remove_orphan`] looks
//! again before it removes one.

use std::collections::HashSet;
use std::ffi::OsStr;
use std::fs::{self, DirEntry};
use std::io::ErrorKind;
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use crate::error::{At, Error};
use crate::names::{
    self, APPEARANCES, DIALOGUE, Kind, LIKEN, TEMPORARY_MARK, TITLES, extras_folder_name,
    is_present_video, skip_name, without_extension,
};
use crate::partials::sorted;
use crate::write::{Volume, orphan_aside, remove_all, remove_one};

// Twice as long as Kubernetes lets a worker run, so no writer has such a file.
const STALE_AFTER: Duration = Duration::from_secs(48 * 60 * 60);

// What a download manager puts after the name of a video while it moves the file.
// The video is still there.
const MOVING: [&str; 2] = [".backup~", ".partial~"];

// The directories with records of one video, and what each record has after the
// name of the video.
const RECORDS: [(&str, &[&str]); 2] = [
    (APPEARANCES, &[".jsonl", ".matches.json", ".spans.json"]),
    (TITLES, &[".jsonl"]),
];

const TEXT: &str = ".srt";

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum OrphanKind {
    /// The directory with the tiles of a video.
    Tiles,
    /// Everything that the tools recorded about a video.
    Records,
    /// One text of what is said in a video.
    Dialogue,
}

impl OrphanKind {
    pub fn named(name: &str) -> Option<Self> {
        match name {
            "tiles" => Some(Self::Tiles),
            "records" => Some(Self::Records),
            "dialogue" => Some(Self::Dialogue),
            _ => None,
        }
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::Tiles => "tiles",
            Self::Records => "records",
            Self::Dialogue => "dialogue",
        }
    }
}

/// An output of a video that is gone.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Orphan {
    /// The folder of the title, relative to the root of the library.
    pub title: String,
    /// The path in the folder of the title: the directory of the tiles, the video
    /// that the records are for, or the name of the text beside that video.
    pub entry: String,
    pub kind: OrphanKind,
}

/// What a walk of one title found.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Sweep {
    pub outputs: Vec<Orphan>,
    /// The temporary files that a stopped writer left beside the media.
    pub temporaries: Vec<PathBuf>,
}

/// Finds what is left of the videos that are gone from a title. `skip` says which
/// folders the library ignores. A title without any video has nothing, because
/// its videos may still be arriving, or a network volume may hide them.
pub fn sweep_title(
    root: &Path,
    kind: Kind,
    title: &Path,
    skip: &dyn Fn(&str) -> bool,
    now: SystemTime,
) -> Sweep {
    let mut sweep = Sweep::default();
    let Ok(folders) = Folder::all(kind, title, skip) else {
        return sweep;
    };
    let folders: Vec<Folder> = folders.into_iter().flatten().collect();
    let has_video = folders
        .iter()
        .any(|folder| !folder.video_stems().is_empty());
    let relative = |path: &Path, to: &Path| names::text(path.strip_prefix(to).unwrap_or(path));
    for folder in &folders {
        for entry in &folder.entries {
            let path = entry.path();
            if names::base(&path).contains(TEMPORARY_MARK) && temporary_is_stale(&path, now) {
                sweep.temporaries.push(path);
            }
        }
        if !has_video {
            continue;
        }
        let orphans = folder.orphans().into_iter();
        sweep.outputs.extend(orphans.map(|(kind, name)| Orphan {
            title: relative(title, root),
            entry: relative(&folder.path.join(name), title),
            kind,
        }));
    }
    sweep
}

struct Folder {
    path: PathBuf,
    entries: Vec<DirEntry>,
}

impl Folder {
    fn read(path: &Path) -> Result<Self, Error> {
        let entries: Result<Vec<_>, _> = fs::read_dir(path).at(path)?.collect();
        Ok(Self {
            path: path.to_owned(),
            entries: sorted(entries.at(path)?.into_iter()),
        })
    }

    // The folder of a title, and the folders in it that can have videos: those
    // with extras, and every folder of a series.
    fn all(
        kind: Kind,
        title: &Path,
        skip: &dyn Fn(&str) -> bool,
    ) -> Result<Vec<Result<Self, Error>>, Error> {
        let first = Self::read(title)?;
        let inner: Vec<_> = first
            .directories()
            .filter(|name| {
                !skip_name(name)
                    && !skip(name)
                    && !names::is_trickplay(name)
                    && (kind == Kind::Series || extras_folder_name(name).is_some())
            })
            .map(|name| Self::read(&title.join(name)))
            .collect();
        Ok(std::iter::once(Ok(first)).chain(inner).collect())
    }

    fn directories(&self) -> impl Iterator<Item = String> {
        let is_directory = |entry: &&DirEntry| entry.file_type().is_ok_and(|kind| kind.is_dir());
        self.entries.iter().filter(is_directory).map(name_of)
    }

    // The videos that are here, also those that are being moved.
    fn videos(&self) -> impl Iterator<Item = String> {
        self.entries
            .iter()
            .filter(|entry| entry.file_type().is_ok_and(|kind| !kind.is_dir()))
            .filter_map(|entry| {
                let name = name_of(entry);
                let name = MOVING.iter().fold(name.as_str(), |name, end| {
                    name.strip_suffix(end).unwrap_or(name)
                });
                (!skip_name(name) && is_present_video(name)).then(|| name.to_owned())
            })
    }

    // Their names without the extension, in lower case. Tiles have the name of
    // their video that way, and a better copy of a film often has another
    // extension.
    fn video_stems(&self) -> HashSet<String> {
        self.videos()
            .map(|name| without_extension(&name).to_lowercase())
            .collect()
    }

    fn orphans(&self) -> Vec<(OrphanKind, String)> {
        let stems = self.video_stems();
        let mut orphans: Vec<_> = self
            .directories()
            .filter(|name| !skip_name(name) && names::is_trickplay(name))
            .filter(|name| !stems.contains(&without_extension(name).to_lowercase()))
            .map(|name| (OrphanKind::Tiles, name))
            .collect();
        if !self.entries.iter().any(|entry| entry.file_name() == LIKEN) {
            return orphans;
        }
        let gone = |video: &String| !is_there(&self.path, video);
        let records = self.recorded_videos().into_iter().filter(gone);
        orphans.extend(records.map(|video| (OrphanKind::Records, video)));
        let texts = files_in(&self.path.join(LIKEN).join(DIALOGUE)).into_iter();
        let texts = texts.filter(|text| self.lacks_video_of(text));
        orphans.extend(texts.map(|text| (OrphanKind::Dialogue, text)));
        orphans
    }

    fn recorded_videos(&self) -> Vec<String> {
        let mut videos = Vec::new();
        for (directory, ends) in RECORDS {
            for name in files_in(&self.path.join(LIKEN).join(directory)) {
                let mut stems = ends.iter().filter_map(|end| name.strip_suffix(end));
                let video = stems.find(|video| is_present_video(video));
                if let Some(video) = video
                    && !names::is_partial(&name)
                    && !videos.iter().any(|held| held == video)
                {
                    videos.push(video.to_owned());
                }
            }
        }
        videos
    }

    // Whether the video is gone that a text is for.
    fn lacks_video_of(&self, text: &str) -> bool {
        video_of_text(text).is_some_and(|video| {
            let video = video.to_lowercase();
            !self.videos().any(|held| held.to_lowercase() == video)
        })
    }
}

fn name_of(entry: &DirEntry) -> String {
    entry.file_name().to_string_lossy().into_owned()
}

fn files_in(directory: &Path) -> Vec<String> {
    let entries = fs::read_dir(directory).into_iter().flatten().flatten();
    sorted(entries.filter(|entry| entry.file_type().is_ok_and(|kind| kind.is_file())))
        .iter()
        .map(name_of)
        .collect()
}

// Whether a video is in a folder, also under a name that a move gives it. A
// volume that refuses to say it keeps the video, and so everything of it.
fn is_there(folder: &Path, video: &str) -> bool {
    std::iter::once("").chain(MOVING).any(|end| {
        let found = fs::symlink_metadata(folder.join(format!("{video}{end}")));
        !found.is_err_and(|error| error.kind() == ErrorKind::NotFound)
    })
}

/// The video that a text in `.liken/dialogue` is for. The name of the text is the
/// name of the video, the language, and `.srt`.
pub(crate) fn video_of_text(text: &str) -> Option<&str> {
    let stem = text.strip_suffix(TEXT)?;
    let video = without_extension(stem);
    let is_text =
        video != stem && is_present_video(video) && !skip_name(text) && !names::is_partial(text);
    is_text.then_some(video)
}

// Whether a title has a video anywhere. A folder that can't be read counts as
// one.
fn has_video(kind: Kind, title: &Path) -> bool {
    Folder::all(kind, title, &|_| false).map_or(true, |folders| {
        folders.iter().any(|folder| {
            folder
                .as_ref()
                .map_or(true, |folder| folder.videos().next().is_some())
        })
    })
}

/// The directory of tiles that `replace_earlier_tree` moved out of the way, by its
/// temporary name.
pub(crate) fn tiles_set_aside(path: &Path) -> Option<PathBuf> {
    let name = names::base(path);
    let (tiles, _) = name.split_once(&format!(".earlier{TEMPORARY_MARK}"))?;
    Some(path.with_file_name(tiles.strip_prefix('.').unwrap_or(tiles)))
}

/// Whether the folder of some tiles has no video for them.
pub(crate) fn no_video_for(tiles: &Path) -> Result<bool, Error> {
    let folder = Folder::read(tiles.parent().unwrap_or(Path::new(".")))?;
    let stem = without_extension(&names::base(tiles)).to_lowercase();
    Ok(!folder.video_stems().contains(&stem))
}

/// Whether nothing in a temporary file or directory changed for two days. ffmpeg
/// writes the tiles into a directory below it, and a rename changes only the
/// change time.
pub(crate) fn temporary_is_stale(path: &Path, now: SystemTime) -> bool {
    newest_change(path)
        .ok()
        .and_then(|newest| now.duration_since(newest).ok())
        .is_some_and(|age| age > STALE_AFTER)
}

fn newest_change(path: &Path) -> Result<SystemTime, Error> {
    let found = fs::symlink_metadata(path).at(path)?;
    let at = |seconds: i64, nanoseconds: i64| {
        let seconds = Duration::from_secs(u64::try_from(seconds).unwrap_or(0));
        UNIX_EPOCH + seconds + Duration::from_nanos(u64::try_from(nanoseconds).unwrap_or(0))
    };
    let mut newest =
        at(found.mtime(), found.mtime_nsec()).max(at(found.ctime(), found.ctime_nsec()));
    if found.is_dir() {
        for entry in fs::read_dir(path).at(path)? {
            newest = newest.max(newest_change(&entry.at(path)?.path())?);
        }
    }
    Ok(newest)
}

impl Volume {
    /// Removes an output of a video that is gone, and says whether it did. It
    /// builds each path from the title and the entry, and looks again whether the
    /// video is gone and whether the title still has one.
    pub fn remove_orphan(&self, root: &Path, kind: Kind, orphan: &Orphan) -> Result<bool, Error> {
        let (title, entry) = (&orphan.title, &orphan.entry);
        let is_in_title = names::is_local(title)
            && names::is_local(entry)
            && (1..=2).contains(&names::parts(Path::new(entry)).len());
        if !is_in_title {
            return Err(Error::Refused(format!(
                "refusing {entry:?} in {title:?}: it is no name in the title or in one folder of it"
            )));
        }
        let title = root.join(title);
        let path = title.join(entry);
        match orphan.kind {
            OrphanKind::Tiles => self.remove_orphan_tiles(kind, &title, &path),
            OrphanKind::Records => remove_orphan_records(kind, &title, &path),
            OrphanKind::Dialogue => self.remove_orphan_dialogue(kind, &title, &path),
        }
    }

    // The directory gets a temporary name first, so no player shows half of the
    // tiles.
    fn remove_orphan_tiles(&self, kind: Kind, title: &Path, path: &Path) -> Result<bool, Error> {
        if !names::is_trickplay(&names::base(path)) {
            let why = format!("it is no {} directory", names::TRICKPLAY);
            return Err(Error::refused("remove", path, why));
        }
        let found = fs::symlink_metadata(path).at(path)?;
        if !found.is_dir() || !no_video_for(path)? || !has_video(kind, title) {
            return Ok(false);
        }
        let aside = orphan_aside(self, path);
        fs::rename(path, &aside).at(path)?;
        // What is left gets its name back, so the next walk finds it.
        remove_all(&aside).inspect_err(|_| {
            let _ = fs::rename(&aside, path);
        })?;
        Ok(true)
    }

    fn remove_orphan_dialogue(&self, kind: Kind, title: &Path, path: &Path) -> Result<bool, Error> {
        let name = names::base(path);
        if video_of_text(&name).is_none() {
            return Err(Error::refused("remove", path, "it is no text of a video"));
        }
        let folder = Folder::read(path.parent().unwrap_or(title))?;
        if !folder.lacks_video_of(&name) || !has_video(kind, title) {
            return Ok(false);
        }
        let text = format!("{LIKEN}/{DIALOGUE}/{name}");
        self.remove_dialogue_text(&folder.path, &text)
            .map(|()| true)
    }

    /// Removes a text of what is said in a video, by its path in the ledger, such
    /// as `.liken/dialogue/film.mkv.en.srt`.
    pub fn remove_dialogue_text(&self, folder: &Path, text: &str) -> Result<(), Error> {
        let name = names::base(Path::new(text));
        let directory = Path::new(LIKEN).join(DIALOGUE);
        if video_of_text(&name).is_none() || Path::new(text).parent() != Some(&directory) {
            let path = Path::new(text);
            return Err(Error::refused("remove", path, "it is no text of a video"));
        }
        let path = directory.join(&name);
        refuse_links(folder, &path)?;
        remove_one(&folder.join(path))
    }
}

fn remove_orphan_records(kind: Kind, title: &Path, video: &Path) -> Result<bool, Error> {
    let name = names::base(video);
    if !is_present_video(&name) {
        return Err(Error::refused(
            "remove the records of",
            video,
            "it is no video",
        ));
    }
    let folder = video.parent().unwrap_or(title);
    if is_there(folder, &name) || !has_video(kind, title) {
        return Ok(false);
    }
    let liken = folder.join(LIKEN);
    for directory in [liken.clone(), liken.join(APPEARANCES), liken.join(TITLES)] {
        if fs::symlink_metadata(&directory).is_ok_and(|found| found.is_symlink()) {
            return Err(Error::refused(
                "go through",
                &directory,
                "it is a symbolic link",
            ));
        }
    }
    let mut removed = false;
    for (directory, ends) in RECORDS {
        for end in ends {
            let record = liken.join(directory).join(format!("{name}{end}"));
            match fs::symlink_metadata(&record) {
                Ok(found) if found.is_file() => {
                    remove_one(&record)?;
                    removed = true;
                }
                Err(error) if error.kind() != ErrorKind::NotFound => {
                    return Err(Error::io(&record, error));
                }
                _ => {}
            }
        }
    }
    Ok(removed)
}

// A link can lead out of the library.
fn refuse_links(folder: &Path, path: &Path) -> Result<(), Error> {
    let mut at = folder.to_owned();
    for part in path.iter().filter(|part| *part != OsStr::new(".")) {
        at.push(part);
        if fs::symlink_metadata(&at).at(&at)?.is_symlink() {
            return Err(Error::refused("go through", &at, "it is a symbolic link"));
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_video_of_a_text() {
        let cases = [
            ("film.mkv.en.srt", Some("film.mkv")),
            ("film.mkv.pt-BR.srt", Some("film.mkv")),
            ("film.en.srt", None),
            ("film.mkv.srt", None),
            ("film.mkv.en.vtt", None),
            (".film.mkv.en.srt", None),
            ("film.mkv.en.srt.liken-tmp-job.srt", None),
        ];
        for (text, video) in cases {
            assert_eq!(video_of_text(text), video, "{text}");
        }
    }

    #[test]
    fn a_name_has_an_extension_from_its_last_dot_on() {
        assert_eq!(names::extension("a.b.mkv"), ".mkv");
        assert_eq!(names::extension("a"), "");
        assert_eq!(without_extension(".nfo"), "");
    }
}
