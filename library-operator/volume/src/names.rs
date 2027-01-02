//! What the name of a file or a folder on a volume says.

use std::ffi::OsString;
use std::fs;
use std::hash::{BuildHasher, RandomState};
use std::io;
use std::path::{Component, Path, PathBuf};

/// The directory beside a title that holds the files of library-operator.
pub const LIKEN: &str = ".liken";
/// The directory at the root of a library that holds the people.
pub const CONTRIBUTORS: &str = ".contributors";
/// The entry path of the folder's own title in a ledger.
pub const SELF: &str = ".";
/// What the name of each temporary file has in it.
pub const TEMPORARY_MARK: &str = ".liken-tmp-";
/// The extension of a directory with the tiles of a video, as Jellyfin names it.
pub const TRICKPLAY: &str = ".trickplay";

/// The directories in `.liken` where a tool keeps its records.
pub(crate) const APPEARANCES: &str = "appearances";
pub(crate) const TITLES: &str = "titles";
pub(crate) const DIALOGUE: &str = "dialogue";

/// How many folders can be above a film.
pub const MOVIE_GROUPING_DEPTH: usize = 8;

// The mark in the name of a file that a tool is still writing, before the name
// of its host and a number: that of its process, or a random one.
const PARTIAL_MARK: &str = ".partial-";

const VIDEOS: [&str; 12] = [
    ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".webm", ".ts", ".m2ts", ".wmv", ".mpg", ".mpeg",
    ".flv",
];

// The other extensions that Jellyfin 12.4 reads as a video (NamingOptions).
const OTHER_VIDEOS: [&str; 38] = [
    ".001", ".3g2", ".3gp", ".amv", ".asf", ".asx", ".bin", ".bivx", ".divx", ".dv", ".dvr-ms",
    ".f4v", ".fli", ".ifo", ".img", ".iso", ".m2t", ".m2v", ".mk3d", ".mpe", ".mts", ".mxf",
    ".nrg", ".nsv", ".nuv", ".ogm", ".ogv", ".pva", ".qt", ".rec", ".rm", ".rmvb", ".strm",
    ".svq3", ".tp", ".ty", ".viv", ".vob",
];
const RARE_VIDEOS: [&str; 3] = [".vp3", ".wtv", ".xvid"];

// What a desktop or a storage appliance leaves beside the media. A scanner that
// reads `#recycle` on a Synology gets an error on every walk.
const NO_MEDIA: [&str; 7] = [
    "thumbs.db",
    "desktop.ini",
    "#recycle",
    "@eadir",
    "$recycle.bin",
    "lost+found",
    "system volume information",
];

const EXTRAS: [&str; 10] = [
    "extras",
    "featurettes",
    "trailers",
    "behind the scenes",
    "deleted scenes",
    "interviews",
    "scenes",
    "shorts",
    "clips",
    "other",
];

/// What a library holds.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Kind {
    Movies,
    Series,
    Franchises,
}

impl Kind {
    pub fn named(name: &str) -> Option<Self> {
        match name {
            "movies" => Some(Self::Movies),
            "series" => Some(Self::Series),
            "franchises" => Some(Self::Franchises),
            _ => None,
        }
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::Movies => "movies",
            Self::Series => "series",
            Self::Franchises => "franchises",
        }
    }
}

/// The part of a name from its last dot on, or nothing. Other than in
/// [`Path::extension`], the dot is in it, and `.nfo` is all extension.
pub fn extension(name: &str) -> &str {
    let base = name.rsplit('/').next().unwrap_or(name);
    base.rfind('.').map_or("", |at| &base[at..])
}

pub(crate) fn without_extension(name: &str) -> &str {
    &name[..name.len() - extension(name).len()]
}

fn has_extension(name: &str, of: &[&str]) -> bool {
    let extension = extension(name).to_lowercase();
    of.contains(&extension.as_str())
}

pub(crate) fn is_trickplay(name: &str) -> bool {
    has_extension(name, &[TRICKPLAY])
}

/// Whether a walk catalogs the file as a video.
pub fn is_video(name: &str) -> bool {
    has_extension(name, &VIDEOS)
}

/// Whether a file is a video for a question that decides about a removal. More
/// extensions count than for [`is_video`], so that more is kept.
pub fn is_present_video(name: &str) -> bool {
    is_video(name) || has_extension(name, &OTHER_VIDEOS) || has_extension(name, &RARE_VIDEOS)
}

/// Whether a walk leaves a name out: a hidden one, or what a desktop or a
/// storage appliance leaves behind.
pub fn skip_name(name: &str) -> bool {
    name.starts_with('.') || NO_MEDIA.contains(&name.to_lowercase().as_str())
}

/// The name of a folder with the extras of a title, in lower case.
pub fn extras_folder_name(name: &str) -> Option<&'static str> {
    let lower = name.trim().to_lowercase();
    EXTRAS.into_iter().find(|extras| *extras == lower)
}

/// Whether a file is one that its writer did not finish.
pub fn is_partial(name: &str) -> bool {
    name.contains(TEMPORARY_MARK)
        || name
            .split_once(PARTIAL_MARK)
            .is_some_and(|(_, writer)| names_a_writer(writer))
}

// A host and a number. A host can have a hyphen, so the number is
// after the last one.
fn names_a_writer(writer: &str) -> bool {
    writer.rsplit_once('-').is_some_and(|(host, process)| {
        !host.is_empty() && !process.is_empty() && process.bytes().all(|c| c.is_ascii_digit())
    })
}

/// A new name for a file that a tool writes before it lands on its target, with
/// [`Volume::land_partial`](crate::Volume::land_partial). The pods of one index
/// have the same host name, and a process has the same number in each, so the
/// name has a random number.
pub fn partial(target: &Path, host: &str) -> PathBuf {
    let mut name = target.as_os_str().to_owned();
    name.push(format!("{PARTIAL_MARK}{host}-{}", random()));
    name.into()
}

/// A number that another writer doesn't have: the keys of a hasher come from the
/// kernel.
pub(crate) fn random() -> u32 {
    RandomState::new().hash_one(()) as u32
}

/// Whether the second path is a partial file of the first one.
pub(crate) fn is_partial_of(target: &Path, partial: &Path) -> bool {
    let (target_name, name) = (base(target), base(partial));
    target.parent() == partial.parent()
        && name
            .strip_prefix(target_name.as_str())
            .and_then(|rest| rest.strip_prefix(PARTIAL_MARK))
            .is_some_and(names_a_writer)
}

pub(crate) fn is_partial_of_host(name: &str, host: &str) -> bool {
    !host.is_empty() && name.contains(&format!("{PARTIAL_MARK}{host}-"))
}

/// The last part of a path. Bytes that are no UTF-8 are replaced, so the name is
/// for a comparison, and never for a new path.
pub(crate) fn base(path: &Path) -> String {
    path.file_name()
        .map(|name| name.to_string_lossy().into_owned())
        .unwrap_or_default()
}

/// A path for a note or a comparison.
pub(crate) fn text(path: &Path) -> String {
    path.to_string_lossy().into_owned()
}

/// The path of a file beside another one, with a name around the other's name.
pub(crate) fn beside(path: &Path, before: &str, after: &str) -> PathBuf {
    let mut name = OsString::from(before);
    name.push(path.file_name().unwrap_or_default());
    name.push(after);
    path.with_file_name(name)
}

/// The names in a path, without what stays in place.
pub(crate) fn parts(path: &Path) -> Vec<String> {
    let parts = path.components().filter_map(|part| match part {
        Component::Normal(name) => Some(name.to_string_lossy().into_owned()),
        Component::ParentDir => Some("..".to_owned()),
        _ => None,
    });
    parts.collect()
}

/// Whether a path stays below the folder that it is relative to.
pub(crate) fn is_local(path: &str) -> bool {
    let mut depth = 0usize;
    for part in Path::new(path).components() {
        match part {
            Component::Normal(_) => depth += 1,
            Component::CurDir => {}
            Component::ParentDir if depth > 0 => depth -= 1,
            _ => return false,
        }
    }
    !path.is_empty()
}

/// The folder whose `.liken` has the entries of a file, and the path of its
/// entry there. The files in the extras folder of a film belong to the film.
pub fn liken_folder_for(kind: Kind, absolute: &Path) -> (PathBuf, String) {
    let folder = absolute.parent().unwrap_or(Path::new("."));
    if kind == Kind::Movies
        && extras_folder_name(&base(folder)).is_some()
        && let Some(title) = folder.parent()
    {
        return (
            title.to_owned(),
            format!("{}/{}", base(folder), base(absolute)),
        );
    }
    (folder.to_owned(), base(absolute))
}

/// The folder of the title that holds a path. For a series, that is the folder at
/// the root, and for a film the first one on the way down that
/// [`is_movie_title_folder`]. A folder on the way that is no longer there is the
/// answer too, because a walk of it takes its rows out.
pub fn title_folder_of(root: &Path, kind: Kind, absolute: &Path) -> Option<PathBuf> {
    let below = absolute.strip_prefix(root).ok()?;
    let mut parts = below.components();
    if below.components().any(|part| part == Component::ParentDir) {
        return None;
    }
    if kind == Kind::Series {
        return parts.next().map(|first| root.join(first));
    }
    let mut folder = root.to_owned();
    for part in parts.take(MOVIE_GROUPING_DEPTH + 1) {
        folder.push(part);
        match fs::metadata(&folder) {
            Err(error) if error.kind() == io::ErrorKind::NotFound => return Some(folder),
            Ok(found) if found.is_dir() => {}
            _ => return None,
        }
        if is_movie_title_folder(&folder) {
            return Some(folder);
        }
    }
    None
}

/// Whether a folder has a film: a `movie.nfo`, or a video. A folder with neither
/// groups other folders.
pub fn is_movie_title_folder(folder: &Path) -> bool {
    if fs::metadata(folder.join("movie.nfo")).is_ok_and(|found| !found.is_dir()) {
        return true;
    }
    let Ok(entries) = fs::read_dir(folder) else {
        return false;
    };
    let entries: io::Result<Vec<_>> = entries.collect();
    entries.is_ok_and(|entries| {
        entries.iter().any(|entry| {
            let name = entry.file_name().to_string_lossy().into_owned();
            entry.file_type().is_ok_and(|kind| !kind.is_dir())
                && !skip_name(&name)
                && is_video(&name)
        })
    })
}
