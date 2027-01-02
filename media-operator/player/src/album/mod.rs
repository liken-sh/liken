//! An album is one item of the playlist that plays a folder of music files. Its presentation
//! block marks it, and this program puts a timeline of the files in its place. The playback
//! pod does this because only its containers mount the media.

mod order;
pub mod tags;
pub mod title;

use std::ffi::{OsStr, OsString};
use std::fs;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use serde_json::value::RawValue;

use crate::{presentation, timeline};

/// The volume that the containers of the pod share. The display reads a timeline from it
/// to find the album's cover. ipcMountPath in input.go has the same path.
pub const TIMELINE_DIRECTORY: &str = "/ipc";

/// The file extensions of tracks, without regard to case. mpv decodes all of them.
const EXTENSIONS: [&str; 6] = ["mp3", "flac", "m4a", "ogg", "wma", "wav"];

/// The entries that mpv loads for the items. A timeline goes in the place of each album, and
/// every other item stays as it is.
pub fn expand(
    items: Vec<OsString>,
    blocks: &[Box<RawValue>],
    timelines: &Path,
) -> Result<Vec<OsString>, String> {
    items
        .into_iter()
        .enumerate()
        .map(|(index, item)| {
            if !presentation::is_album(blocks.get(index).map(AsRef::as_ref)) {
                return Ok(item);
            }
            let path = timelines.join(format!("album-{}.edl", index + 1));
            write_timeline(Path::new(&item), &path)?;
            Ok(path.into_os_string())
        })
        .collect()
}

/// An album with no tracks is an error, so a Play of an empty or wrong folder fails instead
/// of playing nothing.
fn write_timeline(folder: &Path, path: &Path) -> Result<(), String> {
    let files = files(folder).map_err(|error| format!("reading the album {folder:?}: {error}"))?;
    if files.is_empty() {
        return Err(format!("the album {folder:?} has no audio files"));
    }
    fs::write(path, timeline::write(&files))
        .map_err(|error| format!("writing the timeline of the album {folder:?}: {error}"))
}

/// The absolute paths of the album's tracks, in the order in which they play. The order comes
/// from the names and not from the tags.
///
/// An album with several discs is a folder of folders, so the whole path in the album counts:
/// CD1 plays before CD2, and each disc keeps its own order. A name that starts with a dot is
/// left out, because macOS and sync tools write hidden files beside the real ones. A symbolic link
/// to a folder is no folder here, so it has no tracks.
pub fn files(album: &Path) -> io::Result<Vec<PathBuf>> {
    let album: PathBuf = std::path::absolute(album)?.components().collect();
    if !fs::symlink_metadata(&album)?.is_dir() {
        return Ok(if is_audio(&album) {
            vec![album]
        } else {
            Vec::new()
        });
    }
    let mut files = Vec::new();
    collect(&album, OsStr::new(""), &mut files)?;
    files.sort_by(|a, b| order::compare(a.as_bytes(), b.as_bytes()));
    Ok(files.into_iter().map(|file| album.join(file)).collect())
}

/// Adds the tracks under `folder` to `files`, each with its path in the album.
fn collect(album: &Path, folder: &OsStr, files: &mut Vec<OsString>) -> io::Result<()> {
    for entry in fs::read_dir(album.join(folder))? {
        let entry = entry?;
        let name = entry.file_name();
        if name.as_bytes().starts_with(b".") {
            continue;
        }
        let path = Path::new(folder).join(name);
        if entry.file_type()?.is_dir() {
            collect(album, path.as_os_str(), files)?;
        } else if is_audio(&path) {
            files.push(path.into_os_string());
        }
    }
    Ok(())
}

fn is_audio(path: &Path) -> bool {
    path.extension().is_some_and(|extension| {
        EXTENSIONS
            .iter()
            .any(|known| extension.eq_ignore_ascii_case(known))
    })
}
