//! What a file is, from its name and the folder that it is in: a feature, a trailer, a poster, the
//! subtitles in a language. Nothing here opens a file, so a library of thousands of titles costs one
//! `stat` for each file. The words are those of Jellyfin and Kodi, because those programs wrote the
//! files.

use std::path::Path;

use nfo::case::lower;
use volume::Kind;
use volume::names::{extras_folder_name, is_video};

use super::listing::name_of;
use super::names::extension;
use crate::catalog::files::{AUDIO, IMAGE, METADATA, OTHER, SUBTITLE, VIDEO};

const AUDIOS: [&str; 13] = [
    ".mp3", ".flac", ".m4a", ".m4b", ".aac", ".ogg", ".oga", ".opus", ".wav", ".wma", ".ape",
    ".aiff", ".alac",
];
const SUBTITLES: [&str; 10] = [
    ".srt", ".ass", ".ssa", ".sub", ".idx", ".vtt", ".sup", ".smi", ".sbv", ".ttml",
];
const IMAGES: [&str; 8] = [
    ".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif", ".tbn", ".avif",
];

/// Which one of its kind a file is: the column `role`.
pub mod role {
    pub const PRIMARY: &str = "primary";
    pub const TRAILER: &str = "trailer";
    pub const EXTRA: &str = "extra";
    pub const THEME: &str = "theme";
    pub const SAMPLE: &str = "sample";
    pub const TRACK: &str = "track";
    pub const FULL: &str = "full";
    pub const FORCED: &str = "forced";
    pub const SDH: &str = "sdh";
    pub const POSTER: &str = "poster";
    pub const BACKDROP: &str = "backdrop";
    pub const LOGO: &str = "logo";
    pub const BANNER: &str = "banner";
    pub const THUMB: &str = "thumb";
    pub const DISC: &str = "disc";
    pub const CLEARART: &str = "clearart";
    pub const STILL: &str = "still";
    pub const MOVIE: &str = "movie";
    pub const SHOW: &str = "tvshow";
    pub const EPISODE: &str = "episode";
    pub const SEASON: &str = "season";
    pub const COLLECTION: &str = "collection";
    pub const TILES: &str = "tiles";
}

/// The folder that a file is in, as far as it changes what the file is.
#[derive(Clone, Copy, Debug)]
pub struct Place {
    pub kind: Kind,
    /// Whether it is the folder of a season.
    pub season: bool,
    /// The name of an extras folder, in lower case.
    pub extras: Option<&'static str>,
}

impl Place {
    /// The folder of a title.
    pub fn title(kind: Kind) -> Self {
        Self {
            kind,
            season: false,
            extras: None,
        }
    }
}

/// What a file is.
#[derive(Clone, Debug, PartialEq)]
pub struct Class {
    pub category: &'static str,
    pub role: &'static str,
    /// The language in the name of a subtitle or a sound file, as the name spells it.
    pub language: String,
}

pub fn class_of(name: &str, place: Place) -> Class {
    let category = category_of(name);
    let language = if category == SUBTITLE || category == AUDIO {
        language_of(name)
    } else {
        String::new()
    };
    Class {
        category,
        role: role_of(category, name, place),
        language,
    }
}

/// What the file at a path is, from its name and the name of its folder. A picture in the folder of a
/// season can be another one than this says, so ask it about videos.
pub fn class_at(kind: Kind, path: &Path) -> Class {
    let name = |path: Option<&Path>| path.map(name_of).unwrap_or_default();
    let extras = extras_folder_name(&name(path.parent()));
    class_of(
        &name(Some(path)),
        Place {
            kind,
            season: false,
            extras,
        },
    )
}

pub fn category_of(name: &str) -> &'static str {
    let extension = lower(extension(name));
    let is_one_of = |extensions: &[&str]| extensions.contains(&extension.as_str());
    if is_video(name) {
        VIDEO
    } else if is_one_of(&AUDIOS) {
        AUDIO
    } else if is_one_of(&SUBTITLES) {
        SUBTITLE
    } else if is_one_of(&IMAGES) {
        IMAGE
    } else if extension == ".nfo" {
        METADATA
    } else {
        OTHER
    }
}

fn role_of(category: &str, name: &str, place: Place) -> &'static str {
    let base = lower(without_extension(name));
    match category {
        VIDEO => video_role(&base, place),
        AUDIO if words(&base).last() == Some(role::THEME) => role::THEME,
        AUDIO => role::TRACK,
        SUBTITLE => subtitle_role(&base),
        IMAGE => match picture_of(&base) {
            Some(picture) => picture.role,
            // The one picture with the name of a video that the folder of a season has.
            None if place.season => role::STILL,
            None => "",
        },
        METADATA => metadata_role(&base, place),
        _ => "",
    }
}

/// The last words that Jellyfin gives the name of an extra, as in `Some Film-featurette.mkv`.
const EXTRAS: [&str; 12] = [
    "behindthescenes",
    "deleted",
    "deletedscene",
    "deletedscenes",
    "featurette",
    "featurettes",
    "interview",
    "scene",
    "short",
    "clip",
    "extra",
    "other",
];

// The last word of the name says more than the folder, so a trailer among the extras is a trailer.
// Only the last word counts, so a film named for one of them is a film.
fn video_role(base: &str, place: Place) -> &'static str {
    match words(base).last().unwrap_or_default() {
        role::SAMPLE => role::SAMPLE,
        role::TRAILER => role::TRAILER,
        role::THEME => role::THEME,
        last if EXTRAS.contains(&last) => role::EXTRA,
        _ => match place.extras {
            Some("trailers") => role::TRAILER,
            Some(_) => role::EXTRA,
            None => role::PRIMARY,
        },
    }
}

// One of the last two words can be a flag. A word before them is of the title.
fn subtitle_role(base: &str) -> &'static str {
    let words: Vec<&str> = words(base).collect();
    for word in &words[words.len().saturating_sub(2)..] {
        match *word {
            role::FORCED => return role::FORCED,
            role::SDH | "cc" => return role::SDH,
            _ => {}
        }
    }
    if has_hearing_flag(base) {
        role::SDH
    } else {
        role::FULL
    }
}

/// The flag for the hearing impaired, which is also the language Hindi.
const HEARING: &str = "hi";

/// Whether `hi` is the flag. It is one after a language, as in `Some Film.en.hi.srt`. There has to
/// be a part before the language too, so nothing in a title reads as one.
fn has_hearing_flag(base: &str) -> bool {
    let base = lower(base);
    let parts: Vec<&str> = base.split('.').collect();
    let flag = parts.iter().skip(2).rposition(|part| *part == HEARING);
    flag.is_some_and(|at| is_language(parts[at + 1]))
}

/// A picture of a title.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Picture {
    pub role: &'static str,
    /// The place of its word in [`PICTURES`]. A lower one says more.
    pub rank: usize,
    /// Whether the word is the whole name, and no title is before it.
    pub bare: bool,
}

/// The words for a picture. A word is before the ones that it ends with.
const PICTURES: [(&str, &str); 15] = [
    ("clearlogo", role::LOGO),
    ("clearart", role::CLEARART),
    ("discart", role::DISC),
    ("cdart", role::DISC),
    ("backdrop", role::BACKDROP),
    ("fanart", role::BACKDROP),
    ("banner", role::BANNER),
    ("landscape", role::THUMB),
    ("thumb", role::THUMB),
    ("poster", role::POSTER),
    ("folder", role::POSTER),
    ("cover", role::POSTER),
    ("logo", role::LOGO),
    ("disc", role::DISC),
    ("still", role::STILL),
];

/// The picture that a name without its extension, in lower case, stands for. The word is at the
/// end, and a number can follow it, as in `extrafanart1`.
pub fn picture_of(base: &str) -> Option<Picture> {
    let words: Vec<&str> = words(base).collect();
    let last = words
        .last()?
        .trim_end_matches(|digit: char| digit.is_ascii_digit());
    let rank = PICTURES.iter().position(|(word, _)| last.ends_with(word))?;
    let (word, role) = PICTURES[rank];
    Some(Picture {
        role,
        rank,
        bare: words.len() == 1 && last == word,
    })
}

fn metadata_role(base: &str, place: Place) -> &'static str {
    match base {
        role::MOVIE => role::MOVIE,
        role::SHOW => role::SHOW,
        role::COLLECTION => role::COLLECTION,
        _ if base.starts_with(role::SEASON) => role::SEASON,
        _ if place.kind == Kind::Series => role::EPISODE,
        _ => role::MOVIE,
    }
}

/// The flags that can follow the language in the name of a subtitle file.
const FLAGS: [&str; 5] = [role::FORCED, role::SDH, "cc", "default", role::FULL];

/// The language in a name such as `Some Film (1999).en.forced.srt`. A name of one part has none,
/// so a film named `Up` keeps its title.
fn language_of(name: &str) -> String {
    let base = without_extension(name);
    let has_hearing_flag = has_hearing_flag(base);
    let is_flag = |part: &str| FLAGS.contains(&part) || (part == HEARING && has_hearing_flag);
    let parts = base.split('.').skip(1).map(|part| lower(part.trim()));
    let parts: Vec<String> = parts.collect();
    let language = parts.into_iter().rfind(|part| !is_flag(part));
    language
        .filter(|part| is_language(part))
        .unwrap_or_default()
}

fn is_language(part: &str) -> bool {
    matches!(part.len(), 2 | 3) && part.bytes().all(|letter| letter.is_ascii_lowercase())
}

fn words(base: &str) -> impl DoubleEndedIterator<Item = &str> {
    base.split(['.', '-', '_', ' '])
        .filter(|word| !word.is_empty())
}

/// The name without its last extension, whatever it is.
pub fn without_extension(name: &str) -> &str {
    &name[..name.len() - extension(name).len()]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(Debug, serde::Deserialize)]
    struct Said {
        name: String,
        kind: String,
        season: bool,
        extras: String,
        r#type: String,
        role: String,
        language: String,
    }

    #[test]
    fn every_recorded_file_is_the_same() {
        let recorded: Vec<Said> =
            serde_json::from_str(include_str!("../../testdata/names/files.json")).unwrap();
        for said in recorded {
            let place = Place {
                kind: Kind::named(&said.kind).unwrap(),
                season: said.season,
                extras: volume::names::extras_folder_name(&said.extras),
            };
            let Class {
                category,
                role,
                language,
            } = class_of(&said.name, place);
            assert_eq!(
                (category, role, &language),
                (&*said.r#type, &*said.role, &said.language),
                "{said:?}"
            );
        }
    }
}
