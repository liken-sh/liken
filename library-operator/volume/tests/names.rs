//! What a name says, and which folder a file belongs to.

use std::fs;
use std::path::Path;

use tempfile::tempdir;
use volume::names::{
    extension, extras_folder_name, is_partial, is_present_video, is_video, skip_name,
};
use volume::{Kind, liken_folder_for, title_folder_of};

#[test]
fn what_a_name_is() {
    assert!(is_video("film.MKV") && !is_video("film.vob") && !is_video("mkv"));
    assert!(
        is_present_video("film.VOB") && is_present_video("film.xvid") && !is_present_video("a.nfo")
    );
    assert!(
        skip_name(".liken") && skip_name("@eaDir") && skip_name("Thumbs.db") && !skip_name("A")
    );
    assert_eq!(
        extras_folder_name(" Behind The Scenes"),
        Some("behind the scenes")
    );
    assert_eq!(extras_folder_name("Season 01"), None);
    assert_eq!(
        (
            extension("a/b.c/d"),
            extension(".nfo"),
            extension("a.b.srt")
        ),
        ("", ".nfo", ".srt")
    );
}

#[test]
fn a_partial_file_has_the_mark_of_its_writer() {
    for (name, partial) in [
        (".movie.nfo.liken-tmp-job", true),
        ("a.jsonl.partial-host-1-22", true),
        ("a.jsonl.partial-22", false),
        ("a.jsonl.partial-host-", false),
        ("a.jsonl.partial-host-2x", false),
        ("a.partial", false),
    ] {
        assert_eq!(is_partial(name), partial, "{name}");
    }
}

#[test]
fn the_extras_of_a_film_belong_to_the_film() {
    for (kind, path, folder, entry) in [
        (Kind::Movies, "/m/A/a.mkv", "/m/A", "a.mkv"),
        (Kind::Movies, "/m/A/Extras/b.mkv", "/m/A", "Extras/b.mkv"),
        (Kind::Series, "/m/A/Extras/b.mkv", "/m/A/Extras", "b.mkv"),
        (
            Kind::Series,
            "/m/A/Season 01/b.mkv",
            "/m/A/Season 01",
            "b.mkv",
        ),
    ] {
        let (held, name) = liken_folder_for(kind, Path::new(path));
        assert_eq!((held.as_path(), name.as_str()), (Path::new(folder), entry));
    }
}

#[test]
fn the_folder_of_the_title_of_a_path() {
    let root = tempdir().unwrap();
    let root = root.path();
    for file in [
        "Silent/A (1927)/a.mkv",
        "B (1931)/movie.nfo",
        "Empty/.b.mkv",
        "1/2/3/4/5/6/7/8/9/10/c.mkv",
    ] {
        let file = root.join(file);
        fs::create_dir_all(file.parent().unwrap()).unwrap();
        fs::write(file, "x").unwrap();
    }
    for (kind, path, folder) in [
        (
            Kind::Movies,
            "Silent/A (1927)/a.mkv",
            Some("Silent/A (1927)"),
        ),
        (
            Kind::Movies,
            "Silent/A (1927)/Extras/b.mkv",
            Some("Silent/A (1927)"),
        ),
        (Kind::Movies, "B (1931)", Some("B (1931)")),
        (Kind::Movies, "Gone (1940)/c.mkv", Some("Gone (1940)")),
        (Kind::Movies, "Empty", None),
        (Kind::Movies, "1/2/3/4/5/6/7/8/9/10/c.mkv", None),
        (Kind::Movies, "", None),
        (Kind::Movies, "../other/a.mkv", None),
        (Kind::Series, "Tin Roof/Season 01/a.mkv", Some("Tin Roof")),
        (Kind::Series, "", None),
    ] {
        let held = title_folder_of(root, kind, &root.join(path));
        assert_eq!(
            held,
            folder.map(|folder| root.join(folder)),
            "{kind:?} {path}"
        );
    }
    assert_eq!(
        title_folder_of(root, Kind::Series, Path::new("/elsewhere/a")),
        None
    );
}

#[test]
fn a_kind_has_a_name() {
    for kind in [Kind::Movies, Kind::Series, Kind::Franchises] {
        assert_eq!(Kind::named(kind.name()), Some(kind));
    }
    assert_eq!(Kind::named("music"), None);
}
