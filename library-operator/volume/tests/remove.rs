//! What each remove takes, and what it refuses.

use std::fs;
use std::os::unix::fs::symlink;
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use tempfile::{TempDir, tempdir};
use volume::orphans::{OrphanKind, sweep_title};
use volume::partials::stale_partials;
use volume::{Error, Kind, Orphan, Volume};

const FILM: &str = "The Long Survey (1961)";
const NEW: &str = "The Long Survey (1961) WEBDL-1080p.mkv";
const OLD: &str = "The Long Survey (1961) Bluray-1080p.mkv";
const OLD_TILES: &str = "The Long Survey (1961) Bluray-1080p.trickplay";
const STAGING: &str = ".The Long Survey (1961) WEBDL-1080p.trickplay.liken-tmp-tiles-0";
const ASIDE: &str = ".The Long Survey (1961) WEBDL-1080p.trickplay.earlier.liken-tmp-tiles-0";
const RECORDS: [&str; 4] = [
    ".liken/appearances/The Long Survey (1961) Bluray-1080p.mkv.jsonl",
    ".liken/appearances/The Long Survey (1961) Bluray-1080p.mkv.matches.json",
    ".liken/appearances/The Long Survey (1961) Bluray-1080p.mkv.spans.json",
    ".liken/titles/The Long Survey (1961) Bluray-1080p.mkv.jsonl",
];
const TEXT: &str = "The Long Survey (1961) Bluray-1080p.mkv.en.srt";

fn volume() -> Volume {
    Volume::new("movies-walk")
}

/// A library with one title that has these files.
fn library(title: &str, files: &[&str]) -> TempDir {
    let root = tempdir().unwrap();
    for file in files {
        put(&root.path().join(title).join(file));
    }
    root
}

fn put(path: &Path) {
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, "bytes").unwrap();
}

fn sheet(tiles: &str) -> String {
    format!("{tiles}/320 - 10x10/0.jpg")
}

fn in_hours(hours: u64) -> SystemTime {
    SystemTime::now() + Duration::from_secs(hours * 3_600)
}

fn orphan(title: &str, entry: &str, kind: OrphanKind) -> Orphan {
    Orphan {
        title: title.into(),
        entry: entry.into(),
        kind,
    }
}

fn is_refused<T>(answer: &Result<T, Error>) -> bool {
    matches!(answer, Err(Error::Refused(_)))
}

#[test]
fn each_remove_refuses_every_other_name() {
    let root = library(
        FILM,
        &[NEW, "movie.nfo", "tiles.vtt", "0123456789abcdef.tsv.gz.old"],
    );
    let folder = root.path().join(FILM);
    let volume = volume();
    for name in ["movie.nfo", NEW, "tiles.vtt", "0123456789abcdef.tsv.gz.old"] {
        let path = folder.join(name);
        assert!(is_refused(&volume.remove_temporary(&path)), "{name}");
        assert!(is_refused(&volume.remove_temporary_tree(&path)), "{name}");
        assert!(
            is_refused(&volume.remove_tool_partial(&path, "host")),
            "{name}"
        );
        assert!(is_refused(&volume.remove_tool_partial(&path, "")), "{name}");
        assert!(
            is_refused(&volume.remove_stale_partial(&path, in_hours(99))),
            "{name}"
        );
        assert!(
            is_refused(&volume.remove_stale_temporary(&path, in_hours(99))),
            "{name}"
        );
        assert!(is_refused(&volume.remove_dataset_copy(&path)), "{name}");
        assert!(is_refused(&volume.remove_trickplay_map(&path)), "{name}");
        assert!(
            is_refused(&volume.remove_dialogue_text(&folder, name)),
            "{name}"
        );
        assert!(path.exists());
    }
}

#[test]
fn each_remove_takes_its_own_name() {
    let root = library(
        FILM,
        &[
            ".movie.nfo.liken-tmp-other",
            ".liken/titles/film.mkv.jsonl.partial-titles-1-22",
            "00112233aabbccdd.tsv.gz",
            "film.trickplay/320 - 10x10/tiles.vtt",
            "film.trickplay/320 - 10x10/0.jpg",
            ".liken/dialogue/film.mkv.en.srt",
        ],
    );
    let folder = root.path().join(FILM);
    let volume = volume();

    volume
        .remove_temporary(&folder.join(".movie.nfo.liken-tmp-other"))
        .unwrap();
    let partial = folder.join(".liken/titles/film.mkv.jsonl.partial-titles-1-22");
    assert!(is_refused(
        &volume.remove_tool_partial(&partial, "titles-2")
    ));
    volume.remove_tool_partial(&partial, "titles-1").unwrap();
    volume
        .remove_dataset_copy(&folder.join("00112233aabbccdd.tsv.gz"))
        .unwrap();
    let tiles = folder.join("film.trickplay/320 - 10x10");
    volume
        .remove_trickplay_map(&tiles.join("tiles.vtt"))
        .unwrap();
    volume
        .remove_dialogue_text(&folder, ".liken/dialogue/film.mkv.en.srt")
        .unwrap();

    let left: Vec<PathBuf> = [
        folder.join(".liken/titles"),
        folder.join(".liken/dialogue"),
        tiles,
    ]
    .iter()
    .flat_map(|directory| fs::read_dir(directory).unwrap())
    .map(|entry| entry.unwrap().path())
    .collect();
    assert_eq!(left, [folder.join("film.trickplay/320 - 10x10/0.jpg")]);
}

#[test]
fn an_old_partial_file_in_liken_goes_away() {
    let partials = [
        ".liken/identity.yaml.liken-tmp-old",
        ".liken/titles/film.mkv.jsonl.partial-titles-1-22",
    ];
    let root = library(
        FILM,
        &[
            partials[0],
            partials[1],
            ".liken/identity.yaml",
            ".liken/faces/a.partial-b-1",
        ],
    );
    let folder = root.path().join(FILM);
    let partials = partials.map(|name| folder.join(name));

    assert_eq!(
        stale_partials(&folder.join(".liken"), in_hours(23)),
        [] as [PathBuf; 0]
    );
    assert_eq!(
        stale_partials(&folder.join(".liken"), in_hours(25)),
        partials
    );
    assert!(
        !volume()
            .remove_stale_partial(&partials[0], in_hours(23))
            .unwrap()
    );
    assert!(
        volume()
            .remove_stale_partial(&partials[0], in_hours(25))
            .unwrap()
    );
    assert!(!partials[0].exists());
}

#[test]
fn the_tiles_of_a_video_that_is_gone() {
    let season = "Season 01/Tin Roof S01E01.trickplay";
    let extra = "Extras/Making Of.trickplay";
    let old = |end: &str| format!("The Long Survey (1961) Bluray-1080p{end}");
    let cases: &[(&str, Kind, &str, Vec<String>, bool)] = &[
        (
            "a replaced film",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into()],
            true,
        ),
        (
            "a video",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), OLD.into()],
            false,
        ),
        (
            "moved aside",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), old(".mkv.backup~")],
            false,
        ),
        (
            "still copied",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), old(".mkv.partial~")],
            false,
        ),
        (
            "another extension",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), old(".mp4")],
            false,
        ),
        (
            "another case",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), OLD.to_lowercase()],
            false,
        ),
        (
            "no catalog format",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), old(".vob")],
            false,
        ),
        (
            "no video of this name",
            Kind::Movies,
            OLD_TILES,
            vec![NEW.into(), old(".nfo")],
            true,
        ),
        (
            "no video at all",
            Kind::Movies,
            OLD_TILES,
            vec!["movie.nfo".into()],
            false,
        ),
        ("an extra", Kind::Movies, extra, vec![NEW.into()], true),
        (
            "an episode",
            Kind::Series,
            season,
            vec!["Season 01/Tin Roof S01E02.mkv".into()],
            true,
        ),
        (
            "an empty season",
            Kind::Series,
            season,
            vec!["Season 02/a.mkv".into()],
            true,
        ),
        (
            "an empty series",
            Kind::Series,
            season,
            vec!["tvshow.nfo".into()],
            false,
        ),
    ];
    for (name, kind, tiles, files, removed) in cases {
        let root = library(FILM, &[&sheet(tiles)]);
        let folder = root.path().join(FILM);
        files.iter().for_each(|file| put(&folder.join(file)));
        let orphan = orphan(FILM, tiles, OrphanKind::Tiles);
        let swept = sweep_title(root.path(), *kind, &folder, &|_| false, SystemTime::now());

        let answer = volume().remove_orphan(root.path(), *kind, &orphan).unwrap();

        assert_eq!(answer, *removed, "{name}");
        assert_eq!(folder.join(tiles).exists(), !removed, "{name}");
        assert_eq!(
            swept.outputs,
            if *removed { vec![orphan] } else { vec![] },
            "{name}"
        );
        let parent = folder.join(tiles).parent().unwrap().to_owned();
        let left = listing(&parent);
        let mut names = left.iter().filter_map(|path| path.file_name()?.to_str());
        assert!(!names.any(volume::names::is_partial), "{name}: {left:?}");
    }
}

fn listing(directory: &Path) -> Vec<PathBuf> {
    let entries = fs::read_dir(directory).unwrap();
    entries.map(|entry| entry.unwrap().path()).collect()
}

#[test]
fn the_records_and_the_texts_of_a_video_that_is_gone() {
    let text = format!(".liken/dialogue/{TEXT}");
    for (files, removed) in [
        (vec![NEW], true),
        (vec![NEW, OLD], false),
        (vec!["movie.nfo"], false),
    ] {
        let root = library(FILM, &files);
        let folder = root.path().join(FILM);
        let gallery = folder.join(".liken/appearances/gallery.json");
        put(&gallery);
        put(&folder.join(&text));
        RECORDS.iter().for_each(|record| put(&folder.join(record)));
        let orphans = [
            orphan(FILM, OLD, OrphanKind::Records),
            orphan(FILM, TEXT, OrphanKind::Dialogue),
        ];
        let swept = sweep_title(
            root.path(),
            Kind::Movies,
            &folder,
            &|_| false,
            SystemTime::now(),
        );

        for orphan in &orphans {
            let answer = volume().remove_orphan(root.path(), Kind::Movies, orphan);
            assert_eq!(answer.unwrap(), removed, "{files:?}");
        }

        assert_eq!(
            swept.outputs,
            if removed { orphans.to_vec() } else { vec![] },
            "{files:?}"
        );
        for record in RECORDS.iter().chain([&text.as_str()]) {
            assert_eq!(folder.join(record).exists(), !removed, "{files:?} {record}");
        }
        assert!(gallery.exists());
    }
}

#[test]
fn an_entry_outside_of_the_title_is_refused() {
    let root = library(FILM, &[NEW, &sheet(OLD_TILES)]);
    for (kind, name) in [
        (OrphanKind::Tiles, "x.trickplay"),
        (OrphanKind::Records, "x.mkv"),
        (OrphanKind::Dialogue, "x.mkv.en.srt"),
    ] {
        let entries = [
            format!("/etc/{name}"),
            format!("../Other (1999)/{name}"),
            format!("Extras/Deeper/{name}"),
            "notes.txt".to_owned(),
            String::new(),
        ];
        for entry in &entries {
            let answer =
                volume().remove_orphan(root.path(), Kind::Movies, &orphan(FILM, entry, kind));
            assert!(is_refused(&answer), "{kind:?} {entry:?}: {answer:?}");
        }
        let outside = orphan("../other", name, kind);
        assert!(is_refused(&volume().remove_orphan(
            root.path(),
            Kind::Movies,
            &outside
        )));
        assert_eq!(OrphanKind::named(kind.name()), Some(kind));
    }
    assert_eq!(OrphanKind::named("other"), None);
}

#[test]
fn a_link_is_never_followed_or_removed() {
    let root = library(FILM, &[NEW, "elsewhere/a.jsonl"]);
    let folder = root.path().join(FILM);
    let elsewhere = folder.join("elsewhere");
    symlink(&elsewhere, folder.join(OLD_TILES)).unwrap();
    fs::create_dir(folder.join(".liken")).unwrap();
    for directory in ["appearances", "titles", "dialogue"] {
        symlink(&elsewhere, folder.join(".liken").join(directory)).unwrap();
    }
    put(&elsewhere.join(TEXT));
    let remove =
        |entry, kind| volume().remove_orphan(root.path(), Kind::Movies, &orphan(FILM, entry, kind));

    assert!(!remove(OLD_TILES, OrphanKind::Tiles).unwrap());
    assert!(is_refused(&remove(OLD, OrphanKind::Records)));
    assert!(is_refused(&volume().remove_dialogue_text(
        &folder,
        &format!(".liken/dialogue/{TEXT}")
    )));

    assert!(folder.join(OLD_TILES).is_symlink());
    assert!(elsewhere.join(TEXT).exists());
}

#[test]
fn a_temporary_of_a_stopped_writer_goes_away_after_two_days() {
    let tiles = "The Long Survey (1961) WEBDL-1080p.trickplay";
    let cases: &[(&str, &str, &[&str], u64, bool)] = &[
        ("old", STAGING, &[NEW], 49, true),
        ("still written", STAGING, &[NEW], 47, false),
        ("the only tiles", ASIDE, &[NEW], 49, false),
        (
            "the tiles are there",
            ASIDE,
            &[NEW, &sheet(tiles)],
            49,
            true,
        ),
        ("the video is gone", ASIDE, &[OLD], 49, true),
    ];
    for (name, temporary, files, hours, removed) in cases {
        let root = library(FILM, files);
        let folder = root.path().join(FILM);
        let path = folder.join(temporary);
        put(&folder.join(sheet(temporary)));
        let now = in_hours(*hours);
        let swept = sweep_title(root.path(), Kind::Movies, &folder, &|_| false, now);

        let answer = volume().remove_stale_temporary(&path, now).unwrap();

        assert_eq!((answer, path.exists()), (*removed, !removed), "{name}");
        assert_eq!(swept.temporaries.len(), usize::from(*hours > 48), "{name}");
    }
}

#[test]
fn a_temporary_in_liken_is_not_for_the_walk_of_the_media() {
    let name = ".liken/.identity.yaml.liken-tmp-old";
    let root = library(FILM, &[NEW, name]);
    let path = root.path().join(FILM).join(name);

    assert!(is_refused(
        &volume().remove_stale_temporary(&path, in_hours(99))
    ));

    assert!(path.exists());
}

#[test]
fn the_folders_that_a_library_ignores_have_nothing() {
    let extra = sheet("Extras/Making Of.trickplay");
    let root = library(FILM, &[NEW, &extra]);
    let folder = root.path().join(FILM);

    let swept = sweep_title(
        root.path(),
        Kind::Movies,
        &folder,
        &|name| name == "Extras",
        SystemTime::now(),
    );

    assert_eq!(swept, volume::Sweep::default());
}

#[test]
fn the_liken_directory_of_a_root_goes_away_but_for_the_model() {
    let root = library(
        ".liken",
        &["overview.yaml", "faces/a.json", "titles/model.onnx"],
    );
    let without = library(".liken", &["overview.yaml"]);

    assert!(volume().remove_root_liken(root.path()).unwrap());
    assert!(!volume().remove_root_liken(root.path()).unwrap());
    assert!(volume().remove_root_liken(without.path()).unwrap());
    assert!(!volume().remove_root_liken(without.path()).unwrap());

    assert_eq!(
        listing(&root.path().join(".liken")),
        [root.path().join(".liken/titles")]
    );
    assert!(root.path().join(".liken/titles/model.onnx").exists());
    assert!(!without.path().join(".liken").exists());
}

#[test]
fn only_a_merged_person_goes_away() {
    let root = tempdir().unwrap();
    let person = root.path().join(".contributors/to/tam-harlow");
    let merged = root.path().join(".contributors/to/tamas-harlow");
    let title = root.path().join("The Relay (2014)");
    for directory in [&person, &merged, &title] {
        put(&directory.join("biography.txt"));
        put(&directory.join("notes.txt"));
    }
    let moved = "mergedInto: .contributors/to/tam-harlow\n";
    fs::write(person.join("contributor.yaml"), "name: Tam Harlow\n").unwrap();
    fs::write(merged.join("contributor.yaml"), moved).unwrap();
    fs::write(title.join("contributor.yaml"), moved).unwrap();
    put(&merged.join("headshot.jpg"));
    let volume = volume();
    let carry = |from: &Path, name: &str| {
        volume.move_contributor_file(&from.join(name), &person.join(name))
    };

    assert!(is_refused(&volume.remove_merged_entry(&person)));
    assert!(is_refused(&volume.remove_merged_entry(&title)));
    assert!(is_refused(&carry(&title, "biography.txt")));
    assert!(is_refused(&carry(&merged, "notes.txt")));
    assert!(!carry(&merged, "biography.txt").unwrap());
    assert!(carry(&merged, "headshot.jpg").unwrap());
    volume.remove_merged_entry(&merged).unwrap();

    assert!(person.join("headshot.jpg").exists() && person.join("biography.txt").exists());
    assert!(!merged.exists() && title.exists());
}
