//! Whose a new file is. Only root can give a file to another user, but every user
//! can give it to another group of their own. A user with one group can't see a
//! difference, so this test says nothing there.

use std::fs;
use std::os::unix::fs::{MetadataExt, chown};
use std::path::Path;
use std::process::Command;

use tempfile::tempdir;
use volume::{Volume, names};

/// Gives a folder to another group of this user, or to any group as root.
fn give_to_another_group(folder: &Path) -> Option<u32> {
    let own = fs::metadata(folder).unwrap().gid();
    let groups = Command::new("id").arg("-G").output().unwrap().stdout;
    let groups = String::from_utf8(groups).unwrap();
    groups
        .split_whitespace()
        .map(|group| group.parse().unwrap())
        .chain([own + 1])
        .filter(|group| *group != own)
        .find(|group| chown(folder, None, Some(*group)).is_ok())
}

#[test]
fn everything_new_belongs_to_the_owner_of_the_folder() {
    let dir = tempdir().unwrap();
    let folder = dir.path().join("Film [1999]");
    fs::create_dir(&folder).unwrap();
    let Some(group) = give_to_another_group(&folder) else {
        return;
    };
    let volume = Volume::new("movies-enrich");

    volume.write(&folder.join("written.nfo"), b"x").unwrap();
    let updated = folder.join("updated.nfo");
    volume
        .update(&updated, |_| Ok(Some(b"x".to_vec())))
        .unwrap();
    volume
        .create_once(&folder.join("poster.jpg"), b"x")
        .unwrap();
    volume.update_ledger(&folder, "overview", |_| {}).unwrap();
    let tiles = folder.join("Film.trickplay");
    let staging = volume.stage_tree(&tiles).unwrap();
    fs::create_dir(staging.join("320 - 10x10")).unwrap();
    fs::write(staging.join("320 - 10x10/0.jpg"), "x").unwrap();
    volume.create_tree(&tiles).unwrap();
    let pulled = volume.hidden_temporary(&folder, "pull");
    fs::write(&pulled, "x").unwrap();
    let trailer = folder.join("trailers/Trailer.mp4");
    volume.create_once_from(&pulled, &trailer).unwrap();
    let records = folder.join(".liken/titles/film.mkv.jsonl");
    volume.make_directory(records.parent().unwrap()).unwrap();
    let partial = names::partial(&records, "titles-1", 7);
    fs::write(&partial, "x").unwrap();
    volume.land_partial(&partial, &records).unwrap();

    for name in [
        "written.nfo",
        "updated.nfo",
        "poster.jpg",
        ".liken",
        ".liken/overview.yaml",
        "Film.trickplay",
        "Film.trickplay/320 - 10x10",
        "Film.trickplay/320 - 10x10/0.jpg",
        "trailers",
        "trailers/Trailer.mp4",
        ".liken/titles",
        ".liken/titles/film.mkv.jsonl",
    ] {
        assert_eq!(
            fs::metadata(folder.join(name)).unwrap().gid(),
            group,
            "{name}"
        );
    }
}
