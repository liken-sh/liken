//! The text files in `.liken/dialogue`, which has the text of each track that the fact `dialogue`
//! wrote to a file.

use std::fs;
use std::io;
use std::path::{Component, Path};

use volume::names::{LIKEN, extension, is_partial, is_present_video, skip_name};

/// The directory in `.liken`.
const DIRECTORY: &str = "dialogue";

const TEXT: &str = ".srt";

/// The code of ISO 639 for no known language, for a track that names none.
const NO_LANGUAGE: &str = "und";

/// The path of a text in the folder of its video. A folder can have one film in two containers, so
/// the name has that of the video with its extension.
pub fn path_of(video: &str, language: &str) -> String {
    let language = if language.is_empty() {
        NO_LANGUAGE
    } else {
        language
    };
    let video = video.rsplit('/').next().unwrap_or_default();
    format!("{LIKEN}/{DIRECTORY}/{video}.{language}{TEXT}")
}

/// Whether the path in a ledger is one that `path_of` gives. A folder can come from anywhere with a
/// ledger in it, and a screen opens the path, so one that leads elsewhere isn't used.
pub fn is_extracted(text: &str) -> bool {
    let name = text.strip_prefix(LIKEN).and_then(|rest| {
        rest.strip_prefix('/')?
            .strip_prefix(DIRECTORY)?
            .strip_prefix('/')
    });
    name.is_some_and(|name| !name.contains('/') && is_name_of_a_text(name))
}

fn is_name_of_a_text(name: &str) -> bool {
    let Some(stem) = name.strip_suffix(TEXT) else {
        return false;
    };
    let language = extension(stem);
    !language.is_empty()
        && is_present_video(&stem[..stem.len() - language.len()])
        && !skip_name(name)
        && !is_partial(name)
}

/// An error where a part of a path below a folder is a symbolic link, because a link can lead out of
/// the library. So is a part that isn't there.
pub fn refuse_links(folder: &Path, path: &Path) -> io::Result<()> {
    let mut at = folder.to_owned();
    for part in path.components().filter(|part| *part != Component::CurDir) {
        at.push(part);
        if fs::symlink_metadata(&at)?.is_symlink() {
            return Err(io::Error::other(format!(
                "refusing to go through {}: it is a symbolic link",
                at.display()
            )));
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use std::os::unix::fs::symlink;

    use super::*;

    #[test]
    fn a_text_has_the_whole_name_of_its_video() {
        assert_eq!(
            path_of("A Film.mkv", "en"),
            ".liken/dialogue/A Film.mkv.en.srt"
        );
        assert_eq!(
            path_of("Season 01/A Show.mkv", ""),
            ".liken/dialogue/A Show.mkv.und.srt"
        );
    }

    #[test]
    fn only_a_path_in_the_directory_is_a_text() {
        let cases = [
            (".liken/dialogue/film.mkv.en.srt", true),
            (".liken/dialogue/film.mkv.und.srt", true),
            (".liken/dialogue/film.mkv.srt", false),
            (".liken/dialogue/film.en.srt", false),
            (".liken/dialogue/.film.mkv.en.srt", false),
            (".liken/dialogue/film.mkv.en.vtt", false),
            (".liken/dialogue/../film.mkv.en.srt", false),
            (".liken/dialogue/other/film.mkv.en.srt", false),
            (".liken//dialogue/film.mkv.en.srt", false),
            ("../.liken/dialogue/film.mkv.en.srt", false),
            ("/.liken/dialogue/film.mkv.en.srt", false),
            ("film.mkv.en.srt", false),
            ("", false),
        ];
        for (text, is_text) in cases {
            assert_eq!(is_extracted(text), is_text, "{text}");
        }
    }

    #[test]
    fn a_path_through_a_link_is_refused() {
        let folder = tempfile::tempdir().unwrap();
        fs::create_dir_all(folder.path().join("real/inner")).unwrap();
        symlink("real", folder.path().join("linked")).unwrap();

        assert!(refuse_links(folder.path(), Path::new("./real/inner")).is_ok());
        assert!(
            refuse_links(folder.path(), Path::new("linked/inner"))
                .unwrap_err()
                .to_string()
                .contains("symbolic link")
        );
        let gone = refuse_links(folder.path(), Path::new("real/gone")).unwrap_err();
        assert_eq!(gone.kind(), io::ErrorKind::NotFound);
    }
}
