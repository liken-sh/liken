//! Albums as folders on a disk, against the recorded timelines.

use std::ffi::OsString;
use std::fs;
use std::path::{Path, PathBuf};

use media_player::album::{expand, files, tags, title};
use media_player::{presentation, timeline};
use serde::Deserialize;
use tempfile::TempDir;

/// Names in a folder, and the lines of its timeline when the folder is `/media/0`.
#[derive(Deserialize)]
struct Named {
    files: Vec<String>,
    timeline: Vec<String>,
}

#[test]
fn the_names_give_the_order_and_the_titles() {
    let cases: Vec<Named> =
        serde_json::from_str(include_str!("../testdata/timelines.json")).unwrap();
    for case in cases {
        let folder = folder(&case.files);
        let found: Vec<PathBuf> = files(folder.path())
            .unwrap()
            .iter()
            .map(|file| Path::new("/media/0").join(file.strip_prefix(folder.path()).unwrap()))
            .collect();
        let text = String::from_utf8(timeline::write(&found)).unwrap();
        assert_eq!(text.split('\n').collect::<Vec<_>>(), case.timeline);
    }
}

fn folder<Name: AsRef<Path>>(names: &[Name]) -> TempDir {
    let folder = TempDir::new().unwrap();
    for name in names {
        let path = folder.path().join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, "no tags").unwrap();
    }
    folder
}

/// An album in testdata/albums, and what the tags of its tracks give.
#[derive(Deserialize)]
struct Tagged {
    name: String,
    tracks: Vec<Track>,
    artist: String,
    album: String,
    year: u16,
}

/// A title that is not UTF-8 is in `bytes`.
#[derive(Deserialize)]
struct Track {
    file: PathBuf,
    #[serde(default)]
    title: String,
    #[serde(default)]
    bytes: Vec<u8>,
}

#[test]
fn the_tags_give_the_titles_and_the_album() {
    let albums: Vec<Tagged> =
        serde_json::from_str(include_str!("../testdata/albums.json")).unwrap();
    for album in albums {
        let folder = Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("testdata/albums")
            .join(album.name);
        let files = files(&folder).unwrap();
        assert_eq!(files.len(), album.tracks.len());
        for (file, track) in files.iter().zip(album.tracks) {
            assert_eq!(*file, folder.join(&track.file));
            let title = [track.title.into_bytes(), track.bytes].concat();
            assert_eq!(
                String::from_utf8_lossy(&title::of(file)),
                String::from_utf8_lossy(&title),
                "{file:?}"
            );
            assert_eq!(title::of(file), title, "{file:?}");
        }
        let tags = tags::of_album(&files);
        assert_eq!(
            (tags.artist, tags.album, tags.year),
            (
                album.artist.into_bytes(),
                album.album.into_bytes(),
                album.year
            )
        );
    }
}

fn expanded(item: &Path, block: &str, timelines: &Path) -> Result<Vec<OsString>, String> {
    let blocks = presentation::parse(format!(r#"[{{"type":"video"}},{block}]"#).as_bytes());
    expand(
        vec!["/media/0/film.mkv".into(), item.into()],
        &blocks,
        timelines,
    )
}

const ALBUM: &str = r#"{"type":"music","hint":"album"}"#;

#[test]
fn a_timeline_goes_in_the_place_of_an_album() {
    let album = folder(&["02 - Menuet.flac", "01 - Prélude.flac", "cover.jpg"]);
    let timelines = TempDir::new().unwrap();
    let path = timelines.path().join("album-2.edl");
    assert_eq!(
        expanded(album.path(), ALBUM, timelines.path()),
        Ok(vec!["/media/0/film.mkv".into(), path.clone().into()])
    );
    let tracks = files(album.path()).unwrap();
    assert_eq!(tracks.len(), 2);
    assert_eq!(fs::read(path).unwrap(), timeline::write(&tracks));
}

#[test]
fn an_item_that_is_no_album_stays_as_it_is() {
    let timelines = TempDir::new().unwrap();
    for block in [
        r#"{"type":"music"}"#,
        r#"{"hint":"album"}"#,
        r#"{"type":"video","hint":"album"}"#,
        "{}",
    ] {
        assert_eq!(
            expanded(Path::new("/media/1"), block, timelines.path()),
            Ok(vec!["/media/0/film.mkv".into(), "/media/1".into()]),
            "{block}"
        );
    }
}

#[test]
fn one_file_is_an_album_of_one_track() {
    let album = folder(&["03 - Clair de lune.flac", "cover.jpg"]);
    let track = album.path().join("03 - Clair de lune.flac");
    assert_eq!(files(&track).unwrap(), [track]);
    assert!(files(&album.path().join("cover.jpg")).unwrap().is_empty());
}

#[test]
fn an_album_that_cannot_play_is_an_error() {
    let album = folder(&["cover.jpg"]);
    let timelines = TempDir::new().unwrap();
    let error = expanded(album.path(), ALBUM, timelines.path()).unwrap_err();
    assert!(error.contains("has no audio files"), "{error}");

    let missing = album.path().join("missing");
    let error = expanded(&missing, ALBUM, timelines.path()).unwrap_err();
    assert!(error.contains("missing"), "{error}");

    let album = folder(&["01.mp3"]);
    let error = expanded(album.path(), ALBUM, &missing).unwrap_err();
    assert!(error.contains("writing the timeline"), "{error}");
}
